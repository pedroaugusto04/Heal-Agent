package github

import (
	"strings"
	"testing"
)

func TestSanitizeCILog(t *testing.T) {
	t.Parallel()

	// Ansi colors and terminal escape codes
	raw := []byte("\x1b[32mPASS\x1b[0m: test_auth\n\x1b[31mFAIL\x1b[0m: test_payment\nline 3\nline 4\nline 5\n")
	sanitized := sanitizeCILog(raw, 3)

	if strings.Contains(sanitized, "\x1b[31m") || strings.Contains(sanitized, "\x1b[0m") {
		t.Errorf("sanitizeCILog() still contains ANSI codes: %q", sanitized)
	}

	lines := strings.Split(sanitized, "\n")
	if len(lines) != 3 {
		t.Fatalf("sanitizeCILog() returned %d lines, want 3: %q", len(lines), sanitized)
	}
	if lines[len(lines)-1] != "line 5" {
		t.Errorf("last line = %q, want line 5", lines[len(lines)-1])
	}
}
