package riologs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

var (
	ErrPathNotAllowed = errors.New("riologs: path is outside configured robot log roots or not a log file")
	ErrEmptyHost      = errors.New("riologs: roboRIO host is not configured")
)

// Target configures how to reach the roboRIO over SSH/SFTP.
type Target struct {
	Host     string
	Port     int
	User     string
	Password string
	LogPaths []string
	Timeout  time.Duration
}

// RemoteLog describes a single log file discovered on the roboRIO.
type RemoteLog struct {
	Path     string    `json:"path"`
	FileName string    `json:"file_name"`
	RootDir  string    `json:"root_dir"`
	Category string    `json:"category"` // "wpilog", "hoot", "revlog", "console", "system", "other"
	Bytes    int64     `json:"bytes"`
	ModTime  time.Time `json:"mod_time"`
	Textable bool      `json:"textable"`
}

// CleanupFailure reports a single file that could not be removed from the roboRIO.
type CleanupFailure struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

// CleanupResult summarizes a roboRIO log cleanup operation.
type CleanupResult struct {
	Deleted    []string         `json:"deleted"`
	Failed     []CleanupFailure `json:"failed,omitempty"`
	FreedBytes int64            `json:"freed_bytes"`
}

// Provider abstracts roboRIO log discovery, streaming, and cleanup for production SFTP and tests.
type Provider interface {
	Check(ctx context.Context, target Target) error
	ListLogs(ctx context.Context, target Target) ([]RemoteLog, error)
	OpenLog(ctx context.Context, target Target, remotePath string) (io.ReadCloser, int64, error)
	DeleteLogs(ctx context.Context, target Target, remotePaths []string) (CleanupResult, error)
}

// SFTPProvider connects to a roboRIO over SSH/SFTP using standard WPILib credentials.
type SFTPProvider struct{}

// NewSFTPProvider creates a new roboRIO SFTP log provider.
func NewSFTPProvider() *SFTPProvider {
	return &SFTPProvider{}
}

func normalizeTarget(t Target) (Target, error) {
	t.Host = strings.TrimSpace(t.Host)
	if t.Host == "" {
		return t, ErrEmptyHost
	}
	if t.Port <= 0 {
		t.Port = 22
	}
	if t.User == "" {
		t.User = "lvuser"
	}
	if t.Timeout <= 0 {
		t.Timeout = 4 * time.Second
	}
	if len(t.LogPaths) == 0 {
		t.LogPaths = []string{
			"/u/logs",
			"/u",
			"/home/lvuser/logs",
			"/home/lvuser",
			"/var/local/natinst/log",
		}
	}
	return t, nil
}

func dialSFTP(ctx context.Context, target Target) (*ssh.Client, *sftp.Client, error) {
	t, err := normalizeTarget(target)
	if err != nil {
		return nil, nil, err
	}

	addr := net.JoinHostPort(t.Host, fmt.Sprintf("%d", t.Port))
	dialer := &net.Dialer{Timeout: t.Timeout}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, fmt.Errorf("connect %s: %w", addr, err)
	}

	// Enforce deadline during SSH handshake.
	_ = rawConn.SetDeadline(time.Now().Add(t.Timeout))

	sshCfg := &ssh.ClientConfig{
		User: t.User,
		Auth: []ssh.AuthMethod{
			ssh.Password(t.Password),
			ssh.KeyboardInteractive(func(user, instruction string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = t.Password
				}
				return answers, nil
			}),
		},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // Local robot LAN (roboRIO resets keys on re-image)
		Timeout:         t.Timeout,
	}

	c, chans, reqs, err := ssh.NewClientConn(rawConn, addr, sshCfg)
	if err != nil {
		_ = rawConn.Close()
		return nil, nil, fmt.Errorf("ssh auth %s@%s: %w", t.User, addr, err)
	}
	_ = rawConn.SetDeadline(time.Time{})

	sshClient := ssh.NewClient(c, chans, reqs)
	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		_ = sshClient.Close()
		return nil, nil, fmt.Errorf("sftp subsystem: %w", err)
	}
	return sshClient, sftpClient, nil
}

// Check verifies SSH/SFTP connectivity to the roboRIO.
func (p *SFTPProvider) Check(ctx context.Context, target Target) error {
	sshClient, sftpClient, err := dialSFTP(ctx, target)
	if err != nil {
		return err
	}
	_ = sftpClient.Close()
	_ = sshClient.Close()
	return nil
}

