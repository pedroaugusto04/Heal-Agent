package worker

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"time"

	"heal-agent/internal/domain"
	"heal-agent/internal/github"
)

type Store interface {
	NextJob(ctx context.Context, now time.Time) (domain.IssueJob, error)
	ReserveJob(ctx context.Context, id int64, now time.Time) (bool, error)
	RecordOutcome(ctx context.Context, id int64, outcome domain.RepairOutcome, now time.Time) error
	RetryComment(ctx context.Context, id int64, at time.Time) error
	RecordCommentDone(ctx context.Context, id int64) error
	RetryNotification(ctx context.Context, id int64, at time.Time) error
	FinishJob(ctx context.Context, id int64, now time.Time) error
}

type GitHub interface {
	GetDefaultBranch(ctx context.Context, repo string) (string, string, error)
	FindPullRequest(ctx context.Context, repo, branch string) (string, error)
	CloneArchive(ctx context.Context, repo, commit string) ([]byte, error)
	DraftRepair(ctx context.Context, job domain.IssueJob, baseBranch, baseSHA string, result domain.RepairResult) (string, error)
	PostComment(ctx context.Context, repo string, issueNumber int, body string) error
	CloseIssue(ctx context.Context, repo string, issueNumber int) error
}

type Worker struct {
	store    Store
	gh       GitHub
	agent    domain.RepositoryAgent
	notifier domain.Notifier
}

func NewWorker(store Store, gh GitHub, agent domain.RepositoryAgent, notifier domain.Notifier) (*Worker, error) {
	if store == nil || gh == nil || agent == nil || notifier == nil {
		return nil, errors.New("worker requires store, github client, repository agent, and notifier")
	}
	return &Worker{
		store:    store,
		gh:       gh,
		agent:    agent,
		notifier: notifier,
	}, nil
}

