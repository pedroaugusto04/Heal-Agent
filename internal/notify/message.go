package notify

import (
	"fmt"
	"html"
	"strings"
	"unicode/utf8"

	"heal-agent/internal/domain"
)

func (w *Webhook) payload(job domain.IssueJob) any {
	switch w.format {
	case telegram:
		return map[string]any{
			"chat_id":    w.channel,
			"text":       telegramText(job),
			"parse_mode": "HTML",
		}
	case slack:
		text := plainText(job)
		color := "#ecb22e"
		if job.Outcome.PRURL != "" {
			color = "#2eb886"
		} else if job.Outcome.CloseIssue {
			color = "#36c5f0"
		}
		return map[string]any{
			"text": text,
			"attachments": []map[string]any{
				{"color": color, "text": text},
			},
		}
	case discord:
		color := 0xFEE75C
		if job.Outcome.PRURL != "" {
			color = 0x57F287
		} else if job.Outcome.CloseIssue {
			color = 0x5865F2
		}
		return map[string]any{
			"embeds": []map[string]any{
				{"description": plainText(job), "color": color},
			},
			"allowed_mentions": map[string]any{"parse": []string{}},
		}
	default:
		return map[string]any{
			"repo":         job.Repo,
			"issue_number": job.IssueNumber,
			"issue_url":    job.IssueURL,
			"title":        job.Title,
			"summary":      job.Outcome.Summary,
			"pr_url":       job.Outcome.PRURL,
			"closed_issue": job.Outcome.CloseIssue,
		}
	}
}

func telegramText(job domain.IssueJob) string {
	icon := "⚠️"
	status := "Attention Required"
	if job.Outcome.PRURL != "" {
		icon = "🔨"
		status = "Draft PR Opened"
	} else if job.Outcome.CloseIssue {
		icon = "✅"
		status = "No Code Change Needed (Issue Closed)"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s <b>heal-agent | %s</b>\n\n", icon, html.EscapeString(status))
	fmt.Fprintf(&b, "<b>Repository:</b> <a href=\"https://github.com/%s\">%s</a>\n", html.EscapeString(job.Repo), html.EscapeString(job.Repo))
	if job.IssueURL != "" {
		fmt.Fprintf(&b, "<b>Issue:</b> <a href=\"%s\">#%d — %s</a>\n", html.EscapeString(job.IssueURL), job.IssueNumber, html.EscapeString(shortText(job.Title, 120)))
	}
	if job.Outcome.PRURL != "" {
		fmt.Fprintf(&b, "<b>Draft PR:</b> <a href=\"%s\">%s</a>\n", html.EscapeString(job.Outcome.PRURL), html.EscapeString(job.Outcome.PRURL))
	}
	fmt.Fprintf(&b, "\n%s", html.EscapeString(shortText(job.Outcome.Summary, 1500)))
	return b.String()
}

func plainText(job domain.IssueJob) string {
	var b strings.Builder
	fmt.Fprintf(&b, "heal-agent | %s #%d (%s)\n\n%s", job.Repo, job.IssueNumber, shortText(job.Title, 120), shortText(job.Outcome.Summary, 1500))
	if job.IssueURL != "" {
		fmt.Fprintf(&b, "\n\nIssue: %s", job.IssueURL)
	}
	if job.Outcome.PRURL != "" {
		fmt.Fprintf(&b, "\nDraft PR: %s", job.Outcome.PRURL)
	}
	return b.String()
}

func shortText(text string, size int) string {
	if len(text) <= size {
		return text
	}
	for !utf8.RuneStart(text[size]) {
		size--
	}
	return text[:size] + "…"
}
