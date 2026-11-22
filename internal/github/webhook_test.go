package github_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"heal-agent/internal/github"
	"heal-agent/internal/storage"
)

func signPayload(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestWebhookHandlerValidationAndFiltering(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "webhook.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})

	const secret = "top-secret-webhook-key"
	fixedNow := time.Date(2026, 11, 21, 13, 30, 0, 0, time.UTC)

	handler, err := github.NewWebhookHandler(store, github.WebhookConfig{
		Secret:         secret,
		TriggerLabel:   "heal-agent",
		AllowedRepos:   []string{"pedro/exact-repo", "myorg/*"},
		AllowedAuthors: []string{"pedroduarte", "vigil-bot"},
		Now:            func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatal(err)
	}

	validIssueOpened := `{"action":"opened","issue":{"number":10,"html_url":"https://github.com/pedro/exact-repo/issues/10","title":"Panic in worker","body":"Deployed revision: ` + "`a1b2c3d4e5f60718293a4b5c6d7e8f9012345678`" + `","state":"open","user":{"login":"vigil-bot"},"labels":[{"name":"heal-agent"}]},"repository":{"full_name":"pedro/exact-repo"},"sender":{"login":"vigil-bot"}}`

	tests := []struct {
		name       string
		method     string
		event      string
		signature  string
		body       string
		wantStatus int
	}{
		{
			name:       "rejects non-POST method",
			method:     http.MethodGet,
			event:      "issues",
			body:       validIssueOpened,
			wantStatus: http.StatusMethodNotAllowed,
		},
		{
			name:       "rejects missing HMAC signature",
			method:     http.MethodPost,
			event:      "issues",
			signature:  "",
			body:       validIssueOpened,
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "rejects wrong HMAC signature",
			method:     http.MethodPost,
			event:      "issues",
			signature:  signPayload("wrong-secret", []byte(validIssueOpened)),
			body:       validIssueOpened,
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "accepts ping event with 200 OK",
			method:     http.MethodPost,
			event:      "ping",
			body:       `{"zen":"Keep it logically awesome."}`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "ignores non-issues event",
			method:     http.MethodPost,
			event:      "push",
			body:       `{"ref":"refs/heads/main"}`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "ignores pull request masquerading as issue",
			method:     http.MethodPost,
			event:      "issues",
			body:       `{"action":"opened","issue":{"number":11,"html_url":"https://github.com/pedro/exact-repo/pull/11","title":"PR","state":"open","pull_request":{"url":"https://api.github.com/..."},"user":{"login":"pedroduarte"},"labels":[{"name":"heal-agent"}]},"repository":{"full_name":"pedro/exact-repo"},"sender":{"login":"pedroduarte"}}`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "ignores issue without trigger label",
			method:     http.MethodPost,
			event:      "issues",
			body:       `{"action":"opened","issue":{"number":12,"html_url":"https://github.com/pedro/exact-repo/issues/12","title":"Bug","state":"open","user":{"login":"pedroduarte"},"labels":[{"name":"bug"}]},"repository":{"full_name":"pedro/exact-repo"},"sender":{"login":"pedroduarte"}}`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "ignores labeled action when newly added label is not trigger label",
			method:     http.MethodPost,
			event:      "issues",
			body:       `{"action":"labeled","label":{"name":"priority:high"},"issue":{"number":13,"html_url":"https://github.com/pedro/exact-repo/issues/13","title":"Bug","state":"open","user":{"login":"pedroduarte"},"labels":[{"name":"heal-agent"},{"name":"priority:high"}]},"repository":{"full_name":"pedro/exact-repo"},"sender":{"login":"pedroduarte"}}`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "ignores repository outside allowlist",
			method:     http.MethodPost,
			event:      "issues",
			body:       `{"action":"opened","issue":{"number":14,"html_url":"https://github.com/other/repo/issues/14","title":"Bug","state":"open","user":{"login":"pedroduarte"},"labels":[{"name":"heal-agent"}]},"repository":{"full_name":"other/repo"},"sender":{"login":"pedroduarte"}}`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "ignores author outside allowlist",
			method:     http.MethodPost,
			event:      "issues",
			body:       `{"action":"opened","issue":{"number":15,"html_url":"https://github.com/pedro/exact-repo/issues/15","title":"Bug","state":"open","user":{"login":"stranger"},"labels":[{"name":"heal-agent"}]},"repository":{"full_name":"pedro/exact-repo"},"sender":{"login":"stranger"}}`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "enqueues valid opened issue with 202 Accepted",
			method:     http.MethodPost,
			event:      "issues",
			body:       validIssueOpened,
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "returns 200 OK on duplicate delivery while job is queued",
			method:     http.MethodPost,
			event:      "issues",
			body:       validIssueOpened,
			wantStatus: http.StatusOK,
		},
		{
			name:       "enqueues valid labeled issue on wildcard org repo with 202 Accepted",
			method:     http.MethodPost,
			event:      "issues",
			body:       `{"action":"labeled","label":{"name":"heal-agent"},"issue":{"number":21,"html_url":"https://github.com/myorg/api/issues/21","title":"Update dependency","body":"<!-- heal-agent-meta: {\"revision\":\"ffffffffffffffffffffffffffffffffffffffff\"} -->","state":"open","user":{"login":"someone"},"labels":[{"name":"heal-agent"}]},"repository":{"full_name":"myorg/api"},"sender":{"login":"pedroduarte"}}`,
			wantStatus: http.StatusAccepted,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sig := tc.signature
			if sig == "" && tc.wantStatus != http.StatusUnauthorized && tc.method == http.MethodPost {
				sig = signPayload(secret, []byte(tc.body))
			}
			req := httptest.NewRequest(tc.method, "/webhooks/github", bytes.NewBufferString(tc.body))
			req.Header.Set("X-GitHub-Event", tc.event)
			if sig != "" {
				req.Header.Set("X-Hub-Signature-256", sig)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d (%s), want %d", rec.Code, rec.Body.String(), tc.wantStatus)
			}
		})
	}

	job1, err := store.NextJob(ctx, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if job1.Repo != "pedro/exact-repo" || job1.IssueNumber != 10 || job1.Revision != "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678" {
		t.Fatalf("first queued job = %+v", job1)
	}
}
