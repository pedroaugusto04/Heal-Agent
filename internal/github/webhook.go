package github

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"heal-agent/internal/domain"
)

const maxWebhookBodyBytes = 2 << 20

type JobQueue interface {
	EnqueueJob(ctx context.Context, job domain.IssueJob, now time.Time) (bool, error)
}

type WebhookConfig struct {
	Secret           string
	TriggerLabel     string
	AllowedRepos     []string
	AllowedAuthors   []string
	AllowedWorkflows []string
	IgnoredWorkflows []string
	BotLogins        []string
	Now              func() time.Time
}

type WebhookHandler struct {
	queue            JobQueue
	secret           []byte
	triggerLabel     string
	allowedRepos     []string
	allowedAuthors   map[string]struct{}
	allowedWorkflows []string
	ignoredWorkflows []string
	botLogins        map[string]struct{}
	now              func() time.Time
}

func NewWebhookHandler(queue JobQueue, cfg WebhookConfig) (*WebhookHandler, error) {
	if queue == nil {
		return nil, errors.New("webhook handler requires a job queue")
	}
	secret := strings.TrimSpace(cfg.Secret)
	if secret == "" {
		return nil, errors.New("webhook secret is required")
	}
	label := strings.ToLower(strings.TrimSpace(cfg.TriggerLabel))
	if label == "" {
		label = "heal-agent"
	}
	repos := normalizeList(cfg.AllowedRepos)
	if len(repos) == 0 {
		return nil, errors.New("at least one allowed repository is required")
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &WebhookHandler{
		queue:            queue,
		secret:           []byte(secret),
		triggerLabel:     label,
		allowedRepos:     repos,
		allowedAuthors:   normalizeSet(cfg.AllowedAuthors),
		allowedWorkflows: normalizeList(cfg.AllowedWorkflows),
		ignoredWorkflows: normalizeList(cfg.IgnoredWorkflows),
		botLogins:        normalizeSet(cfg.BotLogins),
		now:              nowFn,
	}, nil
}

func normalizeList(items []string) []string {
	var out []string
	for _, item := range items {
		if trimmed := strings.ToLower(strings.TrimSpace(item)); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func normalizeSet(items []string) map[string]struct{} {
	out := make(map[string]struct{}, len(items))
	for _, item := range items {
		if trimmed := strings.ToLower(strings.TrimSpace(item)); trimmed != "" {
			out[trimmed] = struct{}{}
		}
	}
	return out
}

func (h *WebhookHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBodyBytes+1))
	if err != nil {
		slog.Warn("Failed to read webhook body", "error", err)
		http.Error(w, "failed to read request body", http.StatusBadRequest)
		return
	}
	if len(body) > maxWebhookBodyBytes {
		slog.Warn("Webhook payload exceeded size limit", "bytes", len(body))
		http.Error(w, "webhook payload exceeds maximum size", http.StatusRequestEntityTooLarge)
		return
	}
	if !verifySignature(h.secret, r.Header.Get("X-Hub-Signature-256"), body) {
		slog.Warn("Rejected webhook with invalid signature", "event", r.Header.Get("X-GitHub-Event"))
		http.Error(w, "invalid webhook signature", http.StatusUnauthorized)
		return
	}
	event := r.Header.Get("X-GitHub-Event")
	switch event {
	case "ping":
		w.WriteHeader(http.StatusOK)
	case "issues":
		h.enqueueEvent(w, r, event, h.parseIssueEvent, body)
	case "workflow_run":
		h.enqueueEvent(w, r, event, h.parseWorkflowRunEvent, body)
	default:
		w.WriteHeader(http.StatusOK)
	}
}

func (h *WebhookHandler) enqueueEvent(w http.ResponseWriter, r *http.Request, event string, parse func([]byte) (domain.IssueJob, bool, error), body []byte) {
	job, ok, err := parse(body)
	if err != nil {
		slog.Warn("Invalid GitHub webhook payload", "event", event, "error", err)
		http.Error(w, fmt.Sprintf("invalid %s payload", event), http.StatusBadRequest)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusOK)
		return
	}
	enqueued, err := h.queue.EnqueueJob(r.Context(), job, h.now())
	if err != nil {
		slog.Error("Failed to enqueue webhook repair job", "event", event, "repo", job.Repo, "error", err)
		http.Error(w, "failed to enqueue repair job", http.StatusInternalServerError)
		return
	}
	if !enqueued {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

type issueWebhookPayload struct {
	Action string `json:"action"`
	Label  struct {
		Name string `json:"name"`
	} `json:"label"`
	Issue struct {
		Number      int             `json:"number"`
		HTMLURL     string          `json:"html_url"`
		Title       string          `json:"title"`
		Body        string          `json:"body"`
		State       string          `json:"state"`
		PullRequest json.RawMessage `json:"pull_request"`
		User        struct {
			Login string `json:"login"`
		} `json:"user"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	} `json:"issue"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	Sender struct {
		Login string `json:"login"`
	} `json:"sender"`
}

func (h *WebhookHandler) parseIssueEvent(body []byte) (domain.IssueJob, bool, error) {
	var payload issueWebhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return domain.IssueJob{}, false, fmt.Errorf("decode webhook payload: %w", err)
	}
	if len(payload.Issue.PullRequest) > 0 && string(payload.Issue.PullRequest) != "null" {
		return domain.IssueJob{}, false, nil
	}
	if !strings.EqualFold(payload.Issue.State, "open") {
		return domain.IssueJob{}, false, nil
	}
	switch payload.Action {
	case "opened", "reopened":
	case "labeled":
		if !strings.EqualFold(strings.TrimSpace(payload.Label.Name), h.triggerLabel) {
			return domain.IssueJob{}, false, nil
		}
	default:
		return domain.IssueJob{}, false, nil
	}
	if !h.hasTriggerLabel(payload.Issue.Labels) {
		return domain.IssueJob{}, false, nil
	}
	repo := strings.TrimSpace(payload.Repository.FullName)
	if !ValidRepo(repo) || !h.repoAllowed(repo) {
		return domain.IssueJob{}, false, nil
	}
	if !h.authorAllowed(payload.Issue.User.Login, payload.Sender.Login) {
		return domain.IssueJob{}, false, nil
	}
	if payload.Issue.Number <= 0 || strings.TrimSpace(payload.Issue.HTMLURL) == "" || strings.TrimSpace(payload.Issue.Title) == "" {
		return domain.IssueJob{}, false, errors.New("issue payload is missing mandatory identity fields")
	}
	return domain.IssueJob{
		Repo:        repo,
		IssueNumber: payload.Issue.Number,
		IssueURL:    strings.TrimSpace(payload.Issue.HTMLURL),
		Title:       strings.TrimSpace(payload.Issue.Title),
		Body:        payload.Issue.Body,
		Revision:    domain.ExtractDeployedRevision(payload.Issue.Body),
	}, true, nil
}

func (h *WebhookHandler) hasTriggerLabel(labels []struct {
	Name string `json:"name"`
}) bool {
	for _, l := range labels {
		if strings.EqualFold(strings.TrimSpace(l.Name), h.triggerLabel) {
			return true
		}
	}
	return false
}

func (h *WebhookHandler) repoAllowed(repo string) bool {
	lower := strings.ToLower(repo)
	owner, _, _ := strings.Cut(lower, "/")
	for _, pattern := range h.allowedRepos {
		if pattern == lower || pattern == owner+"/*" || pattern == "*" {
			return true
		}
	}
	return false
}

func (h *WebhookHandler) authorAllowed(issueAuthor, sender string) bool {
	if len(h.allowedAuthors) == 0 {
		return true
	}
	_, okSender := h.allowedAuthors[strings.ToLower(strings.TrimSpace(sender))]
	if okSender {
		return true
	}
	_, okAuthor := h.allowedAuthors[strings.ToLower(strings.TrimSpace(issueAuthor))]
	return okAuthor
}

func verifySignature(secret []byte, header string, body []byte) bool {
	sigHex, ok := strings.CutPrefix(strings.TrimSpace(header), "sha256=")
	if !ok {
		return false
	}
	sig, err := hex.DecodeString(sigHex)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return hmac.Equal(sig, mac.Sum(nil))
}
