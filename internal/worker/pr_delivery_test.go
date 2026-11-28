package worker_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heal-agent/internal/domain"
	"heal-agent/internal/storage"
	"heal-agent/internal/worker"
)

func TestWorkerCIPRDelivery(t *testing.T) {
	t.Parallel()
	const feature = "feature/fix"
	const defaultBranch = "trunk"
	const repo = "owner/service"
	revision := strings.Repeat("a", 40)
	otherRevision := strings.Repeat("b", 40)
	draftURL := "https://github.com/owner/service/pull/99"
	for _, tc := range []struct {
		name, delivery, head, sourceRepo, branchSHA, existingPR string
		closed, protected, wantCommit, wantDraft                bool
		wantPR                                                  string
	}{
		{name: "same repository feature", head: feature, wantCommit: true},
		{name: "default branch", head: defaultBranch, wantDraft: true, wantPR: draftURL},
		{name: "unprotected main outside default", head: "main", wantDraft: true, wantPR: draftURL},
		{name: "unprotected master outside default", head: "master", wantDraft: true, wantPR: draftURL},
		{name: "unprotected develop outside default", head: "develop", wantDraft: true, wantPR: draftURL},
		{name: "other protected branch", head: "release/v1", protected: true, wantDraft: true, wantPR: draftURL},
		{name: "explicit draft mode", delivery: "draft_pr", head: feature, wantDraft: true, wantPR: draftURL},
		{name: "fork", head: feature, sourceRepo: "other/service"},
		{name: "closed PR", head: feature, closed: true},
		{name: "branch advanced", head: feature, branchSHA: otherRevision},
		{name: "existing draft", head: defaultBranch, existingPR: draftURL, wantPR: draftURL},
		{name: "repair branch", head: domain.RepairBranchPrefix + "issue-42"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "worker.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := store.Close(); err != nil {
					t.Error(err)
				}
			})
			job := domain.IssueJob{Kind: domain.JobKindCIPR, Repo: repo, IssueNumber: 42, HeadBranch: tc.head, Revision: revision}
			now := time.Date(2026, 11, 21, 14, 0, 0, 0, time.UTC)
			if _, err := store.EnqueueJob(ctx, job, now); err != nil {
				t.Fatal(err)
			}
			gh := &fakeGitHub{
				branch: defaultBranch, sha: revision, branchSHA: revision,
				protected: tc.protected, existingPR: tc.existingPR, draftedPRURL: draftURL,
				prSource: domain.PullRequestSource{Open: !tc.closed, Repo: repo, Branch: tc.head, SHA: revision},
			}
			if tc.sourceRepo != "" {
				gh.prSource.Repo = tc.sourceRepo
			}
			if tc.branchSHA != "" {
				gh.branchSHA = tc.branchSHA
			}
			agent := fakeAgent{result: domain.RepairResult{
				Status: domain.RepairValidated, Explanation: "Fixed the CI failure.", Validation: "Tests passed.",
				Changes: []domain.RepairChange{{Path: "test.go", Mode: "100644", Content: "package test"}},
			}}
			notifier := &fakeNotifier{}
			w, err := worker.NewWorker(store, gh, agent, notifier, tc.delivery)
			if err != nil {
				t.Fatal(err)
			}
			if err := w.Process(ctx, now); err != nil {
				t.Fatal(err)
			}
			var wantCommit, wantDraftBase string
			if tc.wantCommit {
				wantCommit = tc.head
			}
			if tc.wantDraft {
				wantDraftBase = tc.head
			}
			if gh.committedBranch != wantCommit || gh.draftBase != wantDraftBase {
				t.Fatalf("commit branch = %q, draft base = %q; want %q, %q", gh.committedBranch, gh.draftBase, wantCommit, wantDraftBase)
			}
			if len(notifier.jobs) != 1 || notifier.jobs[0].Outcome.PRURL != tc.wantPR {
				t.Fatalf("notifications = %+v; want repair PR %q", notifier.jobs, tc.wantPR)
			}
		})
	}
}
