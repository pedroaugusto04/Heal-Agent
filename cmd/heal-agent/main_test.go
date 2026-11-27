package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadServerConfigAndCLIValidation(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"HEAL_AGENT_WEBHOOK_SECRET":     "my-secret",
		"HEAL_AGENT_GITHUB_TOKEN":       "ghp_test123",
		"HEAL_AGENT_REPOS":              "pedroduarte/*, org/service",
		"HEAL_AGENT_TELEGRAM_BOT_TOKEN": "12345:abcde",
		"HEAL_AGENT_TELEGRAM_CHAT_ID":   "-100123",
	}
	getenv := func(k string) string { return env[k] }

	cfg, err := loadServerConfig(getenv)
	if err != nil {
		t.Fatalf("loadServerConfig() error = %v", err)
	}
	if cfg.ListenAddr != ":8080" || cfg.TriggerLabel != "heal-agent" || len(cfg.AllowedRepos) != 2 {
		t.Fatalf("unexpected ServerConfig defaults: %+v", cfg)
	}

	env["HEAL_AGENT_PR_DELIVERY"] = "draft-pr"
	if _, err := loadServerConfig(getenv); err == nil {
		t.Fatal("expected error for invalid HEAL_AGENT_PR_DELIVERY")
	}
	env["HEAL_AGENT_PR_DELIVERY"] = "draft_pr"
	if cfg, err := loadServerConfig(getenv); err != nil || cfg.PRDelivery != "draft_pr" {
		t.Fatalf("loadServerConfig(draft_pr) = %+v, %v", cfg, err)
	}
	delete(env, "HEAL_AGENT_PR_DELIVERY")

	var out bytes.Buffer
	if err := runCommand(context.Background(), []string{"--help"}, getenv, &out); err != nil {
		t.Fatalf("runCommand(--help) error = %v", err)
	}
	if !strings.Contains(out.String(), "heal-agent [serve | bridge") {
		t.Fatalf("help output = %q", out.String())
	}

	if err := runCommand(context.Background(), []string{"unknown"}, getenv, &out); err == nil {
		t.Fatal("expected error for unknown command")
	}

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(500*time.Millisecond, cancel)
	srvEnv := map[string]string{
		"HEAL_AGENT_LISTEN_ADDR":    "127.0.0.1:0",
		"HEAL_AGENT_DB_PATH":        filepath.Join(t.TempDir(), "srv.db"),
		"HEAL_AGENT_SOCKET":         "/run/heal-agent/agent.sock",
		"HEAL_AGENT_WEBHOOK_SECRET": "my-secret",
		"HEAL_AGENT_GITHUB_TOKEN":   "ghp_test123",
		"HEAL_AGENT_REPOS":          "pedroduarte/*",
	}
	if err := runCommand(ctx, []string{"serve"}, func(k string) string { return srvEnv[k] }, &out); err != nil {
		t.Fatalf("runCommand(serve) clean shutdown error = %v", err)
	}
}
