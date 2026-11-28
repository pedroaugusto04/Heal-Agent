#!/usr/bin/env bash
set -euo pipefail

# ==============================================================================
# Heal-Agent — Local Environment Setup Script
# ==============================================================================

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

echo "⚡ Setting up Heal-Agent environment..."

# 1. Create .env from .env.example if missing
if [ ! -f .env ]; then
  echo "📄 Creating .env from .env.example..."
  cp .env.example .env
else
  echo "✔ Existing .env found."
fi

# 2. Ensure HEAL_AGENT_WEBHOOK_SECRET is populated with a secure 32-byte (64 hex characters) key
CURRENT_SECRET=$(grep -E '^HEAL_AGENT_WEBHOOK_SECRET=' .env | cut -d '=' -f2- || true)

if [ -z "$CURRENT_SECRET" ] || [ "$CURRENT_SECRET" = "your_webhook_hmac_secret" ]; then
  echo "🔑 Generating a new 32-byte hex HEAL_AGENT_WEBHOOK_SECRET..."
  if command -v openssl >/dev/null 2>&1; then
    NEW_SECRET=$(openssl rand -hex 32)
  elif command -v python3 >/dev/null 2>&1; then
    NEW_SECRET=$(python3 -c "import secrets; print(secrets.token_hex(32))")
  else
    NEW_SECRET=$(head -c 32 /dev/urandom | xxd -p -c 32)
  fi

  if grep -q '^HEAL_AGENT_WEBHOOK_SECRET=' .env; then
    sed -i "s|^HEAL_AGENT_WEBHOOK_SECRET=.*|HEAL_AGENT_WEBHOOK_SECRET=${NEW_SECRET}|" .env
  else
    echo "HEAL_AGENT_WEBHOOK_SECRET=${NEW_SECRET}" >> .env
  fi
  echo "✔ HEAL_AGENT_WEBHOOK_SECRET generated and saved to .env."
else
  echo "✔ Valid HEAL_AGENT_WEBHOOK_SECRET already present."
fi

# 3. Check for Docker
echo ""
echo "🔍 Checking host requirements..."
if command -v docker >/dev/null 2>&1; then
  echo "✔ Docker is installed."
else
  echo "⚠️  Warning: Docker not found. Please install Docker Engine or Docker Desktop."
fi

# 4. Check for Sandbox Tools (Bubblewrap, RootlessKit, etc.)
MISSING_TOOLS=()
for tool in bwrap nft rootlesskit slirp4netns newuidmap; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    MISSING_TOOLS+=("$tool")
  fi
done

if [ ${#MISSING_TOOLS[@]} -eq 0 ]; then
  echo "✔ Sandbox tools installed (bubblewrap, nftables, rootlesskit, slirp4netns, uidmap)."
else
  echo "⚠️  Missing sandbox tools: ${MISSING_TOOLS[*]}"
  echo "   Install on Ubuntu/Debian with:"
  echo "   sudo apt-get update && sudo apt-get install -y bubblewrap nftables rootlesskit slirp4netns uidmap"
fi

# 5. Check for AI CLIs (Codex / AGY)
FOUND_AI=false
if command -v codex >/dev/null 2>&1; then
  echo "✔ OpenAI Codex CLI found."
  FOUND_AI=true
fi
if command -v agy >/dev/null 2>&1; then
  echo "✔ Google AGY (Gemini) CLI found."
  FOUND_AI=true
fi
if [ "$FOUND_AI" = false ]; then
  echo "⚠️  Neither 'codex' nor 'agy' CLI was found in PATH."
  echo "   Install and authenticate at least one AI provider on the host."
fi

# 6. Ensure socket directory exists
SOCKET_DIR="${HEAL_AGENT_SOCKET_DIR:-/run/heal-agent}"
if [ ! -d "$SOCKET_DIR" ]; then
  if sudo -n true 2>/dev/null; then
    sudo mkdir -p "$SOCKET_DIR"
    sudo chown "$(id -u):$(id -g)" "$SOCKET_DIR"
    sudo chmod 0700 "$SOCKET_DIR"
    echo "✔ Socket directory $SOCKET_DIR created (mode 0700)."
  else
    echo "ℹ Socket directory $SOCKET_DIR will be created on start (mode 0700)."
  fi
else
  echo "✔ Socket directory $SOCKET_DIR exists."
fi

echo ""
echo "========================================================================"
echo "✨ Setup complete!"
echo ""
echo "Next steps:"
echo " 1. Configure .env with your GitHub Token and Repositories:"
echo "    HEAL_AGENT_GITHUB_TOKEN=ghp_your_token"
echo "    HEAL_AGENT_REPOS=owner/*"
echo ""
echo " 2. Start Heal-Agent:"
echo "    # Start the host bridge (runs AI in sandbox)"
echo "    heal-agent bridge codex,agy /run/heal-agent/agent.sock &"
echo ""
echo "    # Start the webhook and worker container"
echo "    docker compose -f compose.yaml -f compose.agent.yaml up -d"
echo "========================================================================"
