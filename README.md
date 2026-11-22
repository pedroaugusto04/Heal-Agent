# Heal-Agent

> **Autonomous GitHub Repository Repair Service**  
> Diagnoses issues, fixes bugs defensively, and opens Draft Pull Requests for review.

---

## What is Heal-Agent?

**Heal-Agent** is an autonomous background assistant for your GitHub repositories. When a bug report or task is opened and labeled (e.g., `heal-agent`), the agent picks it up, investigates the problem in an isolated clone of your repository, crafts a minimal defensive fix, and submits a **Draft Pull Request** ready for your continuous integration (CI) and code review.

It acts as an autonomous first responder: you wake up to a draft pull request that addresses the issue, complete with an explanation of what changed and what tests were run.

---

## How It Works (The Core Mechanism)

```
GitHub Issue (labeled 'heal-agent')
         │
         ▼
[ Webhook Listener (POST /webhooks/github) ] ────► [ Persistent SQLite Queue (WAL) ]
                                                            │
                                                            ▼
                                                 [ Background Worker ]
                                                            │
            ┌───────────────────────────────────────────────┴──────────────────────────────────────────────┐
            ▼                                                                                              ▼
[ Credential-Free Clone ]                                                                     [ Sandboxed Agent (bwrap) ]
(full native Git history,                                                                      (runs codex or agy with read-only
 zero tokens or remote access)                                                                 toolchains & cgroup network guard)
            │                                                                                              │
            └───────────────────────────────────────────────┬──────────────────────────────────────────────┘
                                                            ▼
                                              [ Out-of-Sandbox SHA-256 Audit ]
                                              (audits exact changes, enforces
                                               strict file/size allowlists)
                                                            │
                                                            ▼
                                              [ GitHub Draft Pull Request ]
                                              (opened for team review and CI)
```

1. **Issue Trigger:** A GitHub Webhook fires when an issue is opened or labeled with `HEAL_AGENT_TRIGGER_LABEL` (default: `heal-agent`).
2. **Reliable Queue & Rate Limiting:** Jobs are persisted in SQLite (WAL mode, `busy_timeout(5000)`) with rolling hourly rate limits (`4/hr` global, `1/hr` per repo) and deduplication.
3. **Credential-Free Isolation:** The repository is cloned with full native Git history, but remote credentials, `.git/hooks/`, `.env*`, `.codex/`, `.gemini/`, and `.agents/` are stripped before execution.
4. **Sandboxed Execution:** The host bridge executes `codex` (OpenAI) and/or `agy` (Google Gemini) inside a **Bubblewrap (`bwrap`)** sandbox with read-only system toolchains, dedicated caches (`~/.cache/heal-agent`), isolated `tmpfs` `/home/heal`, and an `nftables` cgroup network guard blocking access to host services and cloud metadata.
5. **Independent Out-of-Sandbox Audit:** The agent's output is not blindly trusted. Changes are verified outside the sandbox via SHA-256 file hashing against strict allowlists (allowed source/config files and manifests up to 128 KiB, dependency lockfiles up to 4 MiB, max 24 files and 6 MiB total diff). Deployment configs, CI/CD (`.github/`), and Dockerfiles are strictly blocked.
6. **Draft Pull Request & Notifications:** If a valid fix is produced, Heal-Agent pushes a dedicated branch, opens a Draft PR referencing the original issue, and optionally notifies your team via Telegram or HTTP webhook.

---

## Key Highlights

- **Safe by Design:** The AI agent never receives `GITHUB_TOKEN` or cloud credentials. It only sees source code and native git history.
- **Multi-Provider Fallback:** Supports a customizable fallback chain between **Codex** (OpenAI) and **AGY** (Google Antigravity/Gemini). If one provider experiences a timeout or rate limit, the next seamlessly takes over.
- **Configurable Models & Reasoning:** Independently configure models and reasoning effort levels for both Codex (`HEAL_AGENT_CODEX_MODEL`, `HEAL_AGENT_CODEX_EFFORT`) and AGY (`HEAL_AGENT_AGY_MODEL`, `HEAL_AGENT_AGY_EFFORT`).
- **Network Isolation:** Built-in cgroup firewall rules block access to local host services (databases, internal APIs on `127.0.0.0/8`), private networks (RFC 1918), and cloud metadata services (`169.254.169.254`), while allowing DNS and outbound public traffic for package managers and AI APIs.
- **Flexible Deployment:** Deploy automatically via GitHub Actions CI/CD or with the self-contained deployment script supporting architecture auto-detection (`x86_64`/`amd64` and `aarch64`/`arm64`).

---

## Quick Start

### 1. Requirements

- A Linux host/VPS (Ubuntu 22.04/24.04 recommended, `amd64` or `arm64`)
- Docker & Docker Compose
- `bubblewrap` installed on the host:
  ```bash
  sudo apt-get install -y bubblewrap nftables
  ```
- Host CLI for your AI provider (`codex` and/or `agy`) installed and authenticated on the host
- Go 1.24+ (if compiling locally or modifying code)

### 2. Configuration

Copy the example environment file:

```bash
cp .env.example .env
```

Edit `.env` with your settings:

