package storage_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"heal-agent/internal/domain"
	"heal-agent/internal/storage"
)

func TestEnqueueDeduplicationAndReopenAfterFinish(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})

	now := time.Date(2026, 11, 21, 13, 0, 0, 0, time.UTC)
	initial := domain.IssueJob{
		Repo:        "owner/service",
		IssueNumber: 42,
		IssueURL:    "https://github.com/owner/service/issues/42",
		Title:       "Initial title",
		Body:        "Initial body",
		Revision:    "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678",
	}

	enqueued, err := store.EnqueueJob(ctx, initial, now)
	if err != nil || !enqueued {
		t.Fatalf("first EnqueueJob() = %v, %v, want true, nil", enqueued, err)
	}

	duplicate := initial
	duplicate.Title = "Updated while in queue"
	enqueued, err = store.EnqueueJob(ctx, duplicate, now.Add(time.Second))
	if err != nil || enqueued {
		t.Fatalf("duplicate EnqueueJob() while unfinished = %v, %v, want false, nil", enqueued, err)
	}

	job, err := store.NextJob(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if job.ID == 0 || job.Title != "Initial title" {
		t.Fatalf("NextJob() = %+v, want Initial title", job)
	}

	if err := store.RecordOutcome(ctx, job.ID, domain.RepairOutcome{Summary: "Failed due to transient error."}, now); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordCommentDone(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishJob(ctx, job.ID, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	reopened := initial
	reopened.Title = "Retried after issue relabeled"
	reopened.Body = "Added more context"
	retryTime := now.Add(2 * time.Minute)
	enqueued, err = store.EnqueueJob(ctx, reopened, retryTime)
	if err != nil || !enqueued {
		t.Fatalf("EnqueueJob() after FinishJob = %v, %v, want true, nil", enqueued, err)
	}

	requeued, err := store.NextJob(ctx, retryTime)
	if err != nil {
		t.Fatal(err)
	}
	if requeued.ID != job.ID || requeued.Title != reopened.Title || requeued.Started || requeued.CommentDone || requeued.Outcome.Summary != "" {
		t.Fatalf("NextJob() after re-enqueue = %+v, want reset state with updated title", requeued)
	}
}

func TestReserveJobHourlyBudgetsAndPersistence(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "quota.db")
	store, err := storage.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 11, 21, 13, 0, 0, 0, time.UTC)
	repos := []string{"owner/a", "owner/a", "owner/b", "owner/c", "owner/d", "owner/e"}
	for i, repo := range repos {
		enqueued, err := store.EnqueueJob(ctx, domain.IssueJob{
			Repo:        repo,
			IssueNumber: i + 1,
			IssueURL:    "https://github.com/" + repo + "/issues/1",
			Title:       "Fix bug",
			Body:        "Details",
		}, now)
		if err != nil || !enqueued {
			t.Fatalf("EnqueueJob(%d) = %v, %v", i+1, enqueued, err)
		}
	}

	// Job 1 (owner/a): allowed (global 1/4, owner/a 1/1)
	// Job 2 (owner/a): blocked by per-repo limit (owner/a 1/1)
	// Job 3 (owner/b): allowed (global 2/4, owner/b 1/1)
	// Job 4 (owner/c): allowed (global 3/4, owner/c 1/1)
	// Job 5 (owner/d): allowed (global 4/4, owner/d 1/1)
	// Job 6 (owner/e): blocked by global limit (global 4/4)
	for i, want := range []bool{true, false, true, true, true, false} {
		id := int64(i + 1)
		got, err := store.ReserveJob(ctx, id, now)
		if err != nil || got != want {
			t.Fatalf("ReserveJob(%d) = %v, %v, want %v", id, got, err, want)
		}
	}

	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = storage.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})

	afterHour := now.Add(time.Hour)
	for _, tc := range []struct {
		id   int64
		want bool
	}{
		{id: 1, want: false}, // already started
		{id: 2, want: true},  // owner/a window expired
		{id: 6, want: true},  // global window expired
	} {
		got, err := store.ReserveJob(ctx, tc.id, afterHour)
		if err != nil || got != tc.want {
			t.Fatalf("ReserveJob(%d) after 1h = %v, %v, want %v", tc.id, got, err, tc.want)
		}
	}
}

func TestDeliveryStateSurvivesReopen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "delivery.db")
	store, err := storage.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 11, 21, 13, 0, 0, 0, time.UTC)
	_, err = store.EnqueueJob(ctx, domain.IssueJob{
		Repo:        "owner/app",
		IssueNumber: 9,
		IssueURL:    "https://github.com/owner/app/issues/9",
		Title:       "Crash on nil pointer",
		Body:        "Stack trace",
	}, now)
	if err != nil {
		t.Fatal(err)
	}

	outcome := domain.RepairOutcome{
		Summary: "Draft PR opened.",
		PRURL:   "https://github.com/owner/app/pull/10",
	}
	if err := store.RecordOutcome(ctx, 1, outcome, now); err != nil {
		t.Fatal(err)
	}
	if err := store.RetryComment(ctx, 1, now.Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordCommentDone(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if err := store.RetryNotification(ctx, 1, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = storage.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})

	job, err := store.NextJob(ctx, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if job.Outcome != outcome || !job.CommentDone || job.CommentAttempts != 1 || job.NotifyAttempts != 1 {
		t.Fatalf("delivery state after reopen = %+v", job)
	}
}

func TestEnqueueCIWorkflowJobs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "ci_jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})

	now := time.Date(2026, 11, 21, 14, 0, 0, 0, time.UTC)
	mainJob := domain.IssueJob{
		Kind:          domain.JobKindCIMain,
		Repo:          "owner/service",
		IssueNumber:   0,
		IssueURL:      "https://github.com/owner/service/actions/runs/100",
		Title:         "CI failure on main: Tests",
		Revision:      "1111111111111111111111111111111111111111",
		HeadBranch:    "main",
		WorkflowRunID: 100,
	}

	enqueued, err := store.EnqueueJob(ctx, mainJob, now)
	if err != nil || !enqueued {
		t.Fatalf("EnqueueJob(mainJob) = %v, %v, want true, nil", enqueued, err)
	}

	prJob := domain.IssueJob{
		Kind:          domain.JobKindCIPR,
		Repo:          "owner/service",
		IssueNumber:   42,
		IssueURL:      "https://github.com/owner/service/actions/runs/101",
		Title:         "CI failure in PR #42: Tests",
		Revision:      "2222222222222222222222222222222222222222",
		HeadBranch:    "feature-x",
		WorkflowRunID: 101,
	}

	enqueued, err = store.EnqueueJob(ctx, prJob, now.Add(time.Second))
	if err != nil || !enqueued {
		t.Fatalf("EnqueueJob(prJob) = %v, %v, want true, nil", enqueued, err)
	}

	// Duplicate PR job with same commit should be ignored.
	enqueued, err = store.EnqueueJob(ctx, prJob, now.Add(2*time.Second))
	if err != nil || enqueued {
		t.Fatalf("EnqueueJob(prJob duplicate) = %v, %v, want false, nil", enqueued, err)
	}

	first, err := store.NextJob(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if first.Kind != domain.JobKindCIMain || first.HeadBranch != "main" || first.WorkflowRunID != 100 {
		t.Fatalf("NextJob() = %+v, want mainJob", first)
	}
}
