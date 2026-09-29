package discovery

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"unicode"

	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
)

var (
	ErrInvalidTopic      = errors.New("discovery: invalid camera topic")
	ErrUnsupportedScheme = errors.New("discovery: unsupported stream scheme")
	ErrCredentialsInURL  = errors.New("discovery: credentials forbidden in stream URL")
	ErrOversizedURL      = errors.New("discovery: URL exceeds maximum byte limit")
	ErrInvalidHost       = errors.New("discovery: invalid or disallowed host")
)

// ExtractCameraIdentity extracts full CameraID, display name, and collision-safe dir name.
func ExtractCameraIdentity(topic string) (model.CameraID, string, string, error) {
	if !strings.HasPrefix(topic, "/CameraPublisher/") || !strings.HasSuffix(topic, "/streams") {
		return "", "", "", fmt.Errorf("%w: %q", ErrInvalidTopic, topic)
	}
	middle := strings.TrimPrefix(topic, "/CameraPublisher/")
	middle = strings.TrimSuffix(middle, "/streams")
	middle = strings.TrimSpace(middle)
	if middle == "" {
		return "", "", "", fmt.Errorf("%w: empty camera name in %q", ErrInvalidTopic, topic)
	}

	camID := model.CameraID(topic)
	safeDir := SafeDirectoryName(middle, string(camID))
	return camID, middle, safeDir, nil
}

// SafeDirectoryName produces a filesystem-safe directory name with collision-prevention hash.
func SafeDirectoryName(displayName, fullID string) string {
	var b strings.Builder
	for _, r := range displayName {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	base := strings.Trim(b.String(), "_")
	if base == "" {
		base = "camera"
	}
	h := sha256.Sum256([]byte(fullID))
	hashPrefix := hex.EncodeToString(h[:4]) // 8 hex characters
	return fmt.Sprintf("%s_%s", base, hashPrefix)
}

// ParseStreamURL unwraps protocol wrappers (mjpg:), validates scheme, host, and security bounds.
func ParseStreamURL(raw string, allowLocalhost bool, allowHTTPS bool, maxBytes int) (string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > maxBytes {
		return "", fmt.Errorf("%w: %d bytes (max %d)", ErrOversizedURL, len(raw), maxBytes)
	}

	// Unwrap mjpg: or mjpeg:
	cleaned := raw
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "mjpg:") {
		cleaned = raw[5:]
	} else if strings.HasPrefix(lower, "mjpeg:") {
		cleaned = raw[6:]
	}

	u, err := url.Parse(cleaned)
	if err != nil {
		return "", fmt.Errorf("malformed URL: %w", err)
	}

	if u.User != nil {
		return "", ErrCredentialsInURL
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%w: scheme %q", ErrUnsupportedScheme, u.Scheme)
	}
	if scheme == "https" && !allowHTTPS {
		return "", fmt.Errorf("%w: https is disabled by configuration", ErrUnsupportedScheme)
	}

	host := u.Hostname()
	if host == "" {
		return "", ErrInvalidHost
	}

	// Reject whitespace or control characters in host
	for _, r := range host {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", ErrInvalidHost
		}
	}

	isLoopback := host == "localhost"
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		isLoopback = true
	}
	if isLoopback && !allowLocalhost {
		return "", fmt.Errorf("%w: loopback host %q forbidden", ErrInvalidHost, host)
	}

	return u.String(), nil
}

// ScoreStreamCandidate evaluates route preference for stream candidates.
func ScoreStreamCandidate(parsedURL string, preferredCIDRs []*net.IPNet, teamSubnet *net.IPNet) int {
	u, err := url.Parse(parsedURL)
	if err != nil {
		return 0
	}
	host := u.Hostname()
	ip := net.ParseIP(host)

	// Check configured preferred networks
	if ip != nil {
		for _, cidr := range preferredCIDRs {
			if cidr.Contains(ip) {
				return 100
			}
		}
		if teamSubnet != nil && teamSubnet.Contains(ip) {
			return 80
		}
		if ip.IsPrivate() {
			return 60
		}
		if ip.IsLoopback() {
			return 10
		}
		return 40
	}

	// Hostnames
	if strings.HasSuffix(strings.ToLower(host), ".local") {
		return 30
	}
	if host == "localhost" {
		return 10
	}
	return 20
}