func (w *Worker) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if err := w.Process(ctx, time.Now().UTC()); err != nil && ctx.Err() == nil {
			slog.Warn("Repair worker tick failed", "error", err)
		}
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (w *Worker) Process(ctx context.Context, now time.Time) error {
	job, err := w.store.NextJob(ctx, now)
	if err != nil || job.ID == 0 {
		return err
	}
	if job.Outcome.Summary != "" {
		return w.reportOutcome(ctx, job, now)
	}
	if job.Started {
		return w.recoverJob(ctx, job, now)
	}
	if now.Sub(job.CreatedAt) >= 24*time.Hour {
		return w.finish(ctx, job, now, domain.RepairOutcome{
			Summary: "The automatic repair request expired after 24 hours in the queue.",
		})
	}
	reserved, err := w.store.ReserveJob(ctx, job.ID, now)
	if err != nil || !reserved {
		return err
	}
	attemptCtx, cancel := context.WithTimeout(ctx, domain.RepairTimeout)
	defer cancel()
	outcome, err := w.propose(attemptCtx, job)
	if err != nil {
		slog.Warn("Repository repair incomplete", "job_id", job.ID, "repo", job.Repo, "issue", job.IssueNumber, "error", err)
		outcome = domain.RepairOutcome{
			Summary: "Automatic repair failed before publishing a draft pull request. Review the heal-agent logs and the issue.",
		}
		if errors.Is(attemptCtx.Err(), context.DeadlineExceeded) {
			outcome.Summary = "Automatic repair reached its 10-minute timeout. Review the issue manually."
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return w.finish(ctx, job, now, outcome)
}

func (w *Worker) propose(ctx context.Context, job domain.IssueJob) (domain.RepairOutcome, error) {
	existingPR, err := w.gh.FindPullRequest(ctx, job.Repo, github.RepairBranchName(job.IssueNumber))
	if err != nil {
		return domain.RepairOutcome{}, err
	}
	if existingPR != "" {
		return domain.RepairOutcome{
			Summary: "Draft PR already exists for this issue.",
			PRURL:   existingPR,
		}, nil
	}
	branch, baseSHA, err := w.gh.GetDefaultBranch(ctx, job.Repo)
	if err != nil {
		return domain.RepairOutcome{}, err
	}
	input, err := w.buildRepairInput(ctx, job, baseSHA)
	if err != nil {
		return domain.RepairOutcome{}, err
	}
	result, err := w.agent.Repair(ctx, input)
	if err != nil {
		return domain.RepairOutcome{}, err
	}
	if len(result.Changes) == 0 {
		return domain.RepairOutcome{
			Summary:    "No draft PR was opened. " + result.Explanation,
			CloseIssue: true,
		}, nil
	}
	currentBranch, currentSHA, err := w.gh.GetDefaultBranch(ctx, job.Repo)
	if err != nil {
		return domain.RepairOutcome{}, err
	}
	if branch != currentBranch || baseSHA != currentSHA {
		return domain.RepairOutcome{
			Summary: "No draft PR was opened because the default branch changed during validation.",
		}, nil
	}
	prURL, err := w.gh.DraftRepair(ctx, job, branch, baseSHA, result)
	if err != nil {
		return domain.RepairOutcome{}, err
	}
	summary := "Draft PR opened for CI and review. " + result.Explanation
	if result.Impact != "" {
		summary += "\n\nExpected impact: " + result.Impact
	}
	return domain.RepairOutcome{
		Summary: summary,
		PRURL:   prURL,
	}, nil
}

func (w *Worker) buildRepairInput(ctx context.Context, job domain.IssueJob, baseSHA string) (domain.RepairInput, error) {
	input := domain.RepairInput{
		Repo:        job.Repo,
		IssueNumber: job.IssueNumber,
		Title:       job.Title,
		Body:        job.Body,
		Revision:    baseSHA,
	}
	if job.Revision != "" {
		input.Revision = job.Revision
	}
	archive, err := w.gh.CloneArchive(ctx, job.Repo, input.Revision)
	if err != nil {
		return input, err
	}
	input.Archive = archive
	if !strings.EqualFold(input.Revision, baseSHA) {
		input.BaseArchive, err = w.gh.CloneArchive(ctx, job.Repo, baseSHA)
		if err != nil {
			return input, err
		}
	}
	return input, nil
}

func (w *Worker) recoverJob(ctx context.Context, job domain.IssueJob, now time.Time) error {
	prURL, err := w.gh.FindPullRequest(ctx, job.Repo, github.RepairBranchName(job.IssueNumber))
	if err != nil {
		slog.Warn("Could not check interrupted repair PR", "job_id", job.ID, "error", err)
	}
	if prURL != "" {
		return w.finish(ctx, job, now, domain.RepairOutcome{
			Summary: "Draft PR opened for CI and review.",
			PRURL:   prURL,
		})
	}
	return w.finish(ctx, job, now, domain.RepairOutcome{
		Summary: "Automatic repair ended before its result was recorded. Review the issue and any existing repair branch manually.",
	})
}

func (w *Worker) finish(ctx context.Context, job domain.IssueJob, now time.Time, outcome domain.RepairOutcome) error {
	if err := w.store.RecordOutcome(ctx, job.ID, outcome, now); err != nil {
		return err
	}
	job.Outcome = outcome
	return w.reportOutcome(ctx, job, now)
}

func (w *Worker) reportOutcome(ctx context.Context, job domain.IssueJob, now time.Time) error {
	if job.CommentDone {
		return w.notifyOutcome(ctx, job, now)
	}
	body := fmt.Sprintf("### heal-agent outcome\n\n<pre>%s</pre>", html.EscapeString(job.Outcome.Summary))
	if job.Outcome.PRURL != "" {
		body += "\n\nDraft PR: " + job.Outcome.PRURL
	}
	err := w.gh.PostComment(ctx, job.Repo, job.IssueNumber, body)
	if err != nil && job.CommentAttempts < 4 {
		delay := time.Minute * (1 << job.CommentAttempts)
		return errors.Join(err, w.store.RetryComment(ctx, job.ID, now.Add(delay)))
	}
	if err == nil && job.Outcome.CloseIssue && job.Outcome.PRURL == "" {
		if closeErr := w.gh.CloseIssue(ctx, job.Repo, job.IssueNumber); closeErr != nil {
			slog.Warn("Could not close issue after no-change diagnosis", "repo", job.Repo, "issue", job.IssueNumber, "error", closeErr)
		}
	}
	if storeErr := w.store.RecordCommentDone(ctx, job.ID); storeErr != nil {
		return errors.Join(err, storeErr)
	}
	return errors.Join(err, w.notifyOutcome(ctx, job, now))
}

func (w *Worker) notifyOutcome(ctx context.Context, job domain.IssueJob, now time.Time) error {
	err := w.notifier.Notify(ctx, job)
	if err == nil || job.NotifyAttempts >= 4 {
		return errors.Join(err, w.store.FinishJob(ctx, job.ID, now))
	}
	delay := time.Minute * (1 << job.NotifyAttempts)
	return errors.Join(err, w.store.RetryNotification(ctx, job.ID, now.Add(delay)))
}
