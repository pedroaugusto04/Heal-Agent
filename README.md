# heal-agent

> **Autonomous GitHub Repository Repair Service**  
> Diagnoses issues, fixes bugs defensively, and opens Draft Pull Requests for review.

---

## What is heal-agent?

**heal-agent** is an autonomous background assistant for your GitHub repositories. When a bug report or task is opened and labeled (e.g., `heal-agent`), the agent picks it up, investigates the problem in an isolated clone of your repository, crafts a minimal defensive fix, and submits a **Draft Pull Request** ready for your continuous integration (CI) and code review.

It acts as an autonomous first responder: you wake up to a draft pull request that addresses the issue, complete with an explanation of what changed and what tests were run.

---

## How It Works (The Core Mechanism)

```
GitHub Issue (labeled 'heal-agent')
         │
         ▼
[ Webhook Listener ] ────► [ Persistent SQLite Queue ]
                                     │
                                     ▼
                          [ Background Worker ]
                                     │
            ┌────────────────────────┴────────────────────────┐
            ▼                                                 ▼
[ Credential-Free Clone ]                        [ Sandboxed Agent (bwrap) ]
(full native Git history,                         (runs codex or agy in an
 zero tokens or remote access)                     isolated bubblewrap sandbox)
            │                                                 │
            └────────────────────────┬────────────────────────┘
                                     ▼
                   [ Out-of-Sandbox SHA-256 Audit ]
                   (audits exact changes, enforces
                    strict file/size allowlists)
                                     │
                                     ▼
                   [ GitHub Draft Pull Request ]
                   (opened for team review and CI)
```

1. **Issue Trigger:** A GitHub Webhook fires when an issue is opened or given the trigger label (default: `heal-agent`).
2. **Reliable Queue:** Jobs are stored in an incremental SQLite database with strict rate limits (`4/hr` global, `1/hr` per repo) to prevent runaway costs or loops.
3. **Sandbox Execution:** The repository is cloned into a credential-free directory (all remotes, `.env`, and secret files are removed). The AI agent (`codex` or `agy`) runs inside a **Bubblewrap sandbox** with read-only system toolchains and dedicated caches.
4. **Independent Audit:** The agent's output is not blindly trusted. Changes are verified **outside the sandbox** via SHA-256 file hashing against strict allowlists (only source code and dependency manifests; infrastructure and CI/CD files are strictly protected).
5. **Draft Pull Request:** If a valid fix is produced, heal-agent pushes a dedicated branch, opens a Draft PR referencing the original issue, and optionally notifies your team via Telegram or webhook.

---

## Key Highlights

- **Safe by Design:** The AI agent never receives your `GITHUB_TOKEN` or cloud credentials. It only sees source code and native git history.
- **Provider Fallback:** Supports a customizable fallback chain between **Codex** (OpenAI) and **AGY** (Google Antigravity/Gemini). If one provider experiences a timeout or rate limit, the other seamlessly takes over.
- **Defensive & Minimal:** The agent is instructed to make minimal, targeted fixes and to decline opening a PR if the issue is not reproducible or lacks clear evidence.
- **Network Isolation:** Built-in cgroup firewall rules block access to local host services (databases, internal APIs) and cloud metadata services.

---

## Quick Start

### 1. Requirements

- A Linux host/VPS (Ubuntu 22.04/24.04 recommended, `x86_64` or `arm64`)
- Docker & Docker Compose
- `bubblewrap` installed on the host (`sudo apt-get install bubblewrap`)
- Host CLI for your AI provider (`codex` and/or `agy`) installed and authenticated on the host

### 2. Configuration

Copy the example environment file:

```bash
cp .env.example .env
```

Edit `.env` with your settings:

```ini
# Application configuration
HEAL_AGENT_WEBHOOK_SECRET=your_webhook_hmac_secret
HEAL_AGENT_GITHUB_TOKEN=ghp_your_github_token
HEAL_AGENT_REPOS=your-username/*
HEAL_AGENT_TRIGGER_LABEL=heal-agent

# Optional Telegram notifications
HEAL_AGENT_TELEGRAM_BOT_TOKEN=
HEAL_AGENT_TELEGRAM_CHAT_ID=

# Deployment target
VPS_HOST=your.vps.ip
VPS_SSH_KEY=/path/to/your/ssh-key.key
```

### 3. Deploy to Your Server

Run the deployment script:

```bash
./scripts/deploy.sh
```

The script runs quality checks, cross-compiles the host binary for your server's architecture, synchronizes files, and launches the systemd bridge and Docker container.

### 4. Configure GitHub Webhook

In your GitHub repository (or organization) settings under **Webhooks**:

- **Payload URL:** `https://your-domain/heal-agent/webhooks/github` (or your reverse proxy path)
- **Content type:** `application/json`
- **Secret:** The same value set in `HEAL_AGENT_WEBHOOK_SECRET`
- **Events:** Select **Issues** (opened, labeled)

---

## How to Use

1. Open an issue describing a bug, edge case, or required fix in your repository.
2. Add the label `heal-agent` (or let an authorized author open it).
3. `heal-agent` will analyze the codebase, attempt a fix, and open a **Draft Pull Request** linked to your issue with an explanation of the changes.

---

## License

MIT