// Registry tracks advertised camera candidates and maintains stable endpoint selection.
type Registry struct {
	cfg            config.CamerasConfig
	preferredCIDRs []*net.IPNet
	teamSubnet     *net.IPNet
	cameras        map[model.CameraID]*model.CameraCandidateSet
}

func NewRegistry(cfg config.CamerasConfig, teamNumber int) *Registry {
	var preferred []*net.IPNet
	for _, netStr := range cfg.PreferredNetworks {
		if _, cidr, err := net.ParseCIDR(netStr); err == nil {
			preferred = append(preferred, cidr)
		}
	}

	var teamSubnet *net.IPNet
	if teamNumber > 0 {
		te := teamNumber / 100
		am := teamNumber % 100
		_, teamSubnet, _ = net.ParseCIDR(fmt.Sprintf("10.%d.%d.0/24", te, am))
	}

	return &Registry{
		cfg:            cfg,
		preferredCIDRs: preferred,
		teamSubnet:     teamSubnet,
		cameras:        make(map[model.CameraID]*model.CameraCandidateSet),
	}
}

// UpdateStreams updates the available stream candidate list for a camera.
func (r *Registry) UpdateStreams(camID model.CameraID, rawURLs []string) (model.CameraCandidateSet, bool) {
	var candidates []model.StreamCandidate

	maxURLBytes := 2048
	for _, raw := range rawURLs {
		if len(candidates) >= r.cfg.MaxCandidates {
			break
		}
		parsed, err := ParseStreamURL(raw, r.cfg.AllowLocalhost, r.cfg.AllowHTTPS, maxURLBytes)
		if err != nil {
			continue
		}
		score := ScoreStreamCandidate(parsed, r.preferredCIDRs, r.teamSubnet)
		candidates = append(candidates, model.StreamCandidate{
			RawURL:    raw,
			ParsedURL: parsed,
			Score:     score,
		})
	}

	// Deterministic sorting: higher score first; if tied, lexicographically by ParsedURL
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		return candidates[i].ParsedURL < candidates[j].ParsedURL
	})

	existing, exists := r.cameras[camID]
	if !exists {
		existing = &model.CameraCandidateSet{
			CameraID: camID,
			Revision: 1,
		}
		r.cameras[camID] = existing
	}

	if len(candidates) == 0 {
		changed := existing.Valid
		existing.Valid = false
		existing.Selected = model.StreamCandidate{}
		existing.Available = nil
		if changed {
			existing.Revision++
		}
		return existing.Clone(), changed
	}

	// Selection stability: if the previously selected URL is still among the candidates, keep it!
	var selected model.StreamCandidate
	foundExisting := false
	if existing.Valid && existing.Selected.ParsedURL != "" {
		for _, cand := range candidates {
			if cand.ParsedURL == existing.Selected.ParsedURL {
				selected = cand
				foundExisting = true
				break
			}
		}
	}

	changed := false
	if !foundExisting {
		// Pick highest ranked candidate
		selected = candidates[0]
		if !existing.Valid || existing.Selected.ParsedURL != selected.ParsedURL {
			existing.Revision++
			changed = true
		}
	}

	existing.Valid = true
	existing.Selected = selected
	existing.Available = candidates

	return existing.Clone(), changed
}

// RemoveCamera marks a camera candidate set as invalid/withdrawn.
func (r *Registry) RemoveCamera(camID model.CameraID) (model.CameraCandidateSet, bool) {
	existing, exists := r.cameras[camID]
	if !exists {
		return model.CameraCandidateSet{CameraID: camID, Valid: false}, false
	}
	if existing.Valid {
		existing.Valid = false
		existing.Revision++
		return existing.Clone(), true
	}
	return existing.Clone(), false
}