// ListLogs discovers all robot logs across configured roboRIO paths.
func (p *SFTPProvider) ListLogs(ctx context.Context, target Target) ([]RemoteLog, error) {
	t, err := normalizeTarget(target)
	if err != nil {
		return nil, err
	}

	sshClient, sftpClient, err := dialSFTP(ctx, t)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = sftpClient.Close()
		_ = sshClient.Close()
	}()

	seen := make(map[string]struct{})
	var logs []RemoteLog

	for _, rawRoot := range t.LogPaths {
		root := cleanRemotePath(rawRoot)
		if root == "" {
			continue
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Dedicated log folders are walked recursively (depth <= 4); shared home/USB roots only inspect direct children.
		maxDepth := 1
		if isDedicatedLogDir(root) {
			maxDepth = 4
		}
		walkSFTPDir(ctx, sftpClient, root, root, 0, maxDepth, seen, &logs)
	}

	sort.Slice(logs, func(i, j int) bool {
		if !logs[i].ModTime.Equal(logs[j].ModTime) {
			return logs[i].ModTime.After(logs[j].ModTime)
		}
		return logs[i].Path < logs[j].Path
	})
	return logs, nil
}

func walkSFTPDir(
	ctx context.Context,
	client *sftp.Client,
	root, dir string,
	depth, maxDepth int,
	seen map[string]struct{},
	out *[]RemoteLog,
) {
	if ctx.Err() != nil || depth > maxDepth {
		return
	}
	entries, err := client.ReadDir(dir)
	if err != nil {
		return
	}
	for _, fi := range entries {
		name := fi.Name()
		if name == "" || strings.HasPrefix(name, ".") {
			continue
		}
		full := path.Join(dir, name)
		if fi.IsDir() {
			if depth+1 < maxDepth {
				walkSFTPDir(ctx, client, root, full, depth+1, maxDepth, seen, out)
			}
			continue
		}
		if !fi.Mode().IsRegular() {
			continue
		}
		if !IsLogFile(root, full) {
			continue
		}
		if _, dup := seen[full]; dup {
			continue
		}
		seen[full] = struct{}{}
		cat, textable := ClassifyLog(full)
		*out = append(*out, RemoteLog{
			Path:     full,
			FileName: name,
			RootDir:  root,
			Category: cat,
			Bytes:    fi.Size(),
			ModTime:  fi.ModTime().UTC(),
			Textable: textable,
		})
	}
}

type sftpReadCloser struct {
	file       *sftp.File
	sftpClient *sftp.Client
	sshClient  *ssh.Client
}

func (r *sftpReadCloser) Read(p []byte) (int, error) {
	return r.file.Read(p)
}

func (r *sftpReadCloser) Close() error {
	err1 := r.file.Close()
	err2 := r.sftpClient.Close()
	err3 := r.sshClient.Close()
	if err1 != nil {
		return err1
	}
	if err2 != nil {
		return err2
	}
	return err3
}

// OpenLog opens a validated roboRIO log file for streaming download.
func (p *SFTPProvider) OpenLog(ctx context.Context, target Target, remotePath string) (io.ReadCloser, int64, error) {
	t, err := normalizeTarget(target)
	if err != nil {
		return nil, 0, err
	}
	cleanPath, err := ValidateAllowedPath(remotePath, t.LogPaths)
	if err != nil {
		return nil, 0, err
	}

	sshClient, sftpClient, err := dialSFTP(ctx, t)
	if err != nil {
		return nil, 0, err
	}
	f, err := sftpClient.Open(cleanPath)
	if err != nil {
		_ = sftpClient.Close()
		_ = sshClient.Close()
		return nil, 0, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		_ = sftpClient.Close()
		_ = sshClient.Close()
		return nil, 0, err
	}
	return &sftpReadCloser{
		file:       f,
		sftpClient: sftpClient,
		sshClient:  sshClient,
	}, fi.Size(), nil
}

