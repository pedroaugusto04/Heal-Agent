#!/bin/sh
set -eu

ENV_FILE="${HOME}/heal-agent/.env"

read_setting() {
    if [ ! -f "$ENV_FILE" ]; then
        return 0
    fi
    awk -v key="$1" '
        index($0, key "=") == 1 {
            value = substr($0, length(key) + 2)
            gsub(/^[[:space:]]+|[[:space:]]+$/, "", value)
            if (value ~ /^".*"$/ || value ~ /^\047.*\047$/) {
                value = substr(value, 2, length(value) - 2)
            }
            print value
        }
    ' "$ENV_FILE" | tail -n 1
}

clean_val() {
    printf '%s\n' "$1" | sed 's/[[:space:]]*#.*$//;s/[[:space:]]*$//'
}

providers=$(read_setting HEAL_AGENT_PROVIDERS)
if [ -z "$providers" ]; then
    providers=$(read_setting HEAL_AGENT_PROVIDER)
fi
providers=$(clean_val "$providers")
if [ -z "$providers" ]; then
    providers="codex,agy"
fi

for var in HEAL_AGENT_CODEX_MODEL HEAL_AGENT_CODEX_EFFORT \
           HEAL_AGENT_AGY_MODEL HEAL_AGENT_AGY_EFFORT \
           HEAL_AGENT_MODEL HEAL_AGENT_EFFORT CODEX_HOME; do
    val=$(clean_val "$(read_setting "$var")")
    if [ -n "$val" ]; then
        export "$var"="$val"
    fi
done

exec /usr/local/bin/heal-agent bridge "$providers" /run/heal-agent/agent.sock
