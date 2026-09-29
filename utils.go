package main

import (
	"fmt"
	"os/exec"
)

// CheckFFmpeg verifies that ffmpeg is on PATH.
//
// Every recording this service makes is an ffmpeg process, so a missing binary
// means the service is useless. Failing at startup surfaces that in the pit
// rather than at the first match.
func CheckFFmpeg() error {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return fmt.Errorf("ffmpeg is not installed or not on PATH: %w", err)
	}
	return nil
}
