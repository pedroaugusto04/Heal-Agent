package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"heal-agent/internal/domain"
)

func (c *Client) GetPullRequestSource(ctx context.Context, repo string, number int) (domain.PullRequestSource, error) {
	if !ValidRepo(repo) || number <= 0 {
		return domain.PullRequestSource{}, errors.New("invalid pull request identity")
	}
	var pull struct {
		State string `json:"state"`
		Head  struct {
			Ref  string `json:"ref"`
			SHA  string `json:"sha"`
			Repo struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"head"`
	}
	endpoint := fmt.Sprintf("/repos/%s/pulls/%d", repo, number)
	if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, http.StatusOK, &pull); err != nil {
		return domain.PullRequestSource{}, err
	}
	return domain.PullRequestSource{
		Open: pull.State == "open", Repo: pull.Head.Repo.FullName,
		Branch: pull.Head.Ref, SHA: pull.Head.SHA,
	}, nil
}

func (c *Client) GetBranchStatus(ctx context.Context, repo, branch string) (string, bool, error) {
	if !ValidRepo(repo) || branch == "" {
		return "", false, errors.New("invalid branch identity")
	}
	var response struct {
		Name      string `json:"name"`
		Protected *bool  `json:"protected"`
		Commit    struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	endpoint := fmt.Sprintf("/repos/%s/branches/%s", repo, url.PathEscape(branch))
	if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, http.StatusOK, &response); err != nil {
		return "", false, err
	}
	if response.Name != branch || response.Commit.SHA == "" || response.Protected == nil {
		return "", false, errors.New("GitHub response does not confirm branch identity and protection")
	}
	return response.Commit.SHA, *response.Protected, nil
}
