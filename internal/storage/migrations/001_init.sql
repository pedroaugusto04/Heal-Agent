PRAGMA auto_vacuum = INCREMENTAL;

CREATE TABLE repair_jobs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repo TEXT NOT NULL,
    issue_number INTEGER NOT NULL,
    issue_url TEXT NOT NULL,
    title TEXT NOT NULL,
    body TEXT NOT NULL,
    revision TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    next_at INTEGER NOT NULL,
    started_at INTEGER,
    outcome TEXT NOT NULL DEFAULT '',
    pr_url TEXT NOT NULL DEFAULT '',
    close_issue INTEGER NOT NULL DEFAULT 0,
    comment_attempts INTEGER NOT NULL DEFAULT 0,
    comment_done INTEGER NOT NULL DEFAULT 0,
    notify_attempts INTEGER NOT NULL DEFAULT 0,
    finished_at INTEGER,
    UNIQUE(repo, issue_number)
);

CREATE INDEX repair_jobs_ready ON repair_jobs(next_at, id) WHERE finished_at IS NULL;
CREATE INDEX repair_jobs_budget ON repair_jobs(started_at) WHERE started_at IS NOT NULL;
