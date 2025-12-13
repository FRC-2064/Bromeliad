package main

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/levifitzpatrick1/go-nt4"
)

type CameraManager struct {
	Name    string
	URL     string
	CmdChan chan bool
}

var (
	activeCameras   = make(map[string]*CameraManager)
	globalRecording = false
	camerasMu       sync.Mutex
)

func findCams(ctx context.Context, client *nt4.Client, topic *nt4.Topic, value any) {
	if !strings.HasSuffix(topic.Name, "/streams") {
		return
	}

	streams, ok := value.([]any)
	if !ok || len(streams) == 0 {
		return
	}

	parts := strings.Split(topic.Name, "/")
	if len(parts) < 3 {
		return
	}
	rawName := parts[2]
	safeName := cleanFileName(rawName)

	rawURL, ok := streams[0].(string)
	if !ok {
		return
	}

	cleanURL := strings.TrimPrefix(rawURL, "mjpeg:")
	cleanURL = strings.TrimPrefix(cleanURL, "mjpg:")
	cleanURL = strings.TrimPrefix(cleanURL, "ip:")

	camerasMu.Lock()
	defer camerasMu.Unlock()

	if _, exists := activeCameras[safeName]; !exists {
		cm := &CameraManager{
			Name:    safeName,
			URL:     cleanURL,
			CmdChan: make(chan bool, 1),
		}
		activeCameras[safeName] = cm

		log.Printf("[NEW CAMERA] %s found @ %s", safeName, cleanURL)

		if globalRecording {
			select {
			case cm.CmdChan <- true:
			default:
			}
		}

		go cm.runLoop(ctx, client)
	}
}

func broadcastRecordState(recording bool) {
	camerasMu.Lock()
	defer camerasMu.Unlock()

	globalRecording = recording

	action := "Stopping"
	if recording {
		action = "Starting"
	}
	log.Printf("[BROADCAST] %s all cameras...", action)

	for _, cm := range activeCameras {
		select {
		case cm.CmdChan <- recording:
		default:
		}
	}
}

func (cm *CameraManager) runLoop(ctx context.Context, client *nt4.Client) {
	camDir := filepath.Join(storagePath, cm.Name)

	if _, err := os.Stat(camDir); os.IsNotExist(err) {
		os.MkdirAll(camDir, 0755)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case start := <-cm.CmdChan:
			if start {
				cm.recordSession(ctx, client, camDir)
			}
		}
	}
}

func (cm *CameraManager) recordSession(ctx context.Context, client *nt4.Client, dir string) {
	filename := generateFilename(client)
	fullPath := filepath.Join(dir, filename)

	log.Printf("[%s] REC START -> %s", cm.Name, filename)

	recCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := exec.CommandContext(recCtx, "ffmpeg",
		"-y", "-hide_banner", "-loglevel", "error",
		"-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "5",
		"-f", "mjpeg",
		"-use_wallclock_as_timestamps", "1",
		"-i", cm.URL,
		"-c", "copy",
		"-r", "120",
		"-f", "matroska",
		"-timeout", "5000000",
		fullPath,
	)

	if err := cmd.Start(); err != nil {
		log.Printf("[%s] Failed to start FFmpeg: %v", cm.Name, err)
		return
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case <-ctx.Done():
	case shouldRecord := <-cm.CmdChan:
		if !shouldRecord {
			log.Printf("[%s] Stop signal received. Ending file.", cm.Name)
			cancel()
		}
	case err := <-done:
		if err != nil {
			if exitError, ok := err.(*exec.ExitError); ok && exitError.ExitCode() != -1 {
				log.Printf("[%s] FFmpeg Error: %v", cm.Name, err)
			}
		}
	}
	<-done
}
