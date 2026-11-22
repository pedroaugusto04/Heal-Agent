package main

import (
	"errors"
	"os"
	"strings"

	"heal-agent/internal/domain"
	"heal-agent/internal/notify"
)

type ServerConfig struct {
	ListenAddr       string
	DBPath           string
	SocketPath       string
	WebhookSecret    string
	GitHubToken      string
	GitHubAPIURL     string
	GitHubGitURL     string
	TriggerLabel     string
	AllowedRepos     []string
	AllowedAuthors   []string
	AllowedWorkflows []string
	IgnoredWorkflows []string
	PRDelivery       string
	BotLogins        []string
	Notifier         domain.Notifier
}

func loadServerConfig(getenv func(string) string) (ServerConfig, error) {
	listenAddr := strings.TrimSpace(getenv("HEAL_AGENT_LISTEN_ADDR"))
	if listenAddr == "" {
		listenAddr = ":8080"
	}
	dbPath := strings.TrimSpace(getenv("HEAL_AGENT_DB_PATH"))
	if dbPath == "" {
		dbPath = "heal-agent.db"
	}
	socketPath := strings.TrimSpace(getenv("HEAL_AGENT_SOCKET"))
	if socketPath == "" {
		socketPath = "/run/heal-agent/agent.sock"
	}
	secret := strings.TrimSpace(getenv("HEAL_AGENT_WEBHOOK_SECRET"))
	if secret == "" {
		return ServerConfig{}, errors.New("HEAL_AGENT_WEBHOOK_SECRET is required")
	}
	ghToken := strings.TrimSpace(getenv("HEAL_AGENT_GITHUB_TOKEN"))
	if ghToken == "" {
		ghToken = strings.TrimSpace(getenv("GITHUB_TOKEN"))
	}
	if ghToken == "" {
		return ServerConfig{}, errors.New("HEAL_AGENT_GITHUB_TOKEN (or GITHUB_TOKEN) is required")
	}
	repos := splitCSV(getenv("HEAL_AGENT_REPOS"))
	if len(repos) == 0 {
		return ServerConfig{}, errors.New("HEAL_AGENT_REPOS is required (e.g. owner/repo or owner/*)")
	}
	triggerLabel := strings.TrimSpace(getenv("HEAL_AGENT_TRIGGER_LABEL"))
	if triggerLabel == "" {
		triggerLabel = "heal-agent"
	}
	notifier, err := buildNotifier(getenv)
	if err != nil {
		return ServerConfig{}, err
	}
	prDelivery := strings.ToLower(strings.TrimSpace(getenv("HEAL_AGENT_PR_DELIVERY")))
	if prDelivery == "" {
		prDelivery = "commit"
	}
	return ServerConfig{
		ListenAddr:       listenAddr,
		DBPath:           dbPath,
		SocketPath:       socketPath,
		WebhookSecret:    secret,
		GitHubToken:      ghToken,
		GitHubAPIURL:     strings.TrimSpace(getenv("HEAL_AGENT_GITHUB_API_URL")),
		GitHubGitURL:     strings.TrimSpace(getenv("HEAL_AGENT_GITHUB_GIT_URL")),
		TriggerLabel:     triggerLabel,
		AllowedRepos:     repos,
		AllowedAuthors:   splitCSV(getenv("HEAL_AGENT_ALLOWED_AUTHORS")),
		AllowedWorkflows: splitCSV(getenv("HEAL_AGENT_WORKFLOWS")),
		IgnoredWorkflows: splitCSV(getenv("HEAL_AGENT_IGNORE_WORKFLOWS")),
		PRDelivery:       prDelivery,
		BotLogins:        splitCSV(getenv("HEAL_AGENT_BOT_LOGINS")),
		Notifier:         notifier,
	}, nil
}

func buildNotifier(getenv func(string) string) (domain.Notifier, error) {
	webhookURL := strings.TrimSpace(getenv("HEAL_AGENT_WEBHOOK_URL"))
	if webhookURL == "" {
		webhookURL = strings.TrimSpace(getenv("WEBHOOK_URL"))
	}
	tgToken := strings.TrimSpace(getenv("HEAL_AGENT_TELEGRAM_BOT_TOKEN"))
	if tgToken == "" {
		tgToken = strings.TrimSpace(getenv("TELEGRAM_BOT_TOKEN"))
	}
	tgChat := strings.TrimSpace(getenv("HEAL_AGENT_TELEGRAM_CHAT_ID"))
	if tgChat == "" {
		tgChat = strings.TrimSpace(getenv("TELEGRAM_CHAT_ID"))
	}

	var targets []domain.Notifier
	if webhookURL != "" {
		wh, err := notify.NewWebhook(webhookURL)
		if err != nil {
			return nil, err
		}
		targets = append(targets, wh)
	}
	if tgToken != "" || tgChat != "" {
		tg, err := notify.NewTelegram(tgToken, tgChat)
		if err != nil {
			return nil, err
		}
		targets = append(targets, tg)
	}
	if len(targets) == 0 {
		return notify.Noop{}, nil
	}
	if len(targets) == 1 {
		return targets[0], nil
	}
	return notify.Multi{Targets: targets}, nil
}

func splitCSV(raw string) []string {
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func envLookup(key string) string {
	return os.Getenv(key)
}
