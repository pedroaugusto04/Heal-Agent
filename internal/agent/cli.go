package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"
)

const agentOutputLimit = 128 * 1024

type agentProvider string

const (
	agentCodex agentProvider = "codex"
	agentAGY   agentProvider = "agy"
)

type agentRunner struct {
	provider agentProvider
	path     string
	model    string
	effort   string
}

type agentCLI struct {
	runners []agentRunner
}

func (r agentRunner) codex(ctx context.Context, dir, input, schema string) (_ string, err error) {
	state, err := os.MkdirTemp("", "heal-codex-")
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(state)) }()
	schemaPath := filepath.Join(state, "schema.json")
	outputPath := filepath.Join(state, "result.json")
	if err := os.WriteFile(schemaPath, []byte(schema), 0600); err != nil {
		return "", err
	}
	args := []string{
		"exec", "--dangerously-bypass-approvals-and-sandbox", "--ephemeral",
		"--skip-git-repo-check",
		"--ignore-user-config", "--ignore-rules",
		"--output-schema", schemaPath, "--output-last-message", outputPath,
	}
	if r.effort != "" {
		args = append(args, "-c", fmt.Sprintf("model_reasoning_effort=%q", r.effort))
	}
	cmd, err := r.command(ctx, dir, state, append(args, "-"))
	if err != nil {
		return "", err
	}
	cmd.Stdin = strings.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", agentCommandError(ctx, err, stderr.String())
	}
	return readAgentOutputFile(outputPath)
}

func (r agentRunner) agy(ctx context.Context, dir, input, schema string) (string, error) {
	event := agyPrompt{Event: "user", Message: agyMessage{Content: input}}
	var stdin bytes.Buffer
	if err := json.NewEncoder(&stdin).Encode(event); err != nil {
		return "", err
	}
	args := []string{
		"--mode", "accept-edits", "--sandbox",
		"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", schema,
	}
	if r.effort != "" {
		args = append(args, "--effort", r.effort)
	}
	cmd, err := r.command(ctx, dir, "", args)
	if err != nil {
		return "", err
	}
	cmd.Stdin = &stdin
	output := limitedAgentOutput{limit: 512 * 1024}
	cmd.Stdout = &output
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", agentCommandError(ctx, err, stderr.String())
	}
	return agyResult(output.Bytes())
}

type agyPrompt struct {
	Event   string     `json:"event"`
	Message agyMessage `json:"message"`
}

type agyMessage struct {
	Content string `json:"content"`
}

func agyResult(output []byte) (string, error) {
	lines := bufio.NewScanner(bytes.NewReader(output))
	lines.Buffer(make([]byte, 4096), agentOutputLimit)
	for lines.Scan() {
		var event struct {
			Event  string `json:"event"`
			Result struct {
				Status string          `json:"status"`
				Output json.RawMessage `json:"structured_output"`
			} `json:"result"`
		}
		if err := json.Unmarshal(lines.Bytes(), &event); err != nil {
			return "", errors.New("AGY returned an invalid event")
		}
		if event.Event == "result" && event.Result.Status == "SUCCESS" && len(event.Result.Output) > 0 {
			return string(event.Result.Output), nil
		}
	}
	if err := lines.Err(); err != nil {
		return "", fmt.Errorf("read AGY output: %w", err)
	}
	return "", errors.New("AGY did not return a successful structured response")
}

func (r agentRunner) command(ctx context.Context, dir, scratchDir string, args []string) (*exec.Cmd, error) {
	if r.model != "" {
		if len(args) > 0 && args[len(args)-1] == "-" {
			args = append(args[:len(args)-1], "--model", r.model, "-")
		} else {
			args = append(args, "--model", r.model)
		}
	}
	return r.isolatedCommand(ctx, dir, scratchDir, args)
}

func agentCommandError(ctx context.Context, err error, stderr string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if msg := strings.TrimSpace(stderr); msg != "" {
		return fmt.Errorf("agent command failed: %w (%s)", err, truncateUTF8(msg, 256))
	}
	return fmt.Errorf("agent command failed: %w", err)
}

func truncateUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit] + "..."
}

func readAgentOutputFile(name string) (string, error) {
	// The sandbox controls this path. Refuse symlinks and avoid blocking on FIFOs.
	file, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", fmt.Errorf("open agent output: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", fmt.Errorf("inspect agent output: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("agent output must be a regular file")
	}
	return readAgentOutput(file)
}

func readAgentOutput(reader io.Reader) (string, error) {
	body, err := io.ReadAll(io.LimitReader(reader, agentOutputLimit+1))
	if err != nil {
		return "", err
	}
	if len(body) > agentOutputLimit {
		return "", errors.New("agent output exceeds the limit")
	}
	return string(body), nil
}

type limitedAgentOutput struct {
	bytes.Buffer
	limit int
}

func (w *limitedAgentOutput) Write(p []byte) (int, error) {
	if len(p) > w.limit-w.Len() {
		return 0, errors.New("agent output exceeds the limit")
	}
	return w.Buffer.Write(p)
}
