package github_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"heal-agent/internal/domain"
	"heal-agent/internal/github"
)

func TestDraftRepairAndGitHubClientLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var createdBranchRef string
	var createdPRBody string
	var createdCommitMessage string
	var createdPRDraft bool
	var postedComment string

	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/owner/app", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"default_branch": "main"})
	})
	mux.HandleFunc("GET /repos/owner/app/git/ref/heads/main", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": map[string]any{"sha": "1111111111111111111111111111111111111111"},
		})
	})
	mux.HandleFunc("GET /repos/owner/app/git/commits/1111111111111111111111111111111111111111", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tree": map[string]any{"sha": "2222222222222222222222222222222222222222"},
		})
	})
	mux.HandleFunc("POST /repos/owner/app/git/trees", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": "3333333333333333333333333333333333333333"})
	})
	mux.HandleFunc("POST /repos/owner/app/git/commits", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Message string `json:"message"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		createdCommitMessage = body.Message
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": "4444444444444444444444444444444444444444"})
	})
	mux.HandleFunc("POST /repos/owner/app/git/refs", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		createdBranchRef = body.Ref
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"ref": body.Ref})
	})
	mux.HandleFunc("POST /repos/owner/app/pulls", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Title string `json:"title"`
			Head  string `json:"head"`
			Base  string `json:"base"`
			Body  string `json:"body"`
			Draft bool   `json:"draft"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		createdPRBody = body.Body
		createdPRDraft = body.Draft
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"html_url": "https://github.com/owner/app/pull/99"})
	})
	mux.HandleFunc("POST /repos/owner/app/issues/7/comments", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Body string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		postedComment = body.Body
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 1})
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client, err := github.NewClient("test-token", srv.URL, srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	branch, sha, err := client.GetDefaultBranch(ctx, "owner/app")
	if err != nil || branch != "main" || sha != "1111111111111111111111111111111111111111" {
		t.Fatalf("GetDefaultBranch() = %q, %q, %v", branch, sha, err)
	}

	job := domain.IssueJob{
		Repo:        "owner/app",
		IssueNumber: 7,
		Title:       "Nil pointer dereference in handler",
	}
	res := domain.RepairResult{
		Explanation: "Guard against nil request context",
		Impact:      "Prevents crash on empty request",
		Validation:  "go test ./...",
		Changes: []domain.RepairChange{
			{Path: "internal/handler.go", Mode: "100644", Content: "package internal\n"},
		},
	}

	prURL, err := client.DraftRepair(ctx, job, branch, sha, res)
	if err != nil {
		t.Fatalf("DraftRepair() error = %v", err)
	}
	if !strings.Contains(createdCommitMessage, domain.RepairCommitMarker) {
		t.Fatalf("draft commit is missing the repair marker: %q", createdCommitMessage)
	}
	if prURL != "https://github.com/owner/app/pull/99" {
		t.Fatalf("prURL = %q", prURL)
	}
	if createdBranchRef != "refs/heads/heal-agent/issue-7" {
		t.Fatalf("createdBranchRef = %q, want refs/heads/heal-agent/issue-7", createdBranchRef)
	}
	if !createdPRDraft || !strings.Contains(createdPRBody, "Fixes #7") {
		t.Fatalf("PR draft=%v, body=%q", createdPRDraft, createdPRBody)
	}

	if err := client.PostComment(ctx, "owner/app", 7, "Opened Draft PR: "+prURL); err != nil {
		t.Fatal(err)
	}
	if postedComment != "Opened Draft PR: https://github.com/owner/app/pull/99" {
		t.Fatalf("postedComment = %q", postedComment)
	}
}

func TestFindPullRequestIgnoresClosedPullRequests(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/owner/app/pulls" || r.URL.Query().Get("state") != "open" {
			t.Errorf("request = %s, want open pull requests", r.URL.String())
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(server.Close)
	client, err := github.NewClient("test-token", server.URL, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	url, err := client.FindPullRequest(t.Context(), "owner/app", "heal-agent/issue-2")
	if err != nil || url != "" {
		t.Fatalf("FindPullRequest() = %q, %v, want no open pull request", url, err)
	}
}

func TestCommitToBranchAndCloseIssue(t *testing.T) {
	t.Parallel()
	var updatedRefPath string
	var forceUpdate bool
	var closedState string

	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/owner/app/git/commits/1111111111111111111111111111111111111111", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tree": map[string]any{"sha": "2222222222222222222222222222222222222222"}})
	})
	mux.HandleFunc("POST /repos/owner/app/git/trees", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": "3333333333333333333333333333333333333333"})
	})
	mux.HandleFunc("POST /repos/owner/app/git/commits", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": "4444444444444444444444444444444444444444"})
	})
	mux.HandleFunc("PATCH /repos/owner/app/git/refs/heads/feat/fix-ci", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			SHA   string `json:"sha"`
			Force bool   `json:"force"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		updatedRefPath = r.URL.Path
		forceUpdate = body.Force
		_ = json.NewEncoder(w).Encode(map[string]any{"object": map[string]any{"sha": body.SHA}})
	})
	mux.HandleFunc("PATCH /repos/owner/app/issues/9", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			State string `json:"state"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		closedState = body.State
		_ = json.NewEncoder(w).Encode(map[string]any{"state": body.State})
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client, err := github.NewClient("test-token", srv.URL, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	sha, err := client.CommitToBranch(t.Context(), "owner/app", "feat/fix-ci", "1111111111111111111111111111111111111111", "fix(ci): repair test", []domain.RepairChange{
		{Path: "main_test.go", Mode: "100644", Content: "package main\n"},
	})
	if err != nil {
		t.Fatalf("CommitToBranch() error = %v", err)
	}
	if sha != "4444444444444444444444444444444444444444" || updatedRefPath == "" || forceUpdate {
		t.Fatalf("sha=%q, ref=%q, force=%v", sha, updatedRefPath, forceUpdate)
	}
	if err := client.CloseIssue(t.Context(), "owner/app", 9); err != nil {
		t.Fatalf("CloseIssue() error = %v", err)
	}
	if closedState != "closed" {
		t.Fatalf("closedState = %q, want closed", closedState)
	}
}
