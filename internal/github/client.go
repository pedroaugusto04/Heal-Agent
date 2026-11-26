package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var githubRepoPattern = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9_.-]+$`)

func ValidRepo(repo string) bool {
	_, name, ok := strings.Cut(repo, "/")
	if !ok || !githubRepoPattern.MatchString(repo) || name == "." || name == ".." {
		return false
	}
	return true
}

type Client struct {
	token      string
	apiBaseURL string
	gitBaseURL string
	httpClient *http.Client
}

func NewClient(token, apiBaseURL, gitBaseURL string) (*Client, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("GitHub token is required")
	}
	if strings.TrimSpace(apiBaseURL) == "" {
		apiBaseURL = "https://api.github.com"
	}
	if strings.TrimSpace(gitBaseURL) == "" {
		gitBaseURL = "https://github.com"
	}
	return &Client{
		token:      token,
		apiBaseURL: strings.TrimRight(strings.TrimSpace(apiBaseURL), "/"),
		gitBaseURL: strings.TrimRight(strings.TrimSpace(gitBaseURL), "/"),
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}, nil
}

func (c *Client) request(ctx context.Context, method, endpoint string, body any) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.apiBaseURL+endpoint, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.httpClient.Do(req)
}

func (c *Client) doJSON(ctx context.Context, method, endpoint string, data any, wantStatus int, out any) error {
	resp, err := c.request(ctx, method, endpoint, data)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		return fmt.Errorf("GitHub %s %s: HTTP %d", method, endpoint, resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

func (c *Client) GetDefaultBranch(ctx context.Context, repo string) (string, string, error) {
	if !ValidRepo(repo) {
		return "", "", errors.New("GitHub repository must be in owner/name format")
	}
	var repoInfo struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/repos/"+repo, nil, http.StatusOK, &repoInfo); err != nil {
		return "", "", err
	}
	branch := strings.TrimSpace(repoInfo.DefaultBranch)
	if branch == "" {
		return "", "", errors.New("GitHub response is missing the default branch")
	}
	var refInfo struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	refEndpoint := fmt.Sprintf("/repos/%s/git/ref/heads/%s", repo, url.PathEscape(branch))
	if err := c.doJSON(ctx, http.MethodGet, refEndpoint, nil, http.StatusOK, &refInfo); err != nil {
		return "", "", err
	}
	sha := strings.TrimSpace(refInfo.Object.SHA)
	if sha == "" {
		return "", "", errors.New("GitHub response is missing the commit SHA")
	}
	return branch, sha, nil
}

func (c *Client) CreateBranch(ctx context.Context, repo, branch, commitSHA string) error {
	payload := map[string]string{
		"ref": "refs/heads/" + branch,
		"sha": commitSHA,
	}
	return c.doJSON(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/git/refs", repo), payload, http.StatusCreated, nil)
}

func (c *Client) UpdateBranchRef(ctx context.Context, repo, branch, commitSHA string, force bool) error {
	if !ValidRepo(repo) {
		return errors.New("GitHub repository must be in owner/name format")
	}
	cleanBranch := strings.TrimPrefix(branch, "refs/heads/")
	parts := strings.Split(cleanBranch, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	payload := map[string]any{
		"sha":   commitSHA,
		"force": force,
	}
	endpoint := fmt.Sprintf("/repos/%s/git/refs/heads/%s", repo, strings.Join(parts, "/"))
	return c.doJSON(ctx, http.MethodPatch, endpoint, payload, http.StatusOK, nil)
}

func (c *Client) FindPullRequest(ctx context.Context, repo, branch string) (string, error) {
	if !ValidRepo(repo) {
		return "", errors.New("GitHub repository must be in owner/name format")
	}
	owner, _, _ := strings.Cut(repo, "/")
	query := url.Values{"state": {"open"}, "head": {owner + ":" + branch}, "per_page": {"1"}}
	var pulls []struct {
		HTMLURL string `json:"html_url"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/repos/"+repo+"/pulls?"+query.Encode(), nil, http.StatusOK, &pulls); err != nil {
		return "", err
	}
	if len(pulls) == 0 {
		return "", nil
	}
	if pulls[0].HTMLURL == "" {
		return "", errors.New("GitHub response is missing the PR URL")
	}
	return pulls[0].HTMLURL, nil
}

func (c *Client) PostComment(ctx context.Context, repo string, issueNumber int, body string) error {
	endpoint := fmt.Sprintf("/repos/%s/issues/%d/comments", repo, issueNumber)
	return c.doJSON(ctx, http.MethodPost, endpoint, map[string]string{"body": body}, http.StatusCreated, nil)
}

func (c *Client) CloseIssue(ctx context.Context, repo string, issueNumber int) error {
	endpoint := fmt.Sprintf("/repos/%s/issues/%d", repo, issueNumber)
	payload := map[string]string{"state": "closed", "state_reason": "not_planned"}
	return c.doJSON(ctx, http.MethodPatch, endpoint, payload, http.StatusOK, nil)
}
