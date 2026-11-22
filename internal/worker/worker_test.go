package worker_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heal-agent/internal/domain"
	"heal-agent/internal/storage"
	"heal-agent/internal/worker"
)

type fakeGitHub struct {
	branch       string
	sha          string
	existingPR   string
	draftedPRURL string
	comments     []string
	closedIssues []int
}

func (f *fakeGitHub) GetDefaultBranch(context.Context, string) (string, string, error) {
	return f.branch, f.sha, nil
}

func (f *fakeGitHub) FindPullRequest(context.Context, string, string) (string, error) {
	return f.existingPR, nil
}

func (f *fakeGitHub) CloneArchive(context.Context, string, string) ([]byte, error) {
	return []byte("fake-archive"), nil
}

func (f *fakeGitHub) DraftRepair(context.Context, domain.IssueJob, string, string, domain.RepairResult) (string, error) {
	return f.draftedPRURL, nil
}

func (f *fakeGitHub) PostComment(_ context.Context, _ string, _ int, body string) error {
	f.comments = append(f.comments, body)
	return nil
}

func (f *fakeGitHub) CloseIssue(_ context.Context, _ string, issueNumber int) error {
	f.closedIssues = append(f.closedIssues, issueNumber)
	return nil
}

type fakeAgent struct {
	result domain.RepairResult
	err    error
}

func (f fakeAgent) Repair(context.Context, domain.RepairInput) (domain.RepairResult, error) {
	return f.result, f.err
}

type fakeNotifier struct {
	jobs []domain.IssueJob
}

func (f *fakeNotifier) Notify(_ context.Context, job domain.IssueJob) error {
	f.jobs = append(f.jobs, job)
	return nil
}

func TestWorkerLifecycleDraftPRNoChangeCloseAndFailureKeepOpen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 11, 21, 14, 0, 0, 0, time.UTC)

	tests := []struct {
		name           string
		agent          fakeAgent
		wantPR         bool
		wantIssueClose bool
		wantSummarySub string
	}{
		{
			name: "opens draft PR, comments link, notifies, and keeps issue open for PR merge",
			agent: fakeAgent{
				result: domain.RepairResult{
					Explanation: "Fixed off-by-one slice bound.",
					Impact:      "Prevents panic on empty input.",
					Validation:  "go test ./...",
					Changes:     []domain.RepairChange{{Path: "main.go", Mode: "100644", Content: "package main"}},
				},
			},
			wantPR:         true,
			wantIssueClose: false,
			wantSummarySub: "Draft PR opened for CI and review.",
		},
		{
			name: "closes issue when agent determines no code fix is needed",
			agent: fakeAgent{
				result: domain.RepairResult{
					Explanation: "Transient upstream DNS timeout; no repository bug.",
				},
			},
			wantPR:         false,
			wantIssueClose: true,
			wantSummarySub: "No draft PR was opened.",
		},
		{
			name: "keeps issue open when repair attempt fails with technical error",
			agent: fakeAgent{
				err: errors.New("bridge connection reset"),
			},
			wantPR:         false,
			wantIssueClose: false,
			wantSummarySub: "Automatic repair failed before publishing a draft pull request.",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "worker.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := store.Close(); err != nil {
					t.Error(err)
				}
			})

			_, err = store.EnqueueJob(ctx, domain.IssueJob{
				Repo:        "owner/service",
				IssueNumber: 15,
				IssueURL:    "https://github.com/owner/service/issues/15",
				Title:       "Investigate error",
				Body:        "Logs here",
			}, now)
			if err != nil {
				t.Fatal(err)
			}

			gh := &fakeGitHub{
				branch:       "main",
				sha:          "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				draftedPRURL: "https://github.com/owner/service/pull/16",
			}
			notif := &fakeNotifier{}
			w, err := worker.NewWorker(store, gh, tc.agent, notif)
			if err != nil {
				t.Fatal(err)
			}

			if err := w.Process(ctx, now); err != nil {
				t.Fatalf("Process() error = %v", err)
			}

			if len(gh.comments) != 1 || !strings.Contains(gh.comments[0], tc.wantSummarySub) {
				t.Fatalf("comments = %+v, wanted substring %q", gh.comments, tc.wantSummarySub)
			}
			if (len(gh.closedIssues) == 1) != tc.wantIssueClose {
				t.Fatalf("closedIssues = %v, wantIssueClose = %v", gh.closedIssues, tc.wantIssueClose)
			}
			if len(notif.jobs) != 1 {
				t.Fatalf("notifications sent = %d, want 1", len(notif.jobs))
			}
			if (notif.jobs[0].Outcome.PRURL != "") != tc.wantPR {
				t.Fatalf("notified PRURL = %q, wantPR = %v", notif.jobs[0].Outcome.PRURL, tc.wantPR)
			}

			next, err := store.NextJob(ctx, now.Add(time.Hour))
			if err != nil || next.ID != 0 {
				t.Fatalf("expected job to be finished, got NextJob = %+v, %v", next, err)
			}
		})
	}
}
