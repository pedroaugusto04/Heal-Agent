#!/usr/bin/env bash
set -euo pipefail

# ==============================================================================
# heal-agent Production Deployment Script
# 1. Runs local Go tests + go vet
# 2. Cross-compiles linux/arm64 binary locally (zero RAM spike on VPS)
# 3. Syncs source & compose files to App VPS
# 4. Installs/restarts heal-agent-bridge systemd service + Docker container
# 5. Configures Nginx reverse proxy on App VPS
# ==============================================================================

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

# Load deployment environment variables from .env if present
if [ -f "${ROOT_DIR}/.env" ]; then
  # shellcheck source=/dev/null
  set -a
  . "${ROOT_DIR}/.env"
  set +a
fi

VPS_HOST="${VPS_HOST:-}"
VPS_USER="${VPS_USER:-ubuntu}"
VPS_SSH_KEY="${VPS_SSH_KEY:-}"
APP_FRONT_PORT="${APP_FRONT_PORT:-8089}"
PUBLIC_WEBHOOK_URL="${PUBLIC_WEBHOOK_URL:-}"

REMOTE_DIR="${HEAL_AGENT_REMOTE_DIR:-heal-agent}"
SETUP_NGINX="${SETUP_NGINX:-true}"
SKIP_CHECKS="${SKIP_CHECKS:-false}"

cd "$ROOT_DIR"

log() {
  echo -e "\033[1;34m[DEPLOY]\033[0m $1"
}

success() {
  echo -e "\033[1;32m[SUCCESS]\033[0m $1"
}

error() {
  echo -e "\033[1;31m[ERROR]\033[0m $1" >&2
}

if [ -z "$VPS_HOST" ] || [ -z "$VPS_SSH_KEY" ]; then
  error "VPS_HOST and VPS_SSH_KEY must be set (in .env or via environment variables)."
  echo "See .env.example for deployment configuration options." >&2
  exit 1
fi

if [ ! -f "$VPS_SSH_KEY" ]; then
  error "App VPS SSH key not found at: $VPS_SSH_KEY"
  exit 1
fi

SSH_APP="ssh -i $VPS_SSH_KEY -o StrictHostKeyChecking=no -o ConnectTimeout=10 ${VPS_USER}@${VPS_HOST}"

log "Starting deployment of heal-agent to ${VPS_USER}@${VPS_HOST}..."

# 1. Verify SSH Connectivity to App VPS
log "Verifying SSH connection to App VPS (${VPS_HOST})..."
if ! $SSH_APP "echo connected" >/dev/null 2>&1; then
  error "Unable to connect to ${VPS_USER}@${VPS_HOST} with key ${VPS_SSH_KEY}."
  exit 1
fi
success "App VPS SSH connection established."

# 2. Local Quality Checks
if [ "$SKIP_CHECKS" = "true" ]; then
  log "Skipping local tests and vet (SKIP_CHECKS=true)..."
else
  log "Running go test -race ./... and go vet ./..."
  go test -race ./...
  go vet ./...
  success "All tests and static checks passed."
fi

# 3. Cross-compile binary for host systemd bridge (auto-detect architecture)
TARGET_ARCH="${TARGET_ARCH:-}"
if [ -z "$TARGET_ARCH" ]; then
  REMOTE_UNAME=$($SSH_APP "uname -m" 2>/dev/null || echo "aarch64")
  case "$REMOTE_UNAME" in
    x86_64|amd64) TARGET_ARCH="amd64" ;;
    aarch64|arm64) TARGET_ARCH="arm64" ;;
    *) TARGET_ARCH="arm64" ;;
  esac
fi

log "Cross-compiling heal-agent binary (linux/${TARGET_ARCH}) for host systemd bridge..."
BUILD_TMP="$(mktemp -d)"
trap 'rm -rf "$BUILD_TMP"' EXIT
CGO_ENABLED=0 GOOS=linux GOARCH="${TARGET_ARCH}" go build -trimpath -ldflags="-s -w" -o "${BUILD_TMP}/heal-agent" ./cmd/heal-agent
success "Compiled linux/${TARGET_ARCH} binary."

# 4. Sync project files and binary to App VPS
log "Syncing project files to ${VPS_USER}@${VPS_HOST}:~/${REMOTE_DIR}..."
$SSH_APP "mkdir -p ~/${REMOTE_DIR}"
chmod +x scripts/heal-agent-bridge-start.sh scripts/heal-agent-net-guard.sh

rsync -az --delete \
  --exclude '.git' \
  --exclude '.env' \
  --exclude '.env.*' \
  --include '.env.example' \
  -e "ssh -i $VPS_SSH_KEY -o StrictHostKeyChecking=no" \
  "$ROOT_DIR/" "${VPS_USER}@${VPS_HOST}:~/${REMOTE_DIR}/"

