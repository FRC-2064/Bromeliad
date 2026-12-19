package riologs

import "testing"

func TestValidateAllowedPathAndClassification(t *testing.T) {
	roots := []string{
		"/u/logs",
		"/u",
		"/home/lvuser/logs",
		"/home/lvuser",
		"/var/local/natinst/log",
	}

	allowed := []struct {
		path     string
		wantCat  string
		wantText bool
	}{
		{"/u/logs/FRC_20260314_153000.wpilog", "wpilog", false},
		{"/u/logs/ctre/canivore_2026.hoot", "hoot", false},
		{"/u/akit_2026_03_14.wpilog", "wpilog", false},
		{"/home/lvuser/FRC_UserProgram.log", "console", true},
		{"/home/lvuser/hs_err_pid1234.log", "console", true},
		{"/home/lvuser/logs/robot_2026.revlog", "revlog", false},
		{"/var/local/natinst/log/FRC_UserProgram.log", "system", true},
	}

	for _, tc := range allowed {
		clean, err := ValidateAllowedPath(tc.path, roots)
		if err != nil {
			t.Errorf("ValidateAllowedPath(%q) unexpected error: %v", tc.path, err)
			continue
		}
		if clean != tc.path {
			t.Errorf("clean = %q, want %q", clean, tc.path)
		}
		cat, text := ClassifyLog(clean)
		if cat != tc.wantCat || text != tc.wantText {
			t.Errorf("ClassifyLog(%q) = (%q, %v), want (%q, %v)", clean, cat, text, tc.wantCat, tc.wantText)
		}
	}

	rejected := []string{
		"/home/lvuser/frcUserProgram.jar",
		"/home/lvuser/robotCommand",
		"/home/lvuser/deploy/choreo/auto.traj",
		"/home/lvuser/.ssh/authorized_keys",
		"/u/logs/../../etc/passwd",
		"/etc/shadow",
		"relative/path.wpilog",
		"/u/logs/.hidden.wpilog",
	}

	for _, bad := range rejected {
		if _, err := ValidateAllowedPath(bad, roots); err == nil {
			t.Errorf("ValidateAllowedPath(%q) expected error, got nil", bad)
		}
	}
}
