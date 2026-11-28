# Heal-Agent

> **Autonomous GitHub Repository Repair Service**  
> Diagnoses issues, fixes bugs defensively, opens Draft Pull Requests, and automatically heals broken CI/CD tests.

---

## What is Heal-Agent?

**Heal-Agent** is an autonomous background assistant for GitHub repositories:
* **GitHub Issues:** When a bug report or task is labeled (e.g., `heal-agent`), the agent investigates the problem in an isolated clone, crafts a minimal defensive fix, and submits a **Draft Pull Request** ready for review.
* **CI/CD Auto-Healing:** When a GitHub Actions test workflow fails on a Pull Request or direct push to any branch (`main`, `develop`, etc.), Heal-Agent extracts the failure log, reproduces the issue in a sandbox, and delivers a fix — **committing directly to the PR branch** or opening a **Draft PR** for direct branch pushes.

It acts as an autonomous first responder: you wake up to working CI and resolved issues with clear explanations of what changed and what tests were run.

---

<a name="how-it-works"></a>
## How It Works

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/architecture-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/architecture-light.svg" />
    <img alt="Heal-Agent Architecture" src="assets/architecture-light.svg" width="100%" />
  </picture>
</p>

1. **GitHub Trigger:** Activates automatically on GitHub Issues labeled `heal-agent` or when CI/CD test workflows fail.
2. **Investigation & Fix:** Fetches failure logs and repository history so the AI agent (`codex` or `agy`) can diagnose the root cause and craft the minimal fix.
3. **Automated Verification:** Runs the project's build and test suites before publishing — iterating automatically if checks still fail.
4. **Delivery & Alerts:** Commits directly to the PR branch (for failing PRs) or opens a Draft Pull Request (for issues and branch pushes), with optional Telegram or webhook notifications.

---

## Quick Start

### 1. Requirements

- Linux (`amd64` or `arm64`)
- Docker & Docker Compose
- Sandbox tools installed on the host:
  ```bash
  sudo apt-get install -y bubblewrap nftables rootlesskit slirp4netns uidmap
  ```
- CLI for your AI provider (`codex` and/or `agy`) authenticated on the host
- Go 1.24+ (if compiling from source)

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

### 4. Start the Service

- **Local Machine / Server:**
  ```bash
  # 1. Start the host repair bridge (runs AI in sandbox)
  heal-agent bridge codex,agy /run/heal-agent/agent.sock &

  # 2. Start the webhook server and worker container
  docker compose -f compose.yaml -f compose.agent.yaml up -d
  ```

- **Automated Remote Deployment:**
  Configure `VPS_HOST`, `VPS_SSH_KEY` in `.env` and run:
  ```bash
  ./scripts/deploy.sh
  ```

---

## How to Use

* **Auto-Heal on CI Failure:** Simply work on your PR or push to your branch. If a test workflow fails, Heal-Agent automatically downloads the failure log, reproduces the issue in the sandbox, runs project tests, and commits the fix to your PR (or opens a Draft PR for direct branch pushes).
* **Manual Issue Repair:** Open an issue describing a bug or task and add the label `heal-agent`. Heal-Agent will investigate and submit a Draft Pull Request ready for review.