// DeleteLogs safely deletes validated robot log files from the roboRIO.
func (p *SFTPProvider) DeleteLogs(ctx context.Context, target Target, remotePaths []string) (CleanupResult, error) {
	t, err := normalizeTarget(target)
	if err != nil {
		return CleanupResult{}, err
	}
	if len(remotePaths) == 0 {
		return CleanupResult{Deleted: []string{}}, nil
	}

	sshClient, sftpClient, err := dialSFTP(ctx, t)
	if err != nil {
		return CleanupResult{}, err
	}
	defer func() {
		_ = sftpClient.Close()
		_ = sshClient.Close()
	}()

	res := CleanupResult{
		Deleted: make([]string, 0, len(remotePaths)),
	}
	for _, raw := range remotePaths {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		cleanPath, err := ValidateAllowedPath(raw, t.LogPaths)
		if err != nil {
			res.Failed = append(res.Failed, CleanupFailure{Path: raw, Error: err.Error()})
			continue
		}
		var size int64
		if fi, statErr := sftpClient.Stat(cleanPath); statErr == nil {
			size = fi.Size()
		}
		if err := sftpClient.Remove(cleanPath); err != nil {
			res.Failed = append(res.Failed, CleanupFailure{Path: cleanPath, Error: err.Error()})
			continue
		}
		res.Deleted = append(res.Deleted, cleanPath)
		res.FreedBytes += size
	}
	return res, nil
}

func cleanRemotePath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if p == "" || !strings.HasPrefix(p, "/") {
		return ""
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return ""
		}
	}
	return path.Clean(p)
}

func isDedicatedLogDir(dir string) bool {
	lower := strings.ToLower(path.Clean(dir))
	base := path.Base(lower)
	return base == "logs" || base == "log" || strings.Contains(lower, "/logs/") || strings.Contains(lower, "/log/") || strings.HasSuffix(lower, "/logs") || strings.HasSuffix(lower, "/log")
}

// IsLogFile determines whether a file under root is a safe, recognized robot log.
func IsLogFile(root, fullPath string) bool {
	name := path.Base(fullPath)
	lower := strings.ToLower(name)
	if name == "" || strings.HasPrefix(name, ".") {
		return false
	}

	// Never treat robot binaries or libraries as logs.
	switch strings.ToLower(path.Ext(lower)) {
	case ".jar", ".so", ".a", ".bin", ".exe", ".sh", ".py":
		return false
	}

	// Inside dedicated log folders (/u/logs, /home/lvuser/logs, /var/local/natinst/log),
	// treat regular non-hidden files as logs.
	if isDedicatedLogDir(root) {
		return true
	}

	// Inside shared directories (/u, /home/lvuser), match explicit log formats and crash logs.
	for _, ext := range []string{
		".wpilog",
		".hoot",
		".revlog",
		".log",
		".dslog",
		".dsevents",
		".csv",
		".out",
		".err",
		".dmp",
		".txt",
	} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	if strings.Contains(lower, ".log.") || strings.HasPrefix(lower, "hs_err_pid") || strings.HasPrefix(lower, "frc_userprogram") {
		return true
	}
	return false
}

// ValidateAllowedPath ensures remotePath lies strictly inside one of allowedRoots and is a recognized log file.
func ValidateAllowedPath(remotePath string, allowedRoots []string) (string, error) {
	cleaned := cleanRemotePath(remotePath)
	if cleaned == "" {
		return "", fmt.Errorf("%w: %q", ErrPathNotAllowed, remotePath)
	}
	for _, rawRoot := range allowedRoots {
		root := cleanRemotePath(rawRoot)
		if root == "" {
			continue
		}
		prefix := root
		if !strings.HasSuffix(prefix, "/") {
			prefix += "/"
		}
		if strings.HasPrefix(cleaned, prefix) && IsLogFile(root, cleaned) {
			return cleaned, nil
		}
	}
	return "", fmt.Errorf("%w: %q", ErrPathNotAllowed, remotePath)
}

// ClassifyLog returns a semantic category and whether the file is safe for inline text preview.
func ClassifyLog(fullPath string) (category string, textable bool) {
	lower := strings.ToLower(fullPath)
	switch {
	case strings.HasSuffix(lower, ".wpilog"):
		return "wpilog", false
	case strings.HasSuffix(lower, ".hoot"):
		return "hoot", false
	case strings.HasSuffix(lower, ".revlog"):
		return "revlog", false
	case strings.HasPrefix(lower, "/var/local/natinst/log/"):
		return "system", !strings.HasSuffix(lower, ".gz")
	case strings.HasSuffix(lower, ".log") || strings.Contains(lower, ".log.") || strings.HasSuffix(lower, ".txt") || strings.HasSuffix(lower, ".out") || strings.HasSuffix(lower, ".err") || strings.HasSuffix(lower, ".json") || strings.HasSuffix(lower, ".csv"):
		return "console", !strings.HasSuffix(lower, ".gz")
	default:
		return "other", false
	}
}
