package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"heal-agent/internal/domain"
)

type pullRequestPayload struct {
	Draft bool   `json:"draft,omitempty"`
	Title string `json:"title"`
	Head  string `json:"head"`
	Base  string `json:"base"`
	Body  string `json:"body"`
}

type repairTreeEntry struct {
	Path    string          `json:"path"`
	Mode    string          `json:"mode"`
	Type    string          `json:"type"`
	Content *string         `json:"content,omitempty"`
	SHA     json.RawMessage `json:"sha,omitempty"`
}

func RepairBranchName(issueNumber int) string {
	return fmt.Sprintf("heal-agent/issue-%d", issueNumber)
}

func JobRepairBranch(job domain.IssueJob) string {
	if job.Kind == domain.JobKindCIBranch || job.IssueNumber == 0 {
		sha := job.Revision
		if len(sha) > 7 {
			sha = sha[:7]
		}
		if sha == "" {
			sha = "fix"
		}
		branch := strings.ReplaceAll(job.HeadBranch, "/", "-")
		if branch == "" {
			branch = "branch"
		}
		return fmt.Sprintf("heal-agent/%s-%s", branch, sha)
	}
	return RepairBranchName(job.IssueNumber)
}

func (c *Client) DraftRepair(ctx context.Context, job domain.IssueJob, baseBranch, baseSHA string, result domain.RepairResult) (string, error) {
	if !ValidRepo(job.Repo) {
		return "", errors.New("GitHub repository must be in owner/name format")
	}
	base := "/repos/" + job.Repo + "/git"
	var parent struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if err := c.doJSON(ctx, http.MethodGet, base+"/commits/"+url.PathEscape(baseSHA), nil, http.StatusOK, &parent); err != nil {
		return "", err
	}
	if parent.Tree.SHA == "" {
		return "", errors.New("GitHub commit is missing the base tree")
	}
	tree := make([]repairTreeEntry, 0, len(result.Changes))
	for _, change := range result.Changes {
		content := change.Content
		entry := repairTreeEntry{
			Path:    change.Path,
			Mode:    change.Mode,
			Type:    "blob",
			Content: &content,
		}
		if change.Delete {
			entry.Content = nil
			entry.SHA = json.RawMessage("null")
		}
		tree = append(tree, entry)
	}
	title := fmt.Sprintf("fix: %s (#%d)", shortText(job.Title, 72), job.IssueNumber)
	if job.IssueNumber == 0 {
		title = fmt.Sprintf("fix: %s", shortText(job.Title, 72))
	}
	commitSHA, err := c.writeRepairCommit(ctx, base, parent.Tree.SHA, baseSHA, title, tree)
	if err != nil {
		return "", err
	}
	head := JobRepairBranch(job)
	if err := c.CreateBranch(ctx, job.Repo, head, commitSHA); err != nil {
		return "", err
	}
	var prRes struct {
		HTMLURL string `json:"html_url"`
	}
	payload := pullRequestPayload{
		Title: title,
		Head:  head,
		Base:  baseBranch,
		Draft: true,
		Body:  formatPullRequestBody(job, baseSHA, result),
	}
	if err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/pulls", job.Repo), payload, http.StatusCreated, &prRes); err != nil {
		return "", err
	}
	if prRes.HTMLURL == "" {
		return "", errors.New("GitHub PR response is missing html_url")
	}
	return prRes.HTMLURL, nil
}

func (c *Client) CommitToBranch(ctx context.Context, repo, branch, parentSHA, message string, changes []domain.RepairChange) (string, error) {
	if !ValidRepo(repo) {
		return "", errors.New("GitHub repository must be in owner/name format")
	}
	base := "/repos/" + repo + "/git"
	var parent struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if err := c.doJSON(ctx, http.MethodGet, base+"/commits/"+url.PathEscape(parentSHA), nil, http.StatusOK, &parent); err != nil {
		return "", err
	}
	if parent.Tree.SHA == "" {
		return "", errors.New("GitHub commit is missing the base tree")
	}
	tree := make([]repairTreeEntry, 0, len(changes))
	for _, change := range changes {
		content := change.Content
		entry := repairTreeEntry{
			Path:    change.Path,
			Mode:    change.Mode,
			Type:    "blob",
			Content: &content,
		}
		if change.Delete {
			entry.Content = nil
			entry.SHA = json.RawMessage("null")
		}
		tree = append(tree, entry)
	}
	commitSHA, err := c.writeRepairCommit(ctx, base, parent.Tree.SHA, parentSHA, message, tree)
	if err != nil {
		return "", err
	}
	if err := c.UpdateBranchRef(ctx, repo, branch, commitSHA, false); err != nil {
		return "", err
	}
	return commitSHA, nil
}

func (c *Client) writeRepairCommit(ctx context.Context, base, baseTree, parentSHA, title string, tree []repairTreeEntry) (string, error) {
	var res struct {
		SHA string `json:"sha"`
	}
	treePayload := map[string]any{
		"base_tree": baseTree,
		"tree":      tree,
	}
	if err := c.doJSON(ctx, http.MethodPost, base+"/trees", treePayload, http.StatusCreated, &res); err != nil {
		return "", err
	}
	if res.SHA == "" {
		return "", errors.New("GitHub tree response is missing its SHA")
	}
	commitPayload := map[string]any{
		"tree":    res.SHA,
		"parents": []string{parentSHA},
		"message": title,
	}
	res.SHA = ""
	if err := c.doJSON(ctx, http.MethodPost, base+"/commits", commitPayload, http.StatusCreated, &res); err != nil {
		return "", err
	}
	if res.SHA == "" {
		return "", errors.New("GitHub commit response is missing its SHA")
	}
	return res.SHA, nil
}

func formatPullRequestBody(job domain.IssueJob, baseSHA string, result domain.RepairResult) string {
	var body strings.Builder
	if job.Kind == domain.JobKindCIMain || job.IssueNumber == 0 {
		fmt.Fprintf(&body, "### CI failure summary\n\n%s\n", safePreBlock(job.Title))
	} else {
		fmt.Fprintf(&body, "Fixes #%d\n\n### Issue summary\n\n%s\n", job.IssueNumber, safePreBlock(job.Title))
	}
	body.WriteString("\n### Proposed correction\n\n" + safePreBlock(result.Explanation) + "\n")
	impact := result.Impact
	if impact == "" {
		impact = "Expected impact was not assessed by the agent."
	}
	body.WriteString("\n### Expected impact and risks\n\n" + safePreBlock(impact) + "\n")
	validation := result.Validation
	if validation == "" {
		validation = "No local checks were reported."
	}
	body.WriteString("\n### Validation\n\n" + safePreBlock(validation) + "\n\n")
	body.WriteString("heal-agent verified the proposed diff against security path rules. Review the CI checks before marking ready for review.\n")
	fmt.Fprintf(&body, "\nBase commit: `%s`.\n", baseSHA)
	return body.String()
}

func safePreBlock(text string) string {
	return "<pre>" + html.EscapeString(text) + "</pre>"
}

func shortText(s string, limit int) string {
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	limit -= 3
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit] + "..."
}
