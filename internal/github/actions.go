package github

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

var reANSI = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

type workflowRunJobsResponse struct {
	Jobs []struct {
		ID         int64  `json:"id"`
		Name       string `json:"name"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		Steps      []struct {
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			Number     int    `json:"number"`
		} `json:"steps"`
	} `json:"jobs"`
}

func (c *Client) FetchFailedJobLog(ctx context.Context, repo string, runID int64) (string, error) {
	if !ValidRepo(repo) {
		return "", errors.New("GitHub repository must be in owner/name format")
	}
	if runID <= 0 {
		return "", errors.New("invalid workflow run ID")
	}
	endpoint := fmt.Sprintf("/repos/%s/actions/runs/%d/jobs", repo, runID)
	var resp workflowRunJobsResponse
	if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, http.StatusOK, &resp); err != nil {
		return "", fmt.Errorf("list workflow run jobs: %w", err)
	}

	var failedJobID int64
	var failedJobName, failedStepName string
	for _, j := range resp.Jobs {
		if strings.EqualFold(j.Conclusion, "failure") || strings.EqualFold(j.Conclusion, "timed_out") {
			failedJobID = j.ID
			failedJobName = j.Name
			for _, s := range j.Steps {
				if strings.EqualFold(s.Conclusion, "failure") || strings.EqualFold(s.Conclusion, "timed_out") {
					failedStepName = s.Name
					break
				}
			}
			break
		}
	}
	if failedJobID == 0 {
		return "No failed job found in workflow run.", nil
	}

	logEndpoint := fmt.Sprintf("/repos/%s/actions/jobs/%d/logs", repo, failedJobID)
	logResp, err := c.request(ctx, http.MethodGet, logEndpoint, nil)
	if err != nil {
		return "", fmt.Errorf("request job logs: %w", err)
	}
	defer logResp.Body.Close()
	if logResp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub job logs HTTP %d", logResp.StatusCode)
	}

	rawLogs, err := io.ReadAll(io.LimitReader(logResp.Body, 8<<20))
	if err != nil {
		return "", fmt.Errorf("read job logs: %w", err)
	}

	sanitized := sanitizeCILog(rawLogs, 250)
	var sb strings.Builder
	fmt.Fprintf(&sb, "### CI Failure Log\n**Job:** %s\n", failedJobName)
	if failedStepName != "" {
		fmt.Fprintf(&sb, "**Step:** %s\n", failedStepName)
	}
	sb.WriteString("\n```text\n")
	sb.WriteString(sanitized)
	sb.WriteString("\n```\n")
	return sb.String(), nil
}

func sanitizeCILog(raw []byte, maxLines int) string {
	clean := reANSI.ReplaceAll(raw, nil)
	clean = bytes.TrimRight(clean, "\r\n")
	if len(clean) == 0 {
		return ""
	}
	lines := bytes.Split(clean, []byte("\n"))
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	result := string(bytes.Join(lines, []byte("\n")))
	const maxBytes = 64 << 10
	if len(result) > maxBytes {
		result = result[len(result)-maxBytes:]
	}
	return result
}
