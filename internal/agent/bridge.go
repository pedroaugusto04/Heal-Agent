package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"heal-agent/internal/domain"
)

const (
	repairMetadataLimit = 32 << 20
	agentRepairPath     = "/repair"
	repairRequestLimit  = 2*((domain.RepairArchiveLimit+2)/3*4) + repairMetadataLimit
	repairResponseLimit = 8 << 20
)

type AgentFixer struct {
	client *http.Client
}

func NewAgentFixer(socket string) (*AgentFixer, error) {
	if !filepath.IsAbs(socket) {
		return nil, errors.New("HEAL_AGENT_SOCKET must be an absolute socket path")
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}
	return &AgentFixer{
		client: &http.Client{
			Transport: transport,
			Timeout:   domain.RepairTimeout + 15*time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (a *AgentFixer) Repair(ctx context.Context, input domain.RepairInput) (domain.RepairResult, error) {
	var result domain.RepairResult
	body, err := json.Marshal(input)
	if err != nil {
		return domain.RepairResult{}, fmt.Errorf("encode agent request: %w", err)
	}
	if len(body) > repairRequestLimit {
		return domain.RepairResult{}, errors.New("agent repair request exceeds the input limit")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://heal-agent"+agentRepairPath, bytes.NewReader(body))
	if err != nil {
		return domain.RepairResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return domain.RepairResult{}, fmt.Errorf("connect to heal-agent bridge: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return domain.RepairResult{}, fmt.Errorf("heal-agent bridge returned HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, repairResponseLimit)).Decode(&result); err != nil {
		return domain.RepairResult{}, fmt.Errorf("decode agent repair response: %w", err)
	}
	return result, nil
}

func RunAgentBridge(ctx context.Context, providers, socket string, getenv func(string) string) error {
	runners, err := buildRunners(providers, getenv)
	if err != nil {
		return err
	}
	listener, err := listenAgent(socket)
	if err != nil {
		return err
	}
	cli := agentCLI{runners: runners}
	server := &http.Server{
		Handler:           cli.handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      domain.RepairTimeout + 15*time.Second,
		IdleTimeout:       15 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	stopped := make(chan error, 1)
	var workers sync.WaitGroup
	defer workers.Wait()
	workers.Go(func() { stopped <- server.Serve(listener) })
	slog.Info("heal-agent bridge listening", "providers", providers, "socket", socket)
	select {
	case err := <-stopped:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := server.Shutdown(shutdownCtx)
		serveErr := <-stopped
		if !errors.Is(serveErr, http.ErrServerClosed) {
			return errors.Join(err, serveErr)
		}
		return err
	}
}

func parseProviders(input string) ([]agentProvider, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" || trimmed == "default" {
		return []agentProvider{agentCodex, agentAGY}, nil
	}
	var list []agentProvider
	for _, item := range strings.Split(trimmed, ",") {
		p := strings.ToLower(strings.TrimSpace(item))
		if p == "" {
			continue
		}
		if p != string(agentCodex) && p != string(agentAGY) {
			return nil, fmt.Errorf("unsupported agent provider %q (must be codex or agy)", p)
		}
		list = append(list, agentProvider(p))
	}
	if len(list) == 0 {
		return nil, errors.New("no valid agent providers specified")
	}
	return list, nil
}

func resolveRunnerConfig(p agentProvider, getenv func(string) string) (model, effort string) {
	switch p {
	case agentCodex:
		model = getenv("HEAL_AGENT_CODEX_MODEL")
		if model == "" {
			model = getenv("HEAL_AGENT_MODEL")
		}
		if model == "" {
			model = getenv("AUTO_HEAL_AGENT_MODEL")
		}
		if model == "" {
			model = "gpt-6-luna"
		}
		effort = getenv("HEAL_AGENT_CODEX_EFFORT")
		if effort == "" {
			effort = getenv("HEAL_AGENT_EFFORT")
		}
		if effort == "" {
			effort = "medium"
		}
	case agentAGY:
		model = getenv("HEAL_AGENT_AGY_MODEL")
		if model == "" {
			model = getenv("HEAL_AGENT_MODEL")
		}
		if model == "" {
			model = getenv("AUTO_HEAL_AGENT_MODEL")
		}
		if model == "" {
			model = "gemini-3.8-flash-medium"
		}
		effort = getenv("HEAL_AGENT_AGY_EFFORT")
		if effort == "" {
			effort = getenv("HEAL_AGENT_EFFORT")
		}
		if effort == "" {
			effort = "medium"
		}
	}
	return model, effort
}

func buildRunners(providers string, getenv func(string) string) ([]agentRunner, error) {
	list, err := parseProviders(providers)
	if err != nil {
		return nil, err
	}
	runners := make([]agentRunner, 0, len(list))
	for _, p := range list {
		binary, err := exec.LookPath(string(p))
		if err != nil {
			return nil, fmt.Errorf("find %s in PATH: %w", p, err)
		}
		model, effort := resolveRunnerConfig(p, getenv)
		runners = append(runners, agentRunner{
			provider: p,
			path:     binary,
			model:    model,
			effort:   effort,
		})
	}
	return runners, nil
}

func listenAgent(socket string) (*net.UnixListener, error) {
	if !filepath.IsAbs(socket) {
		return nil, errors.New("agent socket path must be absolute")
	}
	dir, err := os.Stat(filepath.Dir(socket))
	if err != nil {
		return nil, fmt.Errorf("inspect agent socket directory: %w", err)
	}
	if !dir.IsDir() || dir.Mode().Perm()&0077 != 0 {
		return nil, errors.New("agent socket directory must be private (0700)")
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("listen on agent socket: %w", err)
	}
	if err := os.Chmod(socket, 0600); err != nil {
		return nil, errors.Join(err, listener.Close())
	}
	return listener, nil
}

func (a agentCLI) handler() http.Handler {
	slot := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc(http.MethodPost+" "+agentRepairPath, func(w http.ResponseWriter, r *http.Request) {
		a.serveRepair(w, r, slot)
	})
	return mux
}

func (a agentCLI) serveRepair(w http.ResponseWriter, r *http.Request, slot chan struct{}) {
	select {
	case slot <- struct{}{}:
		defer func() { <-slot }()
	default:
		http.Error(w, "agent busy", http.StatusServiceUnavailable)
		return
	}
	var input domain.RepairInput
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, repairRequestLimit))
	if err != nil || json.Unmarshal(raw, &input) != nil || len(input.Archive) == 0 ||
		len(input.Archive) > domain.RepairArchiveLimit || len(input.BaseArchive) > domain.RepairArchiveLimit {
		http.Error(w, "invalid repository repair request", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), domain.RepairTimeout)
	defer cancel()
	result, err := a.repair(ctx, input)
	if err != nil {
		slog.Warn("Repository repair failed", "error", err)
		http.Error(w, "repository repair or validation failed", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(result); err != nil {
		slog.Warn("Could not return repository repair", "error", err)
	}
}
