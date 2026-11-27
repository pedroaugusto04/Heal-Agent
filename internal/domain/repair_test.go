package domain_test

import (
	"testing"

	"heal-agent/internal/domain"
)

func TestExtractDeployedRevision(t *testing.T) {
	t.Parallel()

	const validSHA = "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678"
	const secondSHA = "ffffffffffffffffffffffffffffffffffffffff"

	tests := []struct {
		name string
		body string
		want string
	}{
		{
			name: "extracts from structured heal-agent-meta html comment",
			body: "## Incident Report\nSome details\n<!-- heal-agent-meta: {\"revision\":\"" + validSHA + "\"} -->\n",
			want: validSHA,
		},
		{
			name: "normalizes uppercase SHA in heal-agent-meta comment",
			body: "<!-- heal-agent-meta: {\"revision\":\"A1B2C3D4E5F60718293A4B5C6D7E8F9012345678\"} -->",
			want: validSHA,
		},
		{
			name: "extracts from backticked Deployed revision line",
			body: "### Context\nDeployed revision: `" + validSHA + "`\nObserved error in worker",
			want: validSHA,
		},
		{
			name: "extracts from unquoted Deployed revision line case-insensitively",
			body: "deployed revision: A1B2C3D4E5F60718293A4B5C6D7E8F9012345678",
			want: validSHA,
		},
		{
			name: "prefers structured meta comment over Deployed revision text",
			body: "<!-- heal-agent-meta: {\"revision\":\"" + validSHA + "\"} -->\nDeployed revision: `" + secondSHA + "`",
			want: validSHA,
		},
		{
			name: "falls back to Deployed revision when meta comment has invalid SHA",
			body: "<!-- heal-agent-meta: {\"revision\":\"not-a-sha\"} -->\nDeployed revision: `" + validSHA + "`",
			want: validSHA,
		},
		{
			name: "rejects short or non-hex revision strings",
			body: "<!-- heal-agent-meta: {\"revision\":\"a1b2c3d\"} -->\nDeployed revision: `xyz123`",
			want: "",
		},
		{
			name: "returns empty string when no revision metadata is present",
			body: "Plain GitHub issue describing a bug or dependency update without a revision.",
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := domain.ExtractDeployedRevision(tc.body)
			if got != tc.want {
				t.Fatalf("ExtractDeployedRevision() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestIssueJobDedupKeyAndRepairBranch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		job        domain.IssueJob
		wantDedup  string
		wantBranch string
	}{
		{
			name: "issue job uses repo and issue number",
			job: domain.IssueJob{
				Kind:        domain.JobKindIssue,
				Repo:        "owner/app",
				IssueNumber: 12,
			},
			wantDedup:  "issue:owner/app#12",
			wantBranch: "heal-agent/issue-12",
		},
		{
			name: "ci pr job keys on PR number and revision",
			job: domain.IssueJob{
				Kind:        domain.JobKindCIPR,
				Repo:        "owner/app",
				IssueNumber: 55,
				HeadBranch:  "fix/auth",
				Revision:    "abcdef1234567890abcdef1234567890abcdef12",
			},
			wantDedup:  "pr:owner/app#55@abcdef1234567890abcdef1234567890abcdef12",
			wantBranch: "heal-agent/issue-55",
		},
		{
			name: "ci branch job keys on branch and revision and sanitizes slashes",
			job: domain.IssueJob{
				Kind:       domain.JobKindCIBranch,
				Repo:       "owner/app",
				HeadBranch: "release/v1",
				Revision:   "1234567890abcdef1234567890abcdef12345678",
			},
			wantDedup:  "branch:owner/app#release/v1@1234567890abcdef1234567890abcdef12345678",
			wantBranch: "heal-agent/release-v1-1234567",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.job.ComputeDedupKey(); got != tc.wantDedup {
				t.Fatalf("ComputeDedupKey() = %q, want %q", got, tc.wantDedup)
			}
			if got := tc.job.RepairBranch(); got != tc.wantBranch {
				t.Fatalf("RepairBranch() = %q, want %q", got, tc.wantBranch)
			}
		})
	}
}
