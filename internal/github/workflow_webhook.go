package github

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"heal-agent/internal/domain"
)

type workflowRunPayload struct {
	Action   string `json:"action"`
	Workflow struct {
		Name string `json:"name"`
		Path string `json:"path"`
	} `json:"workflow"`
	WorkflowRun struct {
		ID           int64  `json:"id"`
		Name         string `json:"name"`
		HeadBranch   string `json:"head_branch"`
		HeadSHA      string `json:"head_sha"`
		Event        string `json:"event"`
		Status       string `json:"status"`
		Conclusion   string `json:"conclusion"`
		HTMLURL      string `json:"html_url"`
		PullRequests []struct {
			Number int `json:"number"`
			Head   struct {
				Ref string `json:"ref"`
				SHA string `json:"sha"`
			} `json:"head"`
			Base struct {
				Ref string `json:"ref"`
			} `json:"base"`
		} `json:"pull_requests"`
		HeadCommit struct {
			Message string `json:"message"`
			Author  struct {
				Name  string `json:"name"`
				Email string `json:"email"`
			} `json:"author"`
		} `json:"head_commit"`
		Actor struct {
			Login string `json:"login"`
		} `json:"actor"`
		TriggeringActor struct {
			Login string `json:"login"`
		} `json:"triggering_actor"`
	} `json:"workflow_run"`
	Repository struct {
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
	} `json:"repository"`
	Sender struct {
		Login string `json:"login"`
	} `json:"sender"`
}

func (h *WebhookHandler) parseWorkflowRunEvent(body []byte) (domain.IssueJob, bool, error) {
	var payload workflowRunPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return domain.IssueJob{}, false, fmt.Errorf("decode workflow_run payload: %w", err)
	}
	if payload.Action != "completed" {
		return domain.IssueJob{}, false, nil
	}
	conc := strings.ToLower(strings.TrimSpace(payload.WorkflowRun.Conclusion))
	if conc != "failure" && conc != "timed_out" {
		return domain.IssueJob{}, false, nil
	}
	repo := strings.TrimSpace(payload.Repository.FullName)
	if !ValidRepo(repo) || !h.repoAllowed(repo) {
		return domain.IssueJob{}, false, nil
	}
	if !h.workflowAllowed(payload.Workflow.Name, payload.Workflow.Path) {
		return domain.IssueJob{}, false, nil
	}
	if h.isBotCommit(payload) || domain.IsRepairBranch(payload.WorkflowRun.HeadBranch) {
		return domain.IssueJob{}, false, nil
	}
	actor := payload.WorkflowRun.Actor.Login
	if actor == "" {
		actor = payload.WorkflowRun.TriggeringActor.Login
	}
	if !h.authorAllowed(actor, payload.Sender.Login) {
		return domain.IssueJob{}, false, nil
	}

	headSHA := strings.ToLower(strings.TrimSpace(payload.WorkflowRun.HeadSHA))
	if len(headSHA) != 40 {
		return domain.IssueJob{}, false, nil
	}

	if len(payload.WorkflowRun.PullRequests) > 0 || payload.WorkflowRun.Event == "pull_request" {
		prNumber := 0
		headBranch := strings.TrimSpace(payload.WorkflowRun.HeadBranch)
		if len(payload.WorkflowRun.PullRequests) > 0 {
			prNumber = payload.WorkflowRun.PullRequests[0].Number
			if headBranch == "" {
				headBranch = strings.TrimSpace(payload.WorkflowRun.PullRequests[0].Head.Ref)
			}
		}
		if prNumber <= 0 || headBranch == "" || domain.IsRepairBranch(headBranch) ||
			domain.IsRepairBranch(payload.WorkflowRun.PullRequests[0].Head.Ref) {
			return domain.IssueJob{}, false, nil
		}
		job := domain.IssueJob{
			Kind:          domain.JobKindCIPR,
			Repo:          repo,
			IssueNumber:   prNumber,
			IssueURL:      payload.WorkflowRun.HTMLURL,
			Title:         fmt.Sprintf("CI failure in PR #%d (%s)", prNumber, workflowDisplayName(payload)),
			Revision:      headSHA,
			HeadBranch:    headBranch,
			WorkflowRunID: payload.WorkflowRun.ID,
		}
		job.DedupKey = job.ComputeDedupKey()
		return job, true, nil
	}

	headBranch := strings.TrimSpace(payload.WorkflowRun.HeadBranch)
	if headBranch == "" {
		headBranch = strings.TrimSpace(payload.Repository.DefaultBranch)
	}
	if headBranch == "" {
		headBranch = "main"
	}
	job := domain.IssueJob{
		Kind:          domain.JobKindCIBranch,
		Repo:          repo,
		IssueNumber:   0,
		IssueURL:      payload.WorkflowRun.HTMLURL,
		Title:         fmt.Sprintf("CI failure on %s (%s)", headBranch, workflowDisplayName(payload)),
		Revision:      headSHA,
		HeadBranch:    headBranch,
		WorkflowRunID: payload.WorkflowRun.ID,
	}
	job.DedupKey = job.ComputeDedupKey()
	return job, true, nil
}

func workflowDisplayName(p workflowRunPayload) string {
	name := strings.TrimSpace(p.Workflow.Name)
	if name == "" {
		name = strings.TrimSpace(p.WorkflowRun.Name)
	}
	if name == "" {
		name = filepath.Base(p.Workflow.Path)
	}
	if name == "" {
		name = "CI"
	}
	return name
}

func (h *WebhookHandler) workflowAllowed(name, path string) bool {
	lowerName := strings.ToLower(strings.TrimSpace(name))
	lowerPath := strings.ToLower(strings.TrimSpace(path))
	basePath := strings.ToLower(filepath.Base(lowerPath))

	for _, pattern := range h.ignoredWorkflows {
		if matchPattern(pattern, lowerName) || matchPattern(pattern, basePath) {
			return false
		}
	}
	if len(h.allowedWorkflows) == 0 {
		return true
	}
	for _, pattern := range h.allowedWorkflows {
		if pattern == "*" || matchPattern(pattern, lowerName) || matchPattern(pattern, basePath) {
			return true
		}
	}
	return false
}

func (h *WebhookHandler) isBotCommit(p workflowRunPayload) bool {
	msg := p.WorkflowRun.HeadCommit.Message
	if strings.Contains(msg, domain.RepairCommitMarker) || strings.Contains(msg, "Heal-Agent: auto-repair") {
		return true
	}
	actors := []string{
		p.WorkflowRun.Actor.Login,
		p.WorkflowRun.TriggeringActor.Login,
		p.Sender.Login,
		p.WorkflowRun.HeadCommit.Author.Name,
	}
	for _, actor := range actors {
		lower := strings.ToLower(strings.TrimSpace(actor))
		if lower == "" {
			continue
		}
		if _, ok := h.botLogins[lower]; ok {
			return true
		}
		if lower == "heal-agent" || lower == "heal-agent[bot]" {
			return true
		}
	}
	return false
}

func matchPattern(pattern, s string) bool {
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	s = strings.ToLower(strings.TrimSpace(s))
	if pattern == "*" || pattern == s {
		return true
	}
	if matched, err := filepath.Match(pattern, s); err == nil && matched {
		return true
	}
	trimmed := strings.Trim(pattern, "*")
	return trimmed != "" && strings.Contains(s, trimmed)
}
