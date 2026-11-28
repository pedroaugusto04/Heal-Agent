# Heal-Agent
---

## What is Heal-Agent?

**Heal-Agent** is an autonomous background assistant for GitHub repositories:
* **GitHub Issues:** When a bug report or task is labeled (e.g., `heal-agent`), the agent investigates the problem in an isolated clone, crafts a minimal defensive fix, and submits a **Draft Pull Request** ready for review.
* **CI/CD Auto-Healing:** When a GitHub Actions test workflow fails on a Pull Request or direct push to any branch (`main`, `develop`, etc.), Heal-Agent extracts the failure log, reproduces the issue in a sandbox, and delivers a validated fix. It can commit to an eligible branch of an existing PR or open a **Draft PR** for review.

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
4. **Delivery & Alerts:** Commits without force when an open PR comes from a work branch in the same repository and the branch still points to the failing revision. The branches `main`, `master`, and `develop` always require a Draft Pull Request, as do the default branch and branches protected on GitHub. Issues and direct branch pushes also use a draft. Fork PRs and stale revisions are left for manual review. Optional notifications go through Telegram or a webhook.

---

## Quick Start

### 1. Requirements

- Linux (`amd64` or `arm64`) with Docker & Docker Compose
- Sandbox tools: `sudo apt-get install -y bubblewrap nftables rootlesskit slirp4netns uidmap`
- Host CLI for your AI provider (`codex` and/or `agy`) authenticated on the host

### 2. Setup & Configuration

Run the automated setup script to create `.env` and validate host tools:

```bash
./scripts/setup.sh
```

Edit `.env` with your GitHub token and repository allowlist:

```env
HEAL_AGENT_GITHUB_TOKEN=ghp_your_token
HEAL_AGENT_REPOS=my-org/*
```

*(See `.env.example` for all optional notification, model, and workflow settings).*


### 3. Start Heal-Agent

```bash
# 1. Start the host repair bridge (runs AI in sandbox)
heal-agent bridge codex,agy /run/heal-agent/agent.sock &

# 2. Start the webhook server and worker container
docker compose -f compose.yaml -f compose.agent.yaml up -d
```

*(For automated remote deployment, set `VPS_HOST` in `.env` and run `./scripts/deploy.sh`)*.

### 4. Configure GitHub Webhook

In your GitHub repository, organization, or GitHub App:

- **Payload URL:** `https://your-domain/heal-agent/webhooks/github` (or port `8089`)
- **Content type:** `application/json`
- **Secret:** The generated secret in `HEAL_AGENT_WEBHOOK_SECRET`
- **Events:** Select **Let me select individual events** and check:
  - **Workflow runs** (for automatic CI/CD test failure repair)
  - **Issues** (opened, labeled)
- **Active:** Ensure the checkbox is checked

---

## How to Use

* **Auto-Heal on CI Failure:** Simply work on your PR or push to your branch. If a test workflow fails, Heal-Agent automatically downloads the failure log, reproduces the issue in the sandbox, runs project tests, and publishes the fix according to the branch rules above. Heal-Agent ignores its own repair commits and branches when processing CI failures.
* **Manual Issue Repair:** Open an issue describing a bug or task and add the label `heal-agent`. Heal-Agent will investigate and submit a Draft Pull Request ready for review.
