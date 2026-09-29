package recorder

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/config"
)

// BuildFFmpegArgs generates exact command line arguments for http-mjpeg-copy-matroska.
func BuildFFmpegArgs(inputURL string, outputDir string, segmentDuration time.Duration, cfg config.MediaConfig) []string {
	segSecs := int(segmentDuration.Seconds())
	if segSecs <= 0 {
		segSecs = 300
	}

	outputPattern := filepath.Join(outputDir, "%06d.partial.mkv")

	return []string{
		"-hide_banner",
		"-nostdin",
		"-use_wallclock_as_timestamps", "1",
		"-timeout", fmt.Sprintf("%d", int(cfg.ConnectTimeout.Microseconds())),
		"-i", inputURL,
		"-map", "0:v:0",
		"-c:v", "copy",
		"-an",
		"-f", "segment",
		"-segment_time", fmt.Sprintf("%d", segSecs),
		"-reset_timestamps", "1",
		"-strftime", "0",
		outputPattern,
	}
}
