package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"heal-agent/internal/domain"
)

type format int

const (
	generic format = iota
	slack
	discord
	telegram
)

type Webhook struct {
	client  *http.Client
	target  string
	channel string
	format  format
}

type Noop struct{}

func (Noop) Notify(context.Context, domain.IssueJob) error {
	return nil
}

type Multi struct {
	Targets []domain.Notifier
}

func (m Multi) Notify(ctx context.Context, job domain.IssueJob) error {
	var errs []error
	for _, target := range m.Targets {
		if err := target.Notify(ctx, job); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func NewWebhook(target string) (*Webhook, error) {
	u, err := url.Parse(strings.TrimSpace(target))
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Fragment != "" {
		return nil, errors.New("HEAL_AGENT_WEBHOOK_URL must be an HTTP(S) endpoint")
	}
	kind := generic
	switch strings.ToLower(u.Hostname()) {
	case "hooks.slack.com", "hooks.slack-gov.com":
		kind = slack
	case "discord.com", "discordapp.com", "canary.discord.com", "ptb.discord.com":
		kind = discord
	}
	return &Webhook{client: httpClient(), target: u.String(), format: kind}, nil
}

func NewTelegram(token, channel string) (*Webhook, error) {
	return NewTelegramWithBaseURL("https://api.telegram.org", token, channel)
}

func NewTelegramWithBaseURL(baseURL, token, channel string) (*Webhook, error) {
	token = strings.TrimSpace(token)
	channel = strings.TrimSpace(channel)
	key, secret, found := strings.Cut(token, ":")
	if _, err := strconv.ParseUint(key, 10, 64); err != nil || !found || secret == "" ||
		strings.ContainsAny(secret, "/:?#% \t\n\r") || channel == "" {
		return nil, errors.New("invalid Telegram bot token or missing chat ID")
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	return &Webhook{
		client:  httpClient(),
		target:  baseURL + "/bot" + token + "/sendMessage",
		channel: channel,
		format:  telegram,
	}, nil
}

func httpClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (w *Webhook) Notify(ctx context.Context, job domain.IssueJob) error {
	if w.format == telegram && job.Outcome.PRURL == "" {
		return nil
	}
	data, err := json.Marshal(w.payload(job))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.target, bytes.NewReader(data))
	if err != nil {
		return errors.New("build notification request")
	}
	req.Header.Set("Content-Type", "application/json")
	if w.format == generic {
		dedupKey := job.DedupKey
		if dedupKey == "" {
			dedupKey = job.ComputeDedupKey()
		}
		req.Header.Set("Idempotency-Key", "heal-agent-"+dedupKey)
	}
	resp, err := w.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("notification transport failed")
	}
	return validateResponse(resp, w.format == telegram)
}

func validateResponse(resp *http.Response, telegramResult bool) error {
	defer func() {
		// Closing a response body after receiving status does not affect delivery.
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("notification endpoint returned HTTP %d", resp.StatusCode)
	}
	if !telegramResult {
		return nil
	}
	var result struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&result); err != nil || !result.OK {
		return errors.New("Telegram did not confirm delivery")
	}
	return nil
}
