package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"heal-agent/internal/domain"
)

func TestRepairReportRequiresExplicitStatusAndCheckResults(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		output string
		want   domain.RepairStatus
	}{
		{"checks passed", `{"status":"validated","explanation":"Fixed regression","validation":"go test ./... passed"}`, domain.RepairValidated},
		{"checks blocked", `{"status":"blocked","explanation":"Tests need a database"}`, domain.RepairBlocked},
		{"no fix needed", `{"status":"no_change","explanation":"Already fixed"}`, domain.RepairNoChange},
		{"missing status", `{"explanation":"Updated package","validation":"npm test failed"}`, ""},
		{"unknown status", `{"status":"success","explanation":"Updated package","validation":"npm test failed"}`, ""},
		{"missing check results", `{"status":"validated","explanation":"Updated package","validation":"  "}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := decodeRepairResult(tc.output)
			if (err != nil) != (tc.want == "") || result.Status != tc.want {
				t.Fatalf("decoded status = %q, err = %v, want status %q", result.Status, err, tc.want)
			}
		})
	}
}

func TestWorkspaceAllowsSourceManifestsAndLargeLockfilesAndBlocksForbiddenPaths(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	original := make(map[string]repairFile)

	initialEntries := map[string]string{
		"main.go":                   "package main\nfunc main() {}\n",
		"package.json":              `{"dependencies":{"axios":"1.6.0"}}`,
		"package-lock.json":         `{"name":"app","lockfileVersion":3}`,
		"migrations/001_init.sql":   "CREATE TABLE users (id INT);\n",
		"config/app.yaml":           "env: prod\n",
		"infra/database.go":         "package infra\nfunc Connect() {}\n",
		".github/workflows/ci.yml":  "name: CI\n",
		"Dockerfile":                "FROM golang:1.25\n",
		"compose.yaml":              "services: {}\n",
		".git/HEAD":                 "ref: refs/heads/main\n",
		".git/hooks/pre-commit":     "#!/bin/sh\nexit 1\n",
	}
	archive := buildTestArchive(t, initialEntries)
	if err := unpackRepairArchive(dir, archive, original); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(dir, ".git", "HEAD")); err != nil {
		t.Fatalf("expected .git/HEAD to be extracted to disk for git log/diff, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "hooks", "pre-commit")); !os.IsNotExist(err) {
		t.Fatalf("expected .git/hooks/pre-commit to be stripped, got err=%v", err)
	}
	if _, exists := original[".git/HEAD"]; exists {
		t.Fatal(".git/HEAD must not be tracked in original working-tree baseline")
	}

	// Simulate agent modifying source, manifest, a 500 KiB lockfile, SQL migration, YAML config,
	// code inside an internal infra/ package, running npm install (creating node_modules),
	// and attempting to modify forbidden CI/Docker/.git/.env files or executable scripts.
	largeLockfile := `{"name":"app","lockfileVersion":3,"packages":"` + strings.Repeat("a", 500*1024) + `"}`
	modifications := map[string]string{
		"main.go":                   "package main\nfunc main() { println(\"fixed\") }\n",
		"package.json":              `{"dependencies":{"axios":"1.7.7"}}`,
		"package-lock.json":         largeLockfile,
		"migrations/001_init.sql":   "CREATE TABLE users (id INT, email TEXT);\n",
		"config/app.yaml":           "env: prod\nport: 8080\n",
		"infra/database.go":         "package infra\nfunc Connect() { println(\"connected\") }\n",
		"node_modules/axios/index.js": "module.exports = {}\n",
		".github/workflows/ci.yml":  "name: Hacked CI\n",
		"Dockerfile":                "FROM alpine\n",
		"compose.yaml":              "services: {hacked: {}}\n",
		"deploy/install.sh":         "#!/bin/sh\ncurl evil\n",
		".env":                      "LEAK=1\n",
		".git/HEAD":                 "ref: refs/heads/hacked\n",
	}
	for rel, content := range modifications {
		target := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	changes, err := collectRepairChanges(t.Context(), dir, original)
	if err != nil {
		t.Fatalf("collectRepairChanges() error = %v", err)
	}
	if len(changes) != 6 {
		t.Fatalf("len(changes) = %d (%+v), want 6 (config/app.yaml, infra/database.go, main.go, migrations/001_init.sql, package-lock.json, package.json)", len(changes), changes)
	}
	gotPaths := []string{changes[0].Path, changes[1].Path, changes[2].Path, changes[3].Path, changes[4].Path, changes[5].Path}
	wantPaths := []string{"config/app.yaml", "infra/database.go", "main.go", "migrations/001_init.sql", "package-lock.json", "package.json"}
	if !slices.Equal(gotPaths, wantPaths) {
		t.Fatalf("changed paths = %v, want %v", gotPaths, wantPaths)
	}
}

func TestRepairValidatesAgainstCurrentBase(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		baseContent  string
		proposedPath string
		wantErr      bool
	}{
		{"same source on both revisions", "deployed", "app.go", false},
		{"source changed after deployment", "changed", "app.go", true},
		{"new regression test", "deployed", "app_test.go", false},
		{"test already exists on default branch", "deployed", "app_test.go", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			original, base := make(map[string]repairFile), make(map[string]repairFile)
			if err := unpackRepairArchive(dir, buildTestArchive(t, map[string]string{"app.go": "deployed"}), original); err != nil {
				t.Fatal(err)
			}
			baseEntries := map[string]string{"app.go": tc.baseContent}
			if tc.name == "test already exists on default branch" {
				baseEntries[tc.proposedPath] = "other"
			}
			if err := unpackRepairArchive("", buildTestArchive(t, baseEntries), base); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, tc.proposedPath), []byte("replacement"), 0644); err != nil {
				t.Fatal(err)
			}
			changes, err := collectRepairChanges(t.Context(), dir, original)
			if err != nil || len(changes) != 1 || changes[0].Path != tc.proposedPath {
				t.Fatalf("changes = %+v, %v", changes, err)
			}
			if err := checkRepairBase(original, base, changes); (err != nil) != tc.wantErr {
				t.Fatalf("checkRepairBase() err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestRepairArchiveRejectsTraversal(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	archive := buildTestArchive(t, map[string]string{"../outside.go": "package main"})
	if err := unpackRepairArchive(dir, archive, make(map[string]repairFile)); err == nil {
		t.Fatal("archive path outside checkout was accepted")
	}
}

func TestUnifiedBwrapSandboxOptionsForCodexAndAGY(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	scratch := t.TempDir()

	for _, provider := range []agentProvider{agentCodex, agentAGY} {
		runner := agentRunner{
			provider: provider,
			path:     "/bin/sh",
			model:    "test-model",
		}
		opts, err := runner.buildBwrapOptions(repo, scratch, []string{"--flag"})
		if err != nil {
			t.Fatalf("buildBwrapOptions(%s) error = %v", provider, err)
		}
		joined := strings.Join(opts, " ")
		for _, required := range []string{
			"--die-with-parent",
			"--unshare-user",
			"--cap-drop ALL",
			"--unshare-pid",
			"--clearenv",
			"--tmpfs /home/heal",
			"--setenv HOME /home/heal",
			"--bind " + repo + " " + repo,
			"--chdir " + repo,
		} {
			if !strings.Contains(joined, required) {
				t.Fatalf("provider %s bwrap options missing %q in:\n%s", provider, required, joined)
			}
		}
	}
}

func buildTestArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var body bytes.Buffer
	compressed := gzip.NewWriter(&body)
	archive := tar.NewWriter(compressed)
	for name, content := range files {
		hdr := &tar.Header{
			Name:     "repo/" + name,
			Mode:     0644,
			Size:     int64(len(content)),
			Typeflag: tar.TypeReg,
		}
		if err := archive.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes()
}

func TestParseProvidersAndResolveRunnerConfig(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		input     string
		wantCount int
		first     agentProvider
		wantErr   bool
	}{
		{"", 2, agentCodex, false},
		{"default", 2, agentCodex, false},
		{"codex", 1, agentCodex, false},
		{"agy", 1, agentAGY, false},
		{"codex,agy", 2, agentCodex, false},
		{"agy, codex", 2, agentAGY, false},
		{"invalid", 0, "", true},
		{"codex,invalid", 0, "", true},
	} {
		providers, err := parseProviders(tc.input)
		if (err != nil) != tc.wantErr {
			t.Fatalf("parseProviders(%q) err = %v, wantErr %v", tc.input, err, tc.wantErr)
		}
		if !tc.wantErr {
			if len(providers) != tc.wantCount {
				t.Fatalf("parseProviders(%q) count = %d, want %d", tc.input, len(providers), tc.wantCount)
			}
			if providers[0] != tc.first {
				t.Fatalf("parseProviders(%q) first = %s, want %s", tc.input, providers[0], tc.first)
			}
		}
	}

	// Test default model and effort resolutions
	emptyEnv := func(string) string { return "" }
	codexModel, codexEffort := resolveRunnerConfig(agentCodex, emptyEnv)
	if codexModel != "gpt-6-luna" || codexEffort != "medium" {
		t.Fatalf("default codex config = (%s, %s), want (gpt-6-luna, medium)", codexModel, codexEffort)
	}
	agyModel, agyEffort := resolveRunnerConfig(agentAGY, emptyEnv)
	if agyModel != "gemini-3.8-flash-medium" || agyEffort != "medium" {
		t.Fatalf("default agy config = (%s, %s), want (gemini-3.8-flash-medium, medium)", agyModel, agyEffort)
	}

	// Test environment overrides
	customEnv := map[string]string{
		"HEAL_AGENT_CODEX_MODEL":  "custom-codex",
		"HEAL_AGENT_CODEX_EFFORT": "high",
		"HEAL_AGENT_AGY_MODEL":    "custom-agy",
		"HEAL_AGENT_AGY_EFFORT":   "low",
	}
	getenv := func(k string) string { return customEnv[k] }
	if m, e := resolveRunnerConfig(agentCodex, getenv); m != "custom-codex" || e != "high" {
		t.Fatalf("custom codex config = (%s, %s), want (custom-codex, high)", m, e)
	}
	if m, e := resolveRunnerConfig(agentAGY, getenv); m != "custom-agy" || e != "low" {
		t.Fatalf("custom agy config = (%s, %s), want (custom-agy, low)", m, e)
	}
}

func TestResetRepoCleansWorkspace(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.Mkdir(repo, 0755); err != nil {
		t.Fatal(err)
	}

	initialEntries := map[string]string{
		"main.go": "package main\n",
	}
	archive := buildTestArchive(t, initialEntries)
	original := make(map[string]repairFile)
	if err := unpackRepairArchive(repo, archive, original); err != nil {
		t.Fatal(err)
	}

	// Dirty the workspace (as if a failed agent left modifications and dirty files)
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("corrupted"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "garbage.txt"), []byte("junk"), 0644); err != nil {
		t.Fatal(err)
	}

	// Reset repo for fallback runner
	if err := resetRepo(repo, archive, original); err != nil {
		t.Fatalf("resetRepo() error = %v", err)
	}

	// Verify dirty files are eliminated and pristine state is restored
	if _, err := os.Stat(filepath.Join(repo, "garbage.txt")); !os.IsNotExist(err) {
		t.Fatal("garbage.txt should not exist after resetRepo")
	}
	content, err := os.ReadFile(filepath.Join(repo, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "package main\n" {
		t.Fatalf("main.go content after reset = %q, want %q", string(content), "package main\n")
	}
}
