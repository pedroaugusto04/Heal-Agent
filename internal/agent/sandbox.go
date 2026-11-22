package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const sandboxHome = "/home/heal"

// isolatedCommand runs both codex and agy inside a unified bubblewrap (bwrap) sandbox.
// It isolates the host user's $HOME while exposing host toolchains read-only and mounting
// dedicated package caches for fast builds and dependency installations.
func (r agentRunner) isolatedCommand(ctx context.Context, repo, scratchDir string, args []string) (*exec.Cmd, error) {
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return nil, fmt.Errorf("repository repair requires bubblewrap: %w", err)
	}
	options, err := r.buildBwrapOptions(repo, scratchDir, args)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bwrap, options...)
	cmd.WaitDelay = time.Second
	return cmd, nil
}

func (r agentRunner) buildBwrapOptions(repo, scratchDir string, args []string) ([]string, error) {
	program, err := filepath.EvalSymlinks(r.path)
	if err != nil {
		return nil, err
	}
	hostHome := os.Getenv("HOME")
	options := []string{
		"--die-with-parent", "--new-session",
		"--unshare-pid", "--unshare-ipc", "--unshare-uts",
		"--proc", "/proc", "--dev", "/dev",
		"--tmpfs", "/tmp", "--tmpfs", "/run", "--tmpfs", sandboxHome,
		"--ro-bind", "/usr", "/usr",
		"--clearenv",
		"--setenv", "HOME", sandboxHome,
		"--setenv", "LANG", "C.UTF-8",
		"--bind", repo, repo,
		"--chdir", repo,
	}
	if scratchDir != "" {
		options = append(options, "--bind", scratchDir, scratchDir)
	}
	for _, sysPath := range []string{
		"/bin", "/sbin", "/lib", "/lib64", "/snap",
		"/etc/ssl", "/etc/ca-certificates", "/etc/pki",
		"/etc/resolv.conf", "/etc/hosts", "/etc/nsswitch.conf",
		"/etc/passwd", "/etc/group", "/etc/localtime",
	} {
		options = append(options, "--ro-bind-try", sysPath, sysPath)
	}

	pathEntries := []string{"/usr/local/bin", "/usr/bin", "/bin", "/snap/bin"}
	options, pathEntries = mountHostToolchains(options, pathEntries, hostHome, program)
	options = mountDedicatedCaches(options, hostHome)
	options = r.mountAgentAuth(options, hostHome)
	options = append(options, "--setenv", "PATH", strings.Join(pathEntries, ":"))
	options = append(options, "--", program)
	return append(options, args...), nil
}

func mountHostToolchains(options, pathEntries []string, hostHome, program string) ([]string, []string) {
	if !strings.HasPrefix(program, "/usr/") && !strings.HasPrefix(program, "/snap/") {
		options = append(options, "--ro-bind", program, program)
	}
	if hostHome != "" {
		nvmDir := filepath.Join(hostHome, ".nvm")
		if info, err := os.Stat(nvmDir); err == nil && info.IsDir() {
			options = append(options, "--ro-bind-try", nvmDir, nvmDir)
		}
		cargoBin := filepath.Join(hostHome, ".cargo", "bin")
		if info, err := os.Stat(cargoBin); err == nil && info.IsDir() {
			options = append(options, "--ro-bind-try", cargoBin, cargoBin)
			pathEntries = append([]string{cargoBin}, pathEntries...)
		}
		rustupDir := filepath.Join(hostHome, ".rustup")
		if info, err := os.Stat(rustupDir); err == nil && info.IsDir() {
			options = append(options, "--ro-bind-try", rustupDir, rustupDir, "--setenv", "RUSTUP_HOME", rustupDir)
		}
	}
	for _, tool := range []string{"node", "npm", "pnpm", "yarn", "go", "uv", "uvx"} {
		toolPath, err := exec.LookPath(tool)
		if err != nil {
			continue
		}
		resolved, err := filepath.EvalSymlinks(toolPath)
		if err != nil {
			continue
		}
		dir := filepath.Dir(resolved)
		if !strings.HasPrefix(resolved, "/usr/") && !strings.HasPrefix(resolved, "/bin/") && !strings.HasPrefix(resolved, "/snap/") {
			options = append(options, "--ro-bind-try", resolved, resolved)
		}
		if !containsString(pathEntries, dir) {
			pathEntries = append([]string{dir}, pathEntries...)
		}
	}
	return options, pathEntries
}

func mountDedicatedCaches(options []string, hostHome string) []string {
	if hostHome == "" {
		return options
	}
	cacheRoot := filepath.Join(hostHome, ".cache", "heal-agent")
	caches := []struct {
		subdir  string
		dest    string
		envName string
	}{
		{"go-build", sandboxHome + "/.cache/go-build", "GOCACHE"},
		{"go-mod", sandboxHome + "/go/pkg/mod", "GOMODCACHE"},
		{"npm", sandboxHome + "/.cache/npm", "NPM_CONFIG_CACHE"},
		{"uv", sandboxHome + "/.cache/uv", "UV_CACHE_DIR"},
	}
	for _, c := range caches {
		hostDir := filepath.Join(cacheRoot, c.subdir)
		if err := os.MkdirAll(hostDir, 0700); err != nil {
			continue
		}
		options = append(options, "--bind", hostDir, c.dest, "--setenv", c.envName, c.dest)
	}
	return options
}

func (r agentRunner) mountAgentAuth(options []string, hostHome string) []string {
	for _, envKey := range []string{"OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if val, ok := os.LookupEnv(envKey); ok && val != "" {
			options = append(options, "--setenv", envKey, val)
		}
	}
	if hostHome == "" {
		return options
	}
	if r.provider == agentCodex {
		codexHome := strings.TrimSpace(os.Getenv("CODEX_HOME"))
		if codexHome == "" && hostHome != "" {
			codexHome = filepath.Join(hostHome, ".codex")
		}
		if codexHome != "" {
			codexAuth := filepath.Join(codexHome, "auth.json")
			if info, err := os.Stat(codexAuth); err == nil && info.Mode().IsRegular() {
				dest := sandboxHome + "/.codex/auth.json"
				options = append(options, "--bind", codexAuth, dest, "--setenv", "CODEX_HOME", sandboxHome+"/.codex")
			}
		}
		return options
	}
	agyAuth := filepath.Join(hostHome, ".gemini", "antigravity-cli")
	if info, err := os.Stat(agyAuth); err == nil && info.IsDir() {
		options = append(options, "--bind", agyAuth, sandboxHome+"/.gemini/antigravity-cli")
	}
	return options
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}
