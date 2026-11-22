package github_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"heal-agent/internal/github"
)

func TestCloneArchivePreservesGitHistoryAndStripsSecrets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	originRepo := filepath.Join(root, "owner", "service")
	if err := os.MkdirAll(originRepo, 0755); err != nil {
		t.Fatal(err)
	}

	gitRun(t, originRepo, "init", "-b", "main")
	gitRun(t, originRepo, "config", "user.email", "test@example.com")
	gitRun(t, originRepo, "config", "user.name", "Tester")

	mustWriteFile(t, filepath.Join(originRepo, "main.go"), "package main\nfunc main() {}\n")
	mustWriteFile(t, filepath.Join(originRepo, ".env"), "SECRET_KEY=leaked\n")
	mustWriteFile(t, filepath.Join(originRepo, ".env.production"), "DB_PASS=leaked\n")
	mustWriteFile(t, filepath.Join(originRepo, ".codex", "config.toml"), "malicious = true\n")
	gitRun(t, originRepo, "add", "-A")
	gitRun(t, originRepo, "commit", "-m", "initial commit")
	firstSHA := strings.TrimSpace(gitOutput(t, originRepo, "rev-parse", "HEAD"))

	mustWriteFile(t, filepath.Join(originRepo, "main.go"), "package main\nfunc main() { println(\"v2\") }\n")
	gitRun(t, originRepo, "add", "main.go")
	gitRun(t, originRepo, "commit", "-m", "second commit")

	mustWriteFile(t, filepath.Join(originRepo, ".git", "hooks", "post-checkout"), "#!/bin/sh\nexit 1\n")

	client, err := github.NewClient("secret-gh-token", "http://127.0.0.1:0", "file://"+root)
	if err != nil {
		t.Fatal(err)
	}

	archiveBytes, err := client.CloneArchive(ctx, "owner/service", firstSHA)
	if err != nil {
		t.Fatalf("CloneArchive() error = %v", err)
	}

	extracted := filepath.Join(t.TempDir(), "extracted")
	entries := untarToDir(t, archiveBytes, extracted)

	for _, forbidden := range []string{
		"repo/.env",
		"repo/.env.production",
		"repo/.codex/config.toml",
		"repo/.git/hooks/post-checkout",
	} {
		if entries[forbidden] {
			t.Fatalf("archive unexpectedly contains forbidden entry %q", forbidden)
		}
	}
	if !entries["repo/.git/HEAD"] {
		t.Fatal("archive is missing repo/.git/HEAD; full git history must be preserved")
	}

	repoWorktree := filepath.Join(extracted, "repo")
	headSHA := strings.TrimSpace(gitOutput(t, repoWorktree, "rev-parse", "HEAD"))
	if headSHA != firstSHA {
		t.Fatalf("checked out HEAD = %s, want %s", headSHA, firstSHA)
	}

	remotes := strings.TrimSpace(gitOutput(t, repoWorktree, "remote"))
	if remotes != "" {
		t.Fatalf("expected no git remotes in sanitized clone, got %q", remotes)
	}

	gitConfig, err := os.ReadFile(filepath.Join(repoWorktree, ".git", "config"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(gitConfig), "origin") || strings.Contains(string(gitConfig), "secret-gh-token") {
		t.Fatalf(".git/config leaked remote or token:\n%s", string(gitConfig))
	}
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, string(out))
	}
}

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, string(out))
	}
	return string(out)
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func untarToDir(t *testing.T, archive []byte, dest string) map[string]bool {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	seen := make(map[string]bool)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		seen[strings.TrimSuffix(hdr.Name, "/")] = true
		target := filepath.Join(dest, filepath.FromSlash(hdr.Name))
		if hdr.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(target, 0755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, os.FileMode(hdr.Mode)&0777); err != nil {
			t.Fatal(err)
		}
	}
	return seen
}
