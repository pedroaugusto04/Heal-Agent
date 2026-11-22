package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"heal-agent/internal/domain"
)

// EnqueueJob inserts a new repair job or re-enqueues an already finished job
// if the issue was reopened or re-labeled. In-flight or queued jobs are not duplicated.
func (s *SQLite) EnqueueJob(ctx context.Context, job domain.IssueJob, now time.Time) (bool, error) {
	ts := now.UnixMilli()
	if job.Kind == "" {
		job.Kind = domain.JobKindIssue
	}
	if job.DedupKey == "" {
		switch job.Kind {
		case domain.JobKindCIBranch:
			job.DedupKey = fmt.Sprintf("branch:%s#%s@%s", job.Repo, job.HeadBranch, job.Revision)
		case domain.JobKindCIPR:
			job.DedupKey = fmt.Sprintf("pr:%s#%d@%s", job.Repo, job.IssueNumber, job.Revision)
		default:
			job.DedupKey = fmt.Sprintf("issue:%s#%d", job.Repo, job.IssueNumber)
		}
	}
	res, err := s.db.ExecContext(ctx, enqueueJobSQL,
		job.Repo, job.IssueNumber, job.IssueURL, job.Title, job.Body, job.Revision,
		job.HeadBranch, string(job.Kind), job.WorkflowRunID, job.DedupKey, ts, ts)
	if err != nil {
		return false, err
	}
	rows, err := res.RowsAffected()
	return rows == 1, err
}

func (s *SQLite) NextJob(ctx context.Context, now time.Time) (domain.IssueJob, error) {
	var job domain.IssueJob
	var created int64
	var kind string
	err := s.db.QueryRowContext(ctx, selectNextJobSQL, now.UnixMilli()).
		Scan(
			&job.ID, &job.Repo, &job.IssueNumber, &job.IssueURL, &job.Title, &job.Body,
			&job.Revision, &job.HeadBranch, &kind, &job.WorkflowRunID, &job.DedupKey, &created,
			&job.Started, &job.Outcome.Summary, &job.Outcome.PRURL,
			&job.Outcome.CloseIssue, &job.CommentAttempts, &job.CommentDone, &job.NotifyAttempts,
		)
	if errors.Is(err, sql.ErrNoRows) {
		return job, nil
	}
	if err != nil {
		return job, err
	}
	job.Kind = domain.JobKind(kind)
	job.CreatedAt = time.UnixMilli(created)
	return job, nil
}

func (s *SQLite) ReserveJob(ctx context.Context, id int64, now time.Time) (bool, error) {
	const globalHourlyLimit = 4
	const repoHourlyLimit = 1
	var reserved bool
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		window := now.Add(-time.Hour).UnixMilli()
		result, err := tx.ExecContext(ctx, reserveJobSQL,
			now.UnixMilli(), now.Add(domain.RepairTimeout+time.Minute).UnixMilli(),
			id, window, globalHourlyLimit, window, repoHourlyLimit)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		reserved = n == 1
		if reserved {
			return nil
		}
		_, err = tx.ExecContext(ctx, deferJobSQL, now.Add(time.Minute).UnixMilli(), id)
		return err
	})
	return reserved, err
}

func (s *SQLite) RecordOutcome(ctx context.Context, id int64, outcome domain.RepairOutcome, now time.Time) error {
	_, err := s.db.ExecContext(ctx, recordOutcomeSQL,
		outcome.Summary, outcome.PRURL, outcome.CloseIssue, now.UnixMilli(), id)
	return err
}

func (s *SQLite) RetryComment(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, retryCommentSQL, at.UnixMilli(), id)
	return err
}

func (s *SQLite) RecordCommentDone(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, recordCommentDoneSQL, id)
	return err
}

func (s *SQLite) RetryNotification(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, retryNotificationSQL, at.UnixMilli(), id)
	return err
}

func (s *SQLite) FinishJob(ctx context.Context, id int64, now time.Time) error {
	_, err := s.db.ExecContext(ctx, finishJobSQL, now.UnixMilli(), id)
	return err
}
