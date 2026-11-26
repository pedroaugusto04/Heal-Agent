# Heal-Agent

> **Autonomous GitHub Repository Repair Service**  
> Diagnoses issues, fixes bugs defensively, opens Draft Pull Requests, and automatically heals broken CI/CD tests.

---

## What is Heal-Agent?

**Heal-Agent** is an autonomous background assistant for your GitHub repositories:
* **GitHub Issues:** When a bug report or task is labeled (e.g., `heal-agent`), the agent investigates the problem in an isolated clone, crafts a minimal defensive fix, and submits a **Draft Pull Request** ready for review.
* **CI/CD Auto-Healing:** When a GitHub Actions test workflow fails on a Pull Request or direct push to any branch (`main`, `develop`, etc.), Heal-Agent extracts the failure log, reproduces the issue in a sandbox, and delivers a fix — **committing directly to the PR branch** or opening a **Draft PR** for direct branch pushes.

It acts as an autonomous first responder: you wake up to working CI and resolved issues with clear explanations of what changed and what tests were run.

---

## How It Works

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

1. **Trigger Options:**
   - **Issues:** GitHub Webhook fires when an issue is opened or labeled with `HEAL_AGENT_TRIGGER_LABEL` (default: `heal-agent`).
   - **CI/CD Failures:** GitHub Webhook fires on `workflow_run` failure. The agent fetches the failed step logs from GitHub Actions, stripping ANSI codes and extracting error traces.
2. **Reliable Queue & Rate Limiting:** Jobs are persisted in SQLite (WAL mode, `busy_timeout(5000)`) with rolling hourly rate limits (`4/hr` global, `1/hr` per repo) and deterministic deduplication.
3. **Anti-Looping Circuit Breaker:** Automatic repairs carry `[heal-agent]` commit markers and `Heal-Agent: auto-repair` trailers. Heal-Agent will never re-trigger on its own commits or attempt more than 1 fix per commit SHA.
4. **Credential-Free Isolation:** Repositories are cloned with full native Git history, but remote credentials, `.git/hooks/`, `.env*`, `.codex/`, `.gemini/`, and `.agents/` are stripped before execution.
5. **Sandboxed Execution:** The host bridge executes `codex` (OpenAI) and/or `agy` (Google Gemini) inside a **Bubblewrap (`bwrap`)** sandbox with read-only system toolchains, dedicated caches (`~/.cache/heal-agent`), isolated `tmpfs` `/home/heal`, and an `nftables` cgroup network guard blocking access to host services and cloud metadata.
6. **Independent Out-of-Sandbox Audit:** The agent's output is not blindly trusted. Changes are verified outside the sandbox via SHA-256 file hashing against strict allowlists (allowed source/config files and manifests up to 128 KiB, dependency lockfiles up to 4 MiB, max 24 files and 6 MiB total diff). Deployment configs, CI/CD (`.github/`), and Dockerfiles are strictly blocked.
7. **Delivery & Notifications:**
   - Publishes only after the agent reports that the required checks passed after its final change. If validation fails or cannot run, the job reports the blocker and leaves the issue open where applicable.
   - **In PRs:** Commits directly to the PR branch via fast-forward Git API and posts a diagnostic comment on the PR.
   - **On Direct Branch Pushes:** Opens a Draft PR targeting the affected branch with explanation and validation results in the description.
   - Optional team notifications via Telegram or HTTP webhook.

---

## Key Highlights

- **Safe by Design:** The AI agent never receives `GITHUB_TOKEN` or cloud credentials. It only sees source code and native git history.
- **Multi-Provider Fallback:** Supports a customizable fallback chain between **Codex** (OpenAI) and **AGY** (Google Antigravity/Gemini). If one provider experiences a timeout or rate limit, the next seamlessly takes over.
- **Configurable Models & Reasoning:** Independently configure models and reasoning effort levels for both Codex (`HEAL_AGENT_CODEX_MODEL`, `HEAL_AGENT_CODEX_EFFORT`) and AGY (`HEAL_AGENT_AGY_MODEL`, `HEAL_AGENT_AGY_EFFORT`).
- **Network Isolation:** RootlessKit and slirp4netns give each repair its own loopback for local test servers. The bridge cgroup firewall blocks access to host services, private networks (RFC 1918), and cloud metadata while allowing DNS and outbound public traffic for package managers and AI APIs.

---

## Quick Start

### 1. Requirements

- A Linux host/VPS (Ubuntu 22.04/24.04 recommended, `amd64` or `arm64`)
- Docker & Docker Compose
- Sandbox tools installed on the host, with subordinate user and group IDs configured for the account that runs the bridge:
  ```bash
  sudo apt-get install -y bubblewrap nftables rootlesskit slirp4netns uidmap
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

# GitHub Personal Access Token or Fine-Grained Token (permissions: Actions Read, Contents R/W, Pull Requests R/W, Issues R/W)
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
```

### 3. Configure GitHub Webhook / App

In your GitHub repository, organization, or GitHub App:

- **Payload URL:** `https://your-domain/heal-agent/webhooks/github` (or your reverse proxy path to port `8089`)
- **Content type:** `application/json`
- **Secret:** The same secret configured in `HEAL_AGENT_WEBHOOK_SECRET`
- **Events:** Select **Let me select individual events** and check:
  - **Workflow runs** (for automatic CI/CD test failure repair)
  - **Issues** (opened, labeled)
- **Active:** Ensure the checkbox is checked

---

## How to Use

* **Auto-Heal on CI Failure:** Simply work on your PR or push to your branch. If a test workflow fails, Heal-Agent automatically downloads the failure log, reproduces the issue in the sandbox, runs project tests, and commits the fix to your PR (or opens a Draft PR for direct branch pushes).
* **Manual Issue Repair:** Open an issue describing a bug or task and add the label `heal-agent`. Heal-Agent will investigate and submit a Draft Pull Request ready for review.

---

## Architecture & Security Details

- **Single Concurrency Semaphore:** The host bridge enforces a 1-slot concurrency semaphore to prevent CPU/memory spikes on the host.
- **Socket Permissions:** The bridge verifies Unix socket ownership and permissions (`0700` parent directory, `0600` socket file).
- **Bubblewrap Mounts:** The agent runs with `--die-with-parent`, `--new-session`, `--unshare-pid`, `--unshare-ipc`, `--unshare-uts`, and `--clearenv`. Host toolchains (`/usr`, `/bin`, `/lib`, Node, Python, Rust, Go) are mounted strictly read-only (`--ro-bind-try`).
- **File Allowlist:** Modifications are permitted only for source code files, database migrations, configuration files, and dependency manifests. Infrastructure files (`Dockerfile`, `compose*.yaml`, `deploy/`, `scripts/deploy/`) and secrets (`.env*`) are strictly blocked.

---

## License

MIT