rsync -az \
  -e "ssh -i $VPS_SSH_KEY -o StrictHostKeyChecking=no" \
  "${BUILD_TMP}/heal-agent" "${VPS_USER}@${VPS_HOST}:/tmp/heal-agent.bin"

# 5. Install host binary, systemd bridge service, and start Docker container
log "Installing host bridge binary, systemd unit, and starting Docker container..."
$SSH_APP "set -euo pipefail
  sudo install -m 0755 /tmp/heal-agent.bin /usr/local/bin/heal-agent
  rm -f /tmp/heal-agent.bin
  chmod +x ~/${REMOTE_DIR}/scripts/heal-agent-bridge-start.sh
  chmod +x ~/${REMOTE_DIR}/scripts/heal-agent-net-guard.sh
  sudo install -m 0755 ~/${REMOTE_DIR}/scripts/heal-agent-net-guard.sh /usr/local/bin/heal-agent-net-guard.sh
  TARGET_USER="${VPS_USER:-ubuntu}"
  TARGET_HOME="$(getent passwd "$TARGET_USER" 2>/dev/null | cut -d: -f6 || true)"
  if [ -z "$TARGET_HOME" ]; then
    TARGET_HOME="/home/${TARGET_USER}"
  fi
  sed -e "s|^User=.*|User=${TARGET_USER}|" \
      -e "s|^Group=.*|Group=${TARGET_USER}|" \
      -e "s|^Environment=HOME=.*|Environment=HOME=${TARGET_HOME}|" \
      -e "s|^Environment=PATH=.*|Environment=PATH=${TARGET_HOME}/.local/bin:/usr/local/go/bin:/snap/bin:/usr/local/bin:/usr/bin:/bin|" \
      -e "s|^ExecStart=.*|ExecStart=${TARGET_HOME}/${REMOTE_DIR}/scripts/heal-agent-bridge-start.sh|" \
      ~/${REMOTE_DIR}/deploy/heal-agent-bridge.service | sudo tee /etc/systemd/system/heal-agent-bridge.service >/dev/null
  sudo systemctl daemon-reload
  sudo systemctl enable --now heal-agent-bridge.service
  sudo systemctl restart heal-agent-bridge.service

  cd ~/${REMOTE_DIR}
  if [ ! -f .env ]; then
    echo '[WARN] ~/heal-agent/.env does not exist yet on App VPS. Creating template from .env.example...'
    cp .env.example .env
    chmod 600 .env
  fi

  if grep -q '^HEAL_AGENT_WEBHOOK_SECRET=[^[:space:]]' .env && grep -q '^HEAL_AGENT_GITHUB_TOKEN=[^[:space:]]' .env; then
    sudo docker compose -f compose.yaml -f compose.agent.yaml up -d --build --remove-orphans
    sudo docker image prune -f
  else
    echo '[WARN] HEAL_AGENT_WEBHOOK_SECRET or HEAL_AGENT_GITHUB_TOKEN is empty in ~/heal-agent/.env.'
    echo '[WARN] Host bridge (heal-agent-bridge.service) is running; fill ~/heal-agent/.env and re-run to start the container.'
  fi
"
success "App VPS bridge service and repository synced."

# 6. Configure Nginx on App VPS
if [ "$SETUP_NGINX" = "true" ]; then
  log "Configuring Nginx on App VPS (${VPS_HOST}:${APP_FRONT_PORT} -> 127.0.0.1:18081)..."
  $SSH_APP "set -euo pipefail
    sudo cp ~/${REMOTE_DIR}/deploy/nginx/app-vps-heal-agent-front.conf /etc/nginx/sites-available/heal-agent-front
    sudo ln -sfn /etc/nginx/sites-available/heal-agent-front /etc/nginx/sites-enabled/heal-agent-front
    sudo nginx -t && sudo systemctl reload nginx
  "
  success "App VPS Nginx listening on port ${APP_FRONT_PORT}."
fi

# 7. Health Verification
log "Checking heal-agent bridge socket and container health on App VPS..."
$SSH_APP "sudo systemctl is-active heal-agent-bridge.service && ls -la /run/heal-agent/agent.sock"
HEALTH=$($SSH_APP "curl -sf http://127.0.0.1:18081/healthz || true")
if [ "$HEALTH" = "ok" ]; then
  success "Container healthcheck passed (http://127.0.0.1:18081/healthz -> ok)"
else
  log "Container healthcheck not responding yet (check ~/heal-agent/.env if first deploy)."
fi

echo ""
success "======================================================"
success "🚀 heal-agent deployment script finished!"
if [ -n "$PUBLIC_WEBHOOK_URL" ]; then
  success "Webhook URL: ${PUBLIC_WEBHOOK_URL}"
fi
success "======================================================"
