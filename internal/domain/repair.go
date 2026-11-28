package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	RepairTimeout      = 10 * time.Minute
	RepairArchiveLimit = 512 << 20
)

var (
	reMetaComment      = regexp.MustCompile(`<!--\s*heal-agent-meta:\s*(\{[^\n]*?\})\s*-->`)
	reDeployedRevision = regexp.MustCompile("(?i)Deployed revision:\\s*`?([0-9a-f]{40})`?")
	reFullCommitSHA    = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

type JobKind string

const (
	JobKindIssue    JobKind = "issue"
	JobKindCIBranch JobKind = "ci_branch"
	JobKindCIMain   JobKind = JobKindCIBranch
	JobKindCIPR     JobKind = "ci_pr"
)

type IssueJob struct {
	ID              int64
	Kind            JobKind
	Repo            string
	IssueNumber     int
	IssueURL        string
	Title           string
	Body            string
	Revision        string
	HeadBranch      string
	WorkflowRunID   int64
	DedupKey        string
	CreatedAt       time.Time
	Started         bool
	Outcome         RepairOutcome
	CommentDone     bool
	CommentAttempts int
	NotifyAttempts  int
}

type RepairOutcome struct {
	Summary    string
	PRURL      string
	CloseIssue bool
}

type RepairInput struct {
	Repo        string `json:"repo"`
	IssueNumber int    `json:"issue_number"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Revision    string `json:"revision,omitempty"`
	Archive     []byte `json:"archive,omitempty"`
	BaseArchive []byte `json:"base_archive,omitempty"`
}

type RepairChange struct {
	Delete  bool   `json:"delete,omitempty"`
	Mode    string `json:"mode,omitempty"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

type RepairStatus string

const (
	RepairValidated RepairStatus = "validated"
	RepairNoChange  RepairStatus = "no_change"
	RepairBlocked   RepairStatus = "blocked"
)

type RepairResult struct {
	Status      RepairStatus   `json:"status"`
	Impact      string         `json:"impact,omitempty"`
	Validation  string         `json:"validation,omitempty"`
	Explanation string         `json:"explanation"`
	Changes     []RepairChange `json:"changes"`
}

type RepositoryAgent interface {
	Repair(ctx context.Context, input RepairInput) (RepairResult, error)
}

type Notifier interface {
	Notify(ctx context.Context, job IssueJob) error
}

// ExtractDeployedRevision extracts an optional 40-char hexadecimal commit SHA
// from either a structured HTML comment (<!-- heal-agent-meta: {"revision":"..."} -->)
// or a "Deployed revision: `<sha>`" line in the issue body.
func ExtractDeployedRevision(body string) string {
	if match := reMetaComment.FindStringSubmatch(body); len(match) == 2 {
		var meta struct {
			Revision string `json:"revision"`
		}
		if err := json.Unmarshal([]byte(match[1]), &meta); err == nil {
			rev := strings.ToLower(strings.TrimSpace(meta.Revision))
			if reFullCommitSHA.MatchString(rev) {
				return rev
			}
		}
	}
	if match := reDeployedRevision.FindStringSubmatch(body); len(match) == 2 {
		return strings.ToLower(match[1])
	}
	return ""
}

// ComputeDedupKey returns the deterministic deduplication key for a repair job.
func (j IssueJob) ComputeDedupKey() string {
	switch j.Kind {
	case JobKindCIBranch:
		return fmt.Sprintf("branch:%s#%s@%s", j.Repo, j.HeadBranch, j.Revision)
	case JobKindCIPR:
		return fmt.Sprintf("pr:%s#%d@%s", j.Repo, j.IssueNumber, j.Revision)
	default:
		return fmt.Sprintf("issue:%s#%d", j.Repo, j.IssueNumber)
	}
}

const (
	RepairBranchPrefix = "heal-agent/"
	RepairCommitMarker = "[heal-agent]"
)

func IsRepairBranch(branch string) bool {
	return strings.HasPrefix(strings.TrimPrefix(strings.TrimSpace(branch), "refs/heads/"), RepairBranchPrefix)
}

type PullRequestSource struct {
	Open   bool
	Repo   string
	Branch string
	SHA    string
}

// RepairBranchName returns the deterministic branch name for an issue repair PR.
func RepairBranchName(issueNumber int) string {
	return fmt.Sprintf("%sissue-%d", RepairBranchPrefix, issueNumber)
}

// RepairBranch returns the deterministic branch name for a repair job's draft PR.
func (j IssueJob) RepairBranch() string {
	if j.Kind == JobKindCIBranch || j.IssueNumber == 0 {
		sha := j.Revision
		if len(sha) > 7 {
			sha = sha[:7]
		}
		if sha == "" {
			sha = "fix"
		}
		branch := strings.ReplaceAll(j.HeadBranch, "/", "-")
		if branch == "" {
			branch = "branch"
		}
		return fmt.Sprintf("%s%s-%s", RepairBranchPrefix, branch, sha)
	}
	return RepairBranchName(j.IssueNumber)
}
