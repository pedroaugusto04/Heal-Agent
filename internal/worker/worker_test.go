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
	branch          string
	sha             string
	existingPR      string
	draftedPRURL    string
	committedSHA    string
	failedLog       string
	comments        []string
	closedIssues    []int
	draftOpened     bool
	committedBranch string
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
	f.draftOpened = true
	return f.draftedPRURL, nil
}

func (f *fakeGitHub) CommitToBranch(_ context.Context, _ string, branch, _, _ string, _ []domain.RepairChange) (string, error) {
	f.committedBranch = branch
	if f.committedSHA != "" {
		return f.committedSHA, nil
	}
	return "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", nil
}

func (f *fakeGitHub) FetchFailedJobLog(context.Context, string, int64) (string, error) {
	return f.failedLog, nil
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
					Status:      domain.RepairValidated,
					Explanation: "Fixed off-by-one slice bound.",
					Impact:      "Prevents panic on empty input.",
					Validation:  "go test ./... passed",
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
					Status:      domain.RepairNoChange,
					Explanation: "Transient upstream DNS timeout; no repository bug.",
				},
			},
			wantPR:         false,
			wantIssueClose: true,
			wantSummarySub: "No repair was needed.",
		},
		{
			name: "keeps issue open and reports failing tests after a successful build",
			agent: fakeAgent{
				result: domain.RepairResult{
					Status:      domain.RepairBlocked,
					Explanation: "Jest could not load the upgraded dependency.",
					Validation:  "npm run build passed. npm test failed in 29 suites.",
				},
			},
			wantSummarySub: "npm test failed in 29 suites.",
		},
		{
			name: "rejects a patch from an older bridge without a status",
			agent: fakeAgent{
				result: domain.RepairResult{
					Explanation: "Updated the dependencies.",
					Validation:  "npm run build passed. npm test failed.",
					Changes:     []domain.RepairChange{{Path: "package.json", Mode: "100644", Content: "{}"}},
				},
			},
			wantSummarySub: "The agent did not provide a validated patch.",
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
			w, err := worker.NewWorker(store, gh, tc.agent, notif, "commit")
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
			if gh.draftOpened != tc.wantPR {
				t.Fatalf("draft opened = %v, want %v", gh.draftOpened, tc.wantPR)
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

func TestWorkerCIPRDirectCommit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 11, 21, 14, 0, 0, 0, time.UTC)
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "worker_pr.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = store.Close()
	})

	job := domain.IssueJob{
		Kind:          domain.JobKindCIPR,
		Repo:          "owner/service",
		IssueNumber:   42,
		IssueURL:      "https://github.com/owner/service/pull/42",
		Title:         "CI failure in PR #42",
		Revision:      "1111111111111111111111111111111111111111",
		HeadBranch:    "feature-fix",
		WorkflowRunID: 555,
	}
	if _, err := store.EnqueueJob(ctx, job, now); err != nil {
		t.Fatal(err)
	}

	gh := &fakeGitHub{
		branch:       "main",
		sha:          "0000000000000000000000000000000000000000",
		committedSHA: "cccccccccccccccccccccccccccccccccccccccc",
		failedLog:    "AssertionError: expected true got false",
	}
	agent := fakeAgent{
		result: domain.RepairResult{
			Status:      domain.RepairValidated,
			Explanation: "Fixed failing test assertion.",
			Validation:  "go test ./... passed",
			Changes:     []domain.RepairChange{{Path: "test.go", Mode: "100644", Content: "package test"}},
		},
	}
	notif := &fakeNotifier{}
	w, err := worker.NewWorker(store, gh, agent, notif, "commit")
	if err != nil {
		t.Fatal(err)
	}

	if err := w.Process(ctx, now); err != nil {
		t.Fatalf("Process() = %v", err)
	}

	if gh.committedBranch != "feature-fix" {
		t.Fatalf("committedBranch = %q, want feature-fix", gh.committedBranch)
	}
	if len(gh.comments) != 1 || !strings.Contains(gh.comments[0], "Pushed fix commit") {
		t.Fatalf("PR comments = %+v, want fix comment", gh.comments)
	}
	if len(notif.jobs) != 1 {
		t.Fatalf("notifications sent = %d, want 1", len(notif.jobs))
	}
}

