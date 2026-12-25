package recorder

import (
	"strings"
	"testing"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/config"
)

func TestBuildFFmpegArgs(t *testing.T) {
	cfg := config.MediaConfig{
		ConnectTimeout: 10 * time.Second,
	}
	args := BuildFFmpegArgs(
		"http://10.20.64.2:1181/?action=stream",
		"/tmp/recordings/sessions/s1/cameras/cam1/0001",
		300*time.Second,
		cfg,
	)

	argsStr := strings.Join(args, " ")

	// Must copy video stream without re-encoding
	if !strings.Contains(argsStr, "-c:v copy") {
		t.Errorf("args missing -c:v copy: %s", argsStr)
	}
	// Must disable audio
	if !strings.Contains(argsStr, "-an") {
		t.Errorf("args missing -an: %s", argsStr)
	}
	// Must use segment muxer
	if !strings.Contains(argsStr, "-f segment") {
		t.Errorf("args missing -f segment: %s", argsStr)
	}
	if !strings.Contains(argsStr, "-segment_time 300") {
		t.Errorf("args missing -segment_time 300: %s", argsStr)
	}
	if !strings.Contains(argsStr, "-segment_start_number 1") {
		t.Errorf("args missing -segment_start_number 1: %s", argsStr)
	}
	if strings.Index(argsStr, "-segment_start_number 1") < strings.Index(argsStr, "-f segment") {
		t.Errorf("-segment_start_number must follow -f segment: %s", argsStr)
	}
	// Output pattern must be %06d.partial.mkv
	if !strings.Contains(argsStr, "%06d.partial.mkv") {
		t.Errorf("args missing output pattern: %s", argsStr)
	}
	// Overwrite flag (-y) is strictly forbidden
	for _, a := range args {
		if a == "-y" {
			t.Fatal("found forbidden overwrite flag -y in ffmpeg args")
		}
	}
}
