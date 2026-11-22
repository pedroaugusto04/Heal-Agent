package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"heal-agent/internal/agent"
	"heal-agent/internal/github"
	"heal-agent/internal/storage"
	"heal-agent/internal/worker"
)

const usageText = "heal-agent [serve | bridge [codex|agy|codex,agy] /absolute/path/to/agent.sock]"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := runCommand(ctx, os.Args[1:], envLookup, os.Stdout)
	stop()
	if err != nil {
		slog.Error("heal-agent stopped", "error", err)
		os.Exit(1)
	}
}

func runCommand(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	if len(args) == 0 || (len(args) == 1 && args[0] == "serve") {
		cfg, err := loadServerConfig(getenv)
		if err != nil {
			return err
		}
		return runServer(ctx, cfg)
	}
	switch args[0] {
	case "bridge":
		var providers, socket string
		switch len(args) {
		case 2:
			socket = args[1]
			providers = strings.TrimSpace(getenv("HEAL_AGENT_PROVIDERS"))
			if providers == "" {
				providers = strings.TrimSpace(getenv("HEAL_AGENT_PROVIDER"))
			}
			if providers == "" {
				providers = "codex,agy"
			}
		case 3:
			providers = args[1]
			socket = args[2]
		default:
			return errors.New("usage: heal-agent bridge [codex|agy|codex,agy] /absolute/path/to/agent.sock")
		}
		return agent.RunAgentBridge(ctx, providers, socket, getenv)
	case "help", "-h", "--help":
		_, err := fmt.Fprintln(out, "Usage:", usageText)
		return err
	default:
		return fmt.Errorf("unknown command %q (usage: %s)", args[0], usageText)
	}
}

func runServer(ctx context.Context, cfg ServerConfig) (err error) {
	store, err := storage.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, store.Close()) }()

	ghClient, err := github.NewClient(cfg.GitHubToken, cfg.GitHubAPIURL, cfg.GitHubGitURL)
	if err != nil {
		return err
	}
	agentFixer, err := agent.NewAgentFixer(cfg.SocketPath)
	if err != nil {
		return err
	}
	repairWorker, err := worker.NewWorker(store, ghClient, agentFixer, cfg.Notifier, cfg.PRDelivery)
	if err != nil {
		return err
	}
	webhookHandler, err := github.NewWebhookHandler(store, github.WebhookConfig{
		Secret:           cfg.WebhookSecret,
		TriggerLabel:     cfg.TriggerLabel,
		AllowedRepos:     cfg.AllowedRepos,
		AllowedAuthors:   cfg.AllowedAuthors,
		AllowedWorkflows: cfg.AllowedWorkflows,
		IgnoredWorkflows: cfg.IgnoredWorkflows,
		BotLogins:        cfg.BotLogins,
	})
	if err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.Handle("POST /webhooks/github", webhookHandler)

	listener, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.ListenAddr, err)
	}

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	var serveErr error

	slog.Info("heal-agent server listening", "addr", listener.Addr().String(), "repos", cfg.AllowedRepos, "trigger_label", cfg.TriggerLabel)
	wg.Go(func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr = fmt.Errorf("serve HTTP: %w", err)
			cancel()
		}
	})
	wg.Go(func() {
		repairWorker.Run(ctx)
	})

	<-ctx.Done()
	cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	shutdownErr := srv.Shutdown(shutdownCtx)
	wg.Wait()
	return errors.Join(serveErr, shutdownErr)
}