func TestWorkerCIMainDraftPR(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 11, 21, 14, 0, 0, 0, time.UTC)
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "worker_main.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = store.Close()
	})

	job := domain.IssueJob{
		Kind:          domain.JobKindCIMain,
		Repo:          "owner/service",
		IssueNumber:   0,
		IssueURL:      "https://github.com/owner/service/actions/runs/666",
		Title:         "CI failure on main",
		Revision:      "3333333333333333333333333333333333333333",
		HeadBranch:    "main",
		WorkflowRunID: 666,
	}
	if _, err := store.EnqueueJob(ctx, job, now); err != nil {
		t.Fatal(err)
	}

	gh := &fakeGitHub{
		branch:       "main",
		sha:          "3333333333333333333333333333333333333333",
		draftedPRURL: "https://github.com/owner/service/pull/99",
	}
	agent := fakeAgent{
		result: domain.RepairResult{
			Status:      domain.RepairValidated,
			Explanation: "Fixed main branch broken build.",
			Validation:  "go test ./... passed",
			Changes:     []domain.RepairChange{{Path: "main.go", Mode: "100644", Content: "package main"}},
		},
	}
	notif := &fakeNotifier{}
	w, err := worker.NewWorker(store, gh, agent, notif, "commit")
	if err != nil {
		t.Fatal(err)
	}

	if err := w.Process(ctx, now); err != nil {
		t.Fatalf("Process() = %v", err)
	}

	if len(gh.comments) != 0 {
		t.Fatalf("comments = %+v, want 0 for main CI (issueNumber=0)", gh.comments)
	}
	if len(notif.jobs) != 1 || notif.jobs[0].Outcome.PRURL != "https://github.com/owner/service/pull/99" {
		t.Fatalf("notifications = %+v, want Draft PR URL", notif.jobs)
	}
}

func TestWorkerBlocksUnvalidatedCIRepairs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		kind     domain.JobKind
		delivery string
	}{
		{"branch draft", domain.JobKindCIBranch, "commit"},
		{"PR draft", domain.JobKindCIPR, "draft_pr"},
		{"PR commit", domain.JobKindCIPR, "commit"},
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
			job := domain.IssueJob{Kind: tc.kind, Repo: "owner/service", IssueNumber: 42, HeadBranch: "feature", Revision: strings.Repeat("a", 40)}
			now := time.Date(2026, 11, 21, 14, 0, 0, 0, time.UTC)
			if _, err := store.EnqueueJob(ctx, job, now); err != nil {
				t.Fatal(err)
			}
			gh := &fakeGitHub{draftedPRURL: "https://github.com/owner/service/pull/99"}
			notif := &fakeNotifier{}
			agent := fakeAgent{result: domain.RepairResult{
				Status:      domain.RepairBlocked,
				Explanation: "The CI failure still reproduces.",
				Validation:  "go test ./... failed",
				Changes:     []domain.RepairChange{{Path: "main.go", Mode: "100644", Content: "package main"}},
			}}
			w, err := worker.NewWorker(store, gh, agent, notif, tc.delivery)
			if err != nil {
				t.Fatal(err)
			}
			if err := w.Process(ctx, now); err != nil {
				t.Fatal(err)
			}
			if gh.draftOpened || gh.committedBranch != "" {
				t.Fatalf("unvalidated changes were published: draft opened = %v, commit branch = %q", gh.draftOpened, gh.committedBranch)
			}
			if len(notif.jobs) != 1 || !strings.Contains(notif.jobs[0].Outcome.Summary, agent.result.Validation) {
				t.Fatalf("missing validation failure in outcome: %+v", notif.jobs)
			}
		})
	}
}
