package storage

const (
	enqueueJobSQL = `
INSERT INTO repair_jobs(
	repo, issue_number, issue_url, title, body, revision, head_branch, kind, workflow_run_id, dedup_key, created_at, next_at
) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(dedup_key) DO UPDATE SET
	issue_url = excluded.issue_url,
	title = excluded.title,
	body = excluded.body,
	revision = excluded.revision,
	head_branch = excluded.head_branch,
	kind = excluded.kind,
	workflow_run_id = excluded.workflow_run_id,
	created_at = excluded.created_at,
	next_at = excluded.next_at,
	started_at = NULL,
	outcome = '',
	pr_url = '',
	close_issue = 0,
	comment_attempts = 0,
	comment_done = 0,
	notify_attempts = 0,
	finished_at = NULL
WHERE repair_jobs.finished_at IS NOT NULL`

	selectNextJobSQL = `
SELECT
	id, repo, issue_number, issue_url, title, body, revision, head_branch, kind, workflow_run_id, dedup_key, created_at,
	started_at IS NOT NULL, outcome, pr_url, close_issue, comment_attempts, comment_done, notify_attempts
FROM repair_jobs
WHERE finished_at IS NULL AND next_at <= ?
ORDER BY next_at, id LIMIT 1`

	reserveJobSQL = `
UPDATE repair_jobs SET started_at=?, next_at=?
WHERE id=? AND started_at IS NULL AND finished_at IS NULL
AND (SELECT count(*) FROM repair_jobs WHERE started_at>?) < ?
AND (SELECT count(*) FROM repair_jobs AS j WHERE j.started_at>? AND j.repo=repair_jobs.repo) < ?`

	deferJobSQL = `UPDATE repair_jobs SET next_at=? WHERE id=? AND started_at IS NULL`

	recordOutcomeSQL = `UPDATE repair_jobs SET outcome=?, pr_url=?, close_issue=?, next_at=? WHERE id=?`

	retryCommentSQL = `UPDATE repair_jobs SET comment_attempts=comment_attempts+1, next_at=? WHERE id=?`

	recordCommentDoneSQL = `UPDATE repair_jobs SET comment_done=1 WHERE id=?`

	retryNotificationSQL = `UPDATE repair_jobs SET notify_attempts=notify_attempts+1, next_at=? WHERE id=?`

	finishJobSQL = `UPDATE repair_jobs SET finished_at=? WHERE id=?`
)
