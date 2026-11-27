package notify_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"heal-agent/internal/domain"
	"heal-agent/internal/notify"
)

func TestTelegramAndGenericWebhookNotifications(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var telegramChatID string
	var telegramBody string
	var webhookPayload map[string]any

	mux := http.NewServeMux()
	mux.HandleFunc("POST /bot123456:secret_token/sendMessage", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ChatID    string `json:"chat_id"`
			Text      string `json:"text"`
			ParseMode string `json:"parse_mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		telegramChatID = body.ChatID
		telegramBody = body.Text
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /hook", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&webhookPayload); err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusNoContent)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	tg, err := notify.NewTelegramWithBaseURL(srv.URL, "123456:secret_token", "-100999")
	if err != nil {
		t.Fatal(err)
	}
	wh, err := notify.NewWebhook(srv.URL + "/hook")
	if err != nil {
		t.Fatal(err)
	}

	multi := notify.Multi{Targets: []domain.Notifier{tg, wh}}
	job := domain.IssueJob{
		ID:          1,
		Repo:        "owner/service",
		IssueNumber: 42,
		IssueURL:    "https://github.com/owner/service/issues/42",
		Title:       "Panic on startup",
		Outcome: domain.RepairOutcome{
			Summary: "Draft PR opened for CI and review. Fixed nil map initialization.",
			PRURL:   "https://github.com/owner/service/pull/43",
		},
	}

	if err := multi.Notify(ctx, job); err != nil {
		t.Fatalf("Multi.Notify() error = %v", err)
	}

	if telegramChatID != "-100999" || !strings.Contains(telegramBody, "Draft PR Opened") || !strings.Contains(telegramBody, "pull/43") {
		t.Fatalf("unexpected telegram delivery: chat=%q text=%q", telegramChatID, telegramBody)
	}
	if webhookPayload["repo"] != "owner/service" || webhookPayload["pr_url"] != "https://github.com/owner/service/pull/43" {
		t.Fatalf("unexpected generic webhook payload: %+v", webhookPayload)
	}
}

func TestTelegramSkipsOutcomeWithoutDraft(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	telegram, err := notify.NewTelegramWithBaseURL(server.URL, "12345:secret", "100")
	if err != nil {
		t.Fatal(err)
	}
	if err := telegram.Notify(context.Background(), domain.IssueJob{Outcome: domain.RepairOutcome{
		Summary: "No change justified", CloseIssue: true,
	}}); err != nil {
		t.Fatal(err)
	}
	if requests != 0 {
		t.Fatalf("Telegram received %d messages without a draft PR", requests)
	}
}

func TestGenericWebhookDistinctIdempotencyKeysForCIBranchJobs(t *testing.T) {
	t.Parallel()
	var keys []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)

	wh, err := notify.NewWebhook(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, rev := range []string{"1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"} {
		err := wh.Notify(t.Context(), domain.IssueJob{
			Kind:       domain.JobKindCIBranch,
			Repo:       "owner/service",
			HeadBranch: "main",
			Revision:   rev,
			Outcome:    domain.RepairOutcome{Summary: "Draft PR opened"},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(keys) != 2 || keys[0] == "" || keys[0] == keys[1] {
		t.Fatalf("Idempotency-Key headers = %v, want 2 distinct non-empty keys", keys)
	}
}
