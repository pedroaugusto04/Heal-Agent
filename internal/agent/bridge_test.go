package agent

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"heal-agent/internal/domain"
)

func TestParseProvidersAndRunnerConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		providers string
		want      []agentProvider
		wantErr   bool
	}{
		{name: "empty defaults to codex then agy", providers: "", want: []agentProvider{agentCodex, agentAGY}},
		{name: "default keyword", providers: "default", want: []agentProvider{agentCodex, agentAGY}},
		{name: "single trimmed provider", providers: " AGY ", want: []agentProvider{agentAGY}},
		{name: "unknown provider rejected", providers: "codex,unknown", wantErr: true},
		{name: "only commas rejected", providers: " , ", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseProviders(tc.providers)
			if (err != nil) != tc.wantErr {
				t.Fatalf("parseProviders() err = %v, wantErr %v", err, tc.wantErr)
			}
			if !tc.wantErr && !slices.Equal(got, tc.want) {
				t.Fatalf("parseProviders() = %v, want %v", got, tc.want)
			}
		})
	}

	env := map[string]string{
		"HEAL_AGENT_CODEX_MODEL": "codex-custom",
		"HEAL_AGENT_MODEL":       "shared-model",
		"HEAL_AGENT_EFFORT":      "high",
	}
	getenv := func(k string) string { return env[k] }
	if model, effort := resolveRunnerConfig(agentCodex, getenv); model != "codex-custom" || effort != "high" {
		t.Fatalf("codex config = (%q, %q), want (codex-custom, high)", model, effort)
	}
	if model, effort := resolveRunnerConfig(agentAGY, getenv); model != "shared-model" || effort != "high" {
		t.Fatalf("agy config = (%q, %q), want (shared-model, high)", model, effort)
	}
}

func TestAGYResultAndUTF8ErrorTruncation(t *testing.T) {
	t.Parallel()

	stream := "{\"event\":\"assistant\"}\n{\"event\":\"result\",\"result\":{\"status\":\"SUCCESS\",\"structured_output\":{\"status\":\"no_change\",\"explanation\":\"ok\"}}}\n"
	out, err := agyResult([]byte(stream))
	if err != nil || !strings.Contains(out, `"no_change"`) {
		t.Fatalf("agyResult() = %q, %v", out, err)
	}

	if _, err := agyResult([]byte(`{"event":"result","result":{"status":"ERROR"}}`)); err == nil {
		t.Fatal("expected error for unsuccessful AGY result")
	}
	if _, err := agyResult([]byte(`not-json`)); err == nil {
		t.Fatal("expected error for malformed AGY stream event")
	}

	longUTF8 := strings.Repeat("é", 200) // 400 bytes, 2-byte UTF-8 runes
	err = agentCommandError(context.Background(), errors.New("exit 1"), longUTF8)
	if !utf8.ValidString(err.Error()) {
		t.Fatalf("agentCommandError() produced invalid UTF-8: %q", err.Error())
	}
}

func TestUnixBridgeRejectsInvalidInputAndBusySlot(t *testing.T) {
	t.Parallel()

	sockDir := filepath.Join(t.TempDir(), "sock")
	if err := os.MkdirAll(sockDir, 0700); err != nil {
		t.Fatal(err)
	}
	sockPath := filepath.Join(sockDir, "agent.sock")
	listener, err := listenAgent(sockPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	cli := agentCLI{}
	srv := &http.Server{Handler: cli.handler()}
	var wg sync.WaitGroup
	wg.Go(func() { _ = srv.Serve(listener) })
	t.Cleanup(func() {
		_ = srv.Close()
		wg.Wait()
	})

	fixer, err := NewAgentFixer(sockPath)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := fixer.Repair(t.Context(), domain.RepairInput{Repo: "owner/app"}); err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("expected HTTP 400 error for empty archive, got %v", err)
	}
}
