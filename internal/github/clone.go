package github

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"heal-agent/internal/domain"
)

// CloneArchive performs a full git clone of repo, checks out commit if specified,
// strips remote credentials, git hooks, .env* and agent configuration directories,
// and returns a gzipped tar archive containing the working tree and clean .git history.
func (c *Client) CloneArchive(ctx context.Context, repo, commit string) (_ []byte, err error) {
	if !ValidRepo(repo) && !strings.HasPrefix(c.gitBaseURL, "file://") {
		return nil, errors.New("GitHub repository must be in owner/name format")
	}
	dir, err := os.MkdirTemp("", "heal-clone-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()

	repoDir := filepath.Join(dir, "repo")
	remoteURL := c.gitRemoteURL(repo)
	if err := c.runGitClone(ctx, remoteURL, repoDir); err != nil {
		return nil, err
	}
	if strings.TrimSpace(commit) != "" {
		if err := runGit(ctx, repoDir, "checkout", "--detach", "--quiet", strings.TrimSpace(commit)); err != nil {
			return nil, fmt.Errorf("checkout revision %s: %w", commit, err)
		}
	}
	if err := sanitizeClonedWorkspace(ctx, repoDir); err != nil {
		return nil, err
	}
	return packWorkspaceArchive(repoDir)
}

func (c *Client) gitRemoteURL(repo string) string {
	if strings.HasSuffix(c.gitBaseURL, ".git") || strings.HasPrefix(c.gitBaseURL, "file://") {
		return c.gitBaseURL + "/" + strings.TrimLeft(repo, "/")
	}
	return c.gitBaseURL + "/" + repo + ".git"
}

func (c *Client) runGitClone(ctx context.Context, remoteURL, targetDir string) error {
	args := []string{"-c", "protocol.file.allow=always"}
	if strings.HasPrefix(remoteURL, "http://") || strings.HasPrefix(remoteURL, "https://") {
		basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + c.token))
		args = append(args, "-c", "http.extraHeader=Authorization: Basic "+basic)
	}
	args = append(args, "clone", "--quiet", "--no-tags", remoteURL, targetDir)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.TempDir(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git clone failed: %s", strings.TrimSpace(sanitizeGitError(string(out), c.token)))
	}
	return nil
}

func sanitizeClonedWorkspace(ctx context.Context, repoDir string) error {
	if err := runGit(ctx, repoDir, "remote", "remove", "origin"); err != nil {
		return fmt.Errorf("strip git remote origin: %w", err)
	}
	hooksDir := filepath.Join(repoDir, ".git", "hooks")
	if err := os.RemoveAll(hooksDir); err != nil {
		return fmt.Errorf("strip git hooks: %w", err)
	}
	return filepath.WalkDir(repoDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(repoDir, path)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == ".git" {
			return nil
		}
		if strings.HasPrefix(rel, ".git/") {
			if rel == ".git/hooks" || strings.HasPrefix(rel, ".git/hooks/") {
				if entry.IsDir() {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if shouldStripWorkspaceEntry(rel) {
			if err := os.RemoveAll(path); err != nil {
				return err
			}
			if entry.IsDir() {
				return filepath.SkipDir
			}
		}
		return nil
	})
}

func shouldStripWorkspaceEntry(rel string) bool {
	for part := range strings.SplitSeq(rel, "/") {
		if part == ".codex" || part == ".gemini" || part == ".agents" ||
			part == ".env" || strings.HasPrefix(part, ".env.") {
			return true
		}
	}
	return false
}

func packWorkspaceArchive(repoDir string) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	err := filepath.WalkDir(repoDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(repoDir, path)
		if err != nil || rel == "." {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return nil
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = "repo/" + filepath.ToSlash(rel)
		if info.IsDir() && !strings.HasSuffix(header.Name, "/") {
			header.Name += "/"
		}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err := io.Copy(tw, f); err != nil {
			return err
		}
		if buf.Len() > domain.RepairArchiveLimit {
			return errors.New("repository archive exceeds the repair size limit")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	if buf.Len() > domain.RepairArchiveLimit {
		return nil, errors.New("repository archive exceeds the repair size limit")
	}
	return buf.Bytes(), nil
}

func runGit(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.TempDir(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(out)))
	}
	return nil
}

func sanitizeGitError(msg, token string) string {
	if token == "" {
		return msg
	}
	return strings.ReplaceAll(msg, token, "[REDACTED]")
}