```ini
# ==============================================================================
# Application Configuration (Heal-Agent runtime)
# ==============================================================================

# GitHub Webhook HMAC-SHA256 secret (generate with: openssl rand -hex 32)
HEAL_AGENT_WEBHOOK_SECRET=your_webhook_hmac_secret

# GitHub Personal Access Token or Fine-Grained Token (permissions: Contents R/W, Pull Requests R/W, Issues R/W)
HEAL_AGENT_GITHUB_TOKEN=ghp_your_github_token

# Comma-separated repository allowlist (supports exact "owner/repo" and wildcard "owner/*")
HEAL_AGENT_REPOS=my-org/*

# GitHub Issue label that triggers autonomous repair (default: heal-agent)
HEAL_AGENT_TRIGGER_LABEL=heal-agent

# Optional comma-separated GitHub login allowlist for issue authors / labelers (empty allows all)
HEAL_AGENT_ALLOWED_AUTHORS=

# Host port binding for the webhook server (POST /webhooks/github, GET /healthz)
HEAL_AGENT_LISTEN_ADDR=127.0.0.1:18081

# Host directory (mode 0700) containing agent.sock served by heal-agent bridge
HEAL_AGENT_SOCKET_DIR=/run/heal-agent

# Agent CLI providers in fallback order: codex,agy (default: codex,agy)
HEAL_AGENT_PROVIDERS=codex,agy

# Codex configuration (defaults: model gpt-6-luna, reasoning effort medium)
# HEAL_AGENT_CODEX_MODEL=gpt-6-luna
# HEAL_AGENT_CODEX_EFFORT=medium

# AGY configuration (defaults: model gemini-3.8-flash-medium, reasoning effort medium)
# HEAL_AGENT_AGY_MODEL=gemini-3.8-flash-medium
# HEAL_AGENT_AGY_EFFORT=medium

# Optional notifications (Telegram Bot API and/or Slack/Discord/generic HTTP webhook)
HEAL_AGENT_TELEGRAM_BOT_TOKEN=
HEAL_AGENT_TELEGRAM_CHAT_ID=
HEAL_AGENT_WEBHOOK_URL=

# ==============================================================================
# Production Deployment Configuration (used by scripts/deploy.sh)
# ==============================================================================

VPS_HOST=your.vps.ip
VPS_USER=ubuntu
VPS_SSH_KEY=/path/to/your/ssh-key.key
HEAL_AGENT_REMOTE_DIR=heal-agent
APP_FRONT_PORT=8089
# TARGET_ARCH= # arm64 or amd64 (auto-detected via SSH if left blank)
PUBLIC_WEBHOOK_URL=https://your-domain/heal-agent/webhooks/github
SETUP_NGINX=true
```

### 3. Deployment

#### Option A: Automated via GitHub Actions

Heal-Agent includes a production GitHub Actions workflow ([`.github/workflows/deploy.yml`](.github/workflows/deploy.yml)). When you push to `main` (or trigger `workflow_dispatch`), it will:
1. Run `go test -v -race ./...` and `go vet ./...`.
2. Cross-compile the host bridge binary.
3. Synchronize files to your server via SSH/rsync.
4. Restart the systemd `heal-agent-bridge.service` and rebuild the Docker container.
5. Verify health check on `http://127.0.0.1:18081/healthz`.

#### Option B: Manual Deployment Script

You can also deploy directly from your local terminal:

```bash
./scripts/deploy.sh
```

The script runs quality checks, cross-compiles the host binary for your server's target architecture (auto-detected as `amd64` or `arm64`), synchronizes files, configures Nginx, and launches the systemd bridge and Docker container.

### 4. Configure GitHub Webhook

In your GitHub repository (or organization) settings under **Settings > Webhooks > Add webhook**:

- **Payload URL:** `https://your-domain/heal-agent/webhooks/github` (or your reverse proxy path to port `8089`)
- **Content type:** `application/json`
- **Secret:** The same secret configured in `HEAL_AGENT_WEBHOOK_SECRET`
- **Events:** Select **Let me select individual events** and check **Issues** (opened, labeled)
- **Active:** Ensure the checkbox is checked

---

## How to Use

1. Open an issue describing a bug, edge case, or required fix in your repository.
2. Add the label `heal-agent` (or let an authorized author open it).
3. **Heal-Agent** will analyze the codebase, attempt a fix, and open a **Draft Pull Request** linked to your issue with an explanation of the changes.

---

## Architecture & Security Details

- **Single Concurrency Semaphore:** The host bridge enforces a 1-slot concurrency semaphore to prevent CPU/memory spikes on the host.
- **Socket Permissions:** The bridge verifies Unix socket ownership and permissions (`0700` parent directory, `0600` socket file).
- **Bubblewrap Mounts:** The agent runs with `--die-with-parent`, `--new-session`, `--unshare-pid`, `--unshare-ipc`, `--unshare-uts`, and `--clearenv`. Host toolchains (`/usr`, `/bin`, `/lib`, Node, Python, Rust, Go) are mounted strictly read-only (`--ro-bind-try`).
- **File Allowlist:** Modifications are permitted only for source code files, database migrations, configuration files, and dependency manifests. Infrastructure files (`Dockerfile`, `compose*.yaml`, `deploy/`, `scripts/deploy/`) and secrets (`.env*`) are strictly blocked.

---

## License

MIT
