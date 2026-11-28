package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBuildBwrapOptionsIsolationGuarantees(t *testing.T) {
	hostHome := t.TempDir()
	for _, dir := range []string{
		filepath.Join(hostHome, ".nvm"),
		filepath.Join(hostHome, ".cargo", "bin"),
		filepath.Join(hostHome, ".rustup"),
		filepath.Join(hostHome, ".codex"),
		filepath.Join(hostHome, ".gemini", "antigravity-cli"),
	} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	codexAuth := filepath.Join(hostHome, ".codex", "auth.json")
	if err := os.WriteFile(codexAuth, []byte(`{"token":"test"}`), 0600); err != nil {
		t.Fatal(err)
	}

	binDir := t.TempDir()
	codexBin := filepath.Join(binDir, "codex")
	agyBin := filepath.Join(binDir, "agy")
	for _, bin := range []string{codexBin, agyBin} {
		if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}

	repo := t.TempDir()
	scratch := t.TempDir()

	t.Setenv("HOME", hostHome)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("OPENAI_API_KEY", "sk-test-key")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	t.Setenv("UNRELATED_SECRET", "must-not-leak")

	t.Run("codex isolation and auth", func(t *testing.T) {
		r := agentRunner{provider: agentCodex, path: codexBin}
		opts, err := r.buildBwrapOptions(repo, scratch, []string{"exec", "-"})
		if err != nil {
			t.Fatalf("buildBwrapOptions() error = %v", err)
		}
		assertCommonIsolation(t, opts, hostHome, repo, codexBin, []string{"exec", "-"})
		assertOptionPair(t, opts, "--bind", scratch, scratch)
		assertOptionPair(t, opts, "--ro-bind", codexAuth, sandboxHome+"/.codex/auth.json")
		assertOptionPair(t, opts, "--setenv", "CODEX_HOME", sandboxHome+"/.codex")
		assertOptionPair(t, opts, "--setenv", "OPENAI_API_KEY", "sk-test-key")

		joined := strings.Join(opts, "\x00")
		if strings.Contains(joined, ".gemini/antigravity-cli") {
			t.Fatalf("codex sandbox unexpectedly mounted AGY auth: %v", opts)
		}
	})

	t.Run("agy isolation and auth", func(t *testing.T) {
		r := agentRunner{provider: agentAGY, path: agyBin}
		opts, err := r.buildBwrapOptions(repo, "", []string{"--sandbox"})
		if err != nil {
			t.Fatalf("buildBwrapOptions() error = %v", err)
		}
		assertCommonIsolation(t, opts, hostHome, repo, agyBin, []string{"--sandbox"})
		assertOptionPair(t, opts, "--ro-bind", filepath.Join(hostHome, ".gemini", "antigravity-cli"), sandboxHome+"/.gemini/antigravity-cli")

		joined := strings.Join(opts, "\x00")
		if strings.Contains(joined, "auth.json") {
			t.Fatalf("agy sandbox unexpectedly mounted codex auth.json: %v", opts)
		}
	})
}

func assertCommonIsolation(t *testing.T, opts []string, hostHome, repo, binPath string, wantArgs []string) {
	t.Helper()

	for _, flag := range []string{
		"--die-with-parent",
		"--new-session",
		"--unshare-user",
		"--unshare-pid",
		"--unshare-ipc",
		"--unshare-uts",
		"--clearenv",
	} {
		if !slices.Contains(opts, flag) {
			t.Fatalf("missing required bwrap isolation flag %q in %v", flag, opts)
		}
	}

	assertOptionPair(t, opts, "--cap-drop", "ALL")
	assertOptionPair(t, opts, "--tmpfs", "/tmp")
	assertOptionPair(t, opts, "--tmpfs", sandboxHome)
	assertOptionPair(t, opts, "--setenv", "HOME", sandboxHome)
	assertOptionPair(t, opts, "--ro-bind", "/usr", "/usr")
	assertOptionPair(t, opts, "--ro-bind", binPath, binPath)
	assertOptionPair(t, opts, "--ro-bind-try", filepath.Join(hostHome, ".nvm"), filepath.Join(hostHome, ".nvm"))
	assertOptionPair(t, opts, "--ro-bind-try", filepath.Join(hostHome, ".cargo", "bin"), filepath.Join(hostHome, ".cargo", "bin"))
	assertOptionPair(t, opts, "--ro-bind-try", filepath.Join(hostHome, ".rustup"), filepath.Join(hostHome, ".rustup"))
	assertOptionPair(t, opts, "--bind", repo, repo)
	assertOptionPair(t, opts, "--chdir", repo)
	assertOptionPair(t, opts, "--bind", filepath.Join(hostHome, ".cache", "heal-agent", "go-build"), sandboxHome+"/.cache/go-build")

	joined := strings.Join(opts, "\x00")
	if strings.Contains(joined, "UNRELATED_SECRET") || strings.Contains(joined, "must-not-leak") {
		t.Fatalf("unexpected host secret leaked into bwrap options: %v", opts)
	}
	if strings.Contains(joined, "--bind\x00"+hostHome+"\x00") {
		t.Fatalf("host HOME must never be bind-mounted directly: %v", opts)
	}

	sep := slices.Index(opts, "--")
	if sep < 0 || sep+1 >= len(opts) {
		t.Fatalf("missing '-- <program>' separator in %v", opts)
	}
	resolvedBin, err := filepath.EvalSymlinks(binPath)
	if err != nil {
		t.Fatal(err)
	}
	if opts[sep+1] != resolvedBin || !slices.Equal(opts[sep+2:], wantArgs) {
		t.Fatalf("command tail = %v, want [%s %v]", opts[sep+1:], resolvedBin, wantArgs)
	}
}

func assertOptionPair(t *testing.T, opts []string, values ...string) {
	t.Helper()
	for i := 0; i <= len(opts)-len(values); i++ {
		if slices.Equal(opts[i:i+len(values)], values) {
			return
		}
	}
	t.Fatalf("expected option sequence %v in %v", values, opts)
}
