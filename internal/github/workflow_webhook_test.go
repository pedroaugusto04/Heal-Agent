package github_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heal-agent/internal/domain"
	"heal-agent/internal/github"
	"heal-agent/internal/storage"
)

func TestWorkflowRunWebhook(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "workflow_wh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = store.Close()
	})

	const secret = "test-secret-123"
	fixedNow := time.Date(2026, 11, 21, 14, 0, 0, 0, time.UTC)

	handler, err := github.NewWebhookHandler(store, github.WebhookConfig{
		Secret:           secret,
		AllowedRepos:     []string{"myorg/*"},
		AllowedWorkflows: []string{"*"},
		IgnoredWorkflows: []string{"deploy*", "release*"},
		BotLogins:        []string{"heal-agent[bot]", "custom-bot"},
		Now:              func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatal(err)
	}

	prFailurePayload := `{
		"action": "completed",
		"workflow": {"name": "Test & Lint", "path": ".github/workflows/ci.yml"},
		"workflow_run": {
			"id": 9991,
			"name": "Test & Lint",
			"head_branch": "fix-auth",
			"head_sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			"event": "pull_request",
			"status": "completed",
			"conclusion": "failure",
			"html_url": "https://github.com/myorg/repo/actions/runs/9991",
			"pull_requests": [
				{
					"number": 55,
					"head": {"ref": "fix-auth", "sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
					"base": {"ref": "main"}
				}
			],
			"head_commit": {"message": "wip: add login test", "author": {"name": "dev", "email": "dev@example.com"}},
			"actor": {"login": "dev-user"},
			"triggering_actor": {"login": "dev-user"}
		},
		"repository": {"full_name": "myorg/repo", "default_branch": "main"},
		"sender": {"login": "dev-user"}
	}`

	mainFailurePayload := `{
		"action": "completed",
		"workflow": {"name": "CI", "path": ".github/workflows/ci.yml"},
		"workflow_run": {
			"id": 9992,
			"name": "CI",
			"head_branch": "main",
			"head_sha": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			"event": "push",
			"status": "completed",
			"conclusion": "failure",
			"html_url": "https://github.com/myorg/repo/actions/runs/9992",
			"pull_requests": [],
			"head_commit": {"message": "feat: merge broken feature", "author": {"name": "dev", "email": "dev@example.com"}},
			"actor": {"login": "dev-user"},
			"triggering_actor": {"login": "dev-user"}
		},
		"repository": {"full_name": "myorg/repo", "default_branch": "main"},
		"sender": {"login": "dev-user"}
	}`

	botCommitPayload := `{
		"action": "completed",
		"workflow": {"name": "CI", "path": ".github/workflows/ci.yml"},
		"workflow_run": {
			"id": 9993,
			"name": "CI",
			"head_branch": "fix-auth",
			"head_sha": "cccccccccccccccccccccccccccccccccccccccc",
			"event": "pull_request",
			"status": "completed",
			"conclusion": "failure",
			"html_url": "https://github.com/myorg/repo/actions/runs/9993",
			"pull_requests": [
				{"number": 55, "head": {"ref": "fix-auth", "sha": "cccccccccccccccccccccccccccccccccccccccc"}}
			],
			"head_commit": {
				"message": "fix(ci): repair test failure in PR #55\n\n[heal-agent] Automatic fix\n\nHeal-Agent: auto-repair",
				"author": {"name": "heal-agent", "email": "heal-agent@users.noreply.github.com"}
			},
			"actor": {"login": "dev-user"},
			"triggering_actor": {"login": "dev-user"}
		},
		"repository": {"full_name": "myorg/repo", "default_branch": "main"},
		"sender": {"login": "dev-user"}
	}`

	deployWorkflowPayload := `{
		"action": "completed",
		"workflow": {"name": "Deploy Staging", "path": ".github/workflows/deploy.yml"},
		"workflow_run": {
			"id": 9994,
			"name": "Deploy Staging",
			"head_branch": "main",
			"head_sha": "dddddddddddddddddddddddddddddddddddddddd",
			"event": "push",
			"status": "completed",
			"conclusion": "failure",
			"html_url": "https://github.com/myorg/repo/actions/runs/9994",
			"pull_requests": [],
			"head_commit": {"message": "release: v1.0.0", "author": {"name": "dev", "email": "dev@example.com"}},
			"actor": {"login": "dev-user"}
		},
		"repository": {"full_name": "myorg/repo", "default_branch": "main"},
		"sender": {"login": "dev-user"}
	}`

	developFailurePayload := `{
		"action": "completed",
		"workflow": {"name": "CI", "path": ".github/workflows/ci.yml"},
		"workflow_run": {
			"id": 9995,
			"name": "CI",
			"head_branch": "develop",
			"head_sha": "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
			"event": "push",
			"status": "completed",
			"conclusion": "failure",
			"html_url": "https://github.com/myorg/repo/actions/runs/9995",
			"pull_requests": [],
			"head_commit": {"message": "feat: develop push", "author": {"name": "dev", "email": "dev@example.com"}},
			"actor": {"login": "dev-user"},
			"triggering_actor": {"login": "dev-user"}
		},
		"repository": {"full_name": "myorg/repo", "default_branch": "main"},
		"sender": {"login": "dev-user"}
	}`

	repairBranchPayload := strings.ReplaceAll(prFailurePayload, "fix-auth", domain.RepairBranchPrefix+"issue-42")
	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{
			name:       "enqueues PR CI failure",
			body:       prFailurePayload,
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "enqueues main branch CI failure",
			body:       mainFailurePayload,
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "enqueues any non-PR branch CI failure (develop)",
			body:       developFailurePayload,
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "drops a repair branch without a bot marker",
			body:       repairBranchPayload,
			wantStatus: http.StatusOK,
		},
		{
			name:       "drops bot commit to prevent infinite loop",
			body:       botCommitPayload,
			wantStatus: http.StatusOK,
		},
		{
			name:       "drops ignored deploy workflow failure",
			body:       deployWorkflowPayload,
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewBufferString(tc.body))
			req.Header.Set("X-GitHub-Event", "workflow_run")
			req.Header.Set("X-Hub-Signature-256", signPayload(secret, []byte(tc.body)))
			w := httptest.NewRecorder()

			handler.ServeHTTP(w, req)
			if w.Code != tc.wantStatus {
				t.Fatalf("ServeHTTP() = %d, want %d", w.Code, tc.wantStatus)
			}
		})
	}

	// Verify enqueued jobs
	first, err := store.NextJob(ctx, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if first.Kind != domain.JobKindCIPR || first.IssueNumber != 55 || first.HeadBranch != "fix-auth" {
		t.Fatalf("first job = %+v, want PR #55 job", first)
	}

	t.Run("drops workflow run from unauthorized author", func(t *testing.T) {
		restrictedHandler, err := github.NewWebhookHandler(store, github.WebhookConfig{
			Secret:           secret,
			AllowedRepos:     []string{"myorg/*"},
			AllowedAuthors:   []string{"authorized-author"},
			AllowedWorkflows: []string{"*"},
			Now:              func() time.Time { return fixedNow },
		})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewBufferString(prFailurePayload))
		req.Header.Set("X-GitHub-Event", "workflow_run")
		req.Header.Set("X-Hub-Signature-256", signPayload(secret, []byte(prFailurePayload)))
		w := httptest.NewRecorder()

		restrictedHandler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("ServeHTTP() = %d, want %d", w.Code, http.StatusOK)
		}
	})
}
