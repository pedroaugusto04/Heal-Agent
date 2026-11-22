CREATE TABLE repair_jobs_v2 (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repo TEXT NOT NULL,
    issue_number INTEGER NOT NULL DEFAULT 0,
    issue_url TEXT NOT NULL,
    title TEXT NOT NULL,
    body TEXT NOT NULL,
    revision TEXT NOT NULL DEFAULT '',
    head_branch TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL DEFAULT 'issue',
    workflow_run_id INTEGER NOT NULL DEFAULT 0,
    dedup_key TEXT NOT NULL UNIQUE,
    created_at INTEGER NOT NULL,
    next_at INTEGER NOT NULL,
    started_at INTEGER,
    outcome TEXT NOT NULL DEFAULT '',
    pr_url TEXT NOT NULL DEFAULT '',
    close_issue INTEGER NOT NULL DEFAULT 0,
    comment_attempts INTEGER NOT NULL DEFAULT 0,
    comment_done INTEGER NOT NULL DEFAULT 0,
    notify_attempts INTEGER NOT NULL DEFAULT 0,
    finished_at INTEGER
);

INSERT INTO repair_jobs_v2 (
    id, repo, issue_number, issue_url, title, body, revision,
    head_branch, kind, workflow_run_id, dedup_key, created_at, next_at,
    started_at, outcome, pr_url, close_issue, comment_attempts, comment_done,
    notify_attempts, finished_at
)
SELECT
    id, repo, issue_number, issue_url, title, body, revision,
    '', 'issue', 0, 'issue:' || repo || '#' || issue_number, created_at, next_at,
    started_at, outcome, pr_url, close_issue, comment_attempts, comment_done,
    notify_attempts, finished_at
FROM repair_jobs;

DROP TABLE repair_jobs;
ALTER TABLE repair_jobs_v2 RENAME TO repair_jobs;

CREATE INDEX repair_jobs_ready ON repair_jobs(next_at, id) WHERE finished_at IS NULL;
CREATE INDEX repair_jobs_budget ON repair_jobs(started_at) WHERE started_at IS NOT NULL;
