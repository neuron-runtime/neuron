#!/usr/bin/env bash
set -euo pipefail

: "${GITHUB_SSH_PRIVATE_KEY:?GITHUB_SSH_PRIVATE_KEY must be supplied by the trusted sandbox orchestrator}"

command -v ssh-agent >/dev/null
command -v ssh-add >/dev/null
command -v git >/dev/null

install -d -m 700 "$HOME/.ssh"
agent_socket="/tmp/github-agent-$(id -u).sock"
key_file="$(mktemp /dev/shm/github-ssh-key.XXXXXX)"
chmod 600 "$key_file"
trap 'rm -f "$key_file"' EXIT

# Never persist the private key in the sandbox filesystem or its snapshots.
printf '%s\n' "$GITHUB_SSH_PRIVATE_KEY" > "$key_file"

# Reuse a live per-session agent; otherwise start one on a predictable socket.
set +e
SSH_AUTH_SOCK="$agent_socket" ssh-add -l >/dev/null 2>&1
agent_check=$?
set -e
if [ ! -S "$agent_socket" ] || [ "$agent_check" -eq 2 ]; then
  rm -f "$agent_socket"
  ssh-agent -a "$agent_socket" >/dev/null
fi

SSH_AUTH_SOCK="$agent_socket" ssh-add -D >/dev/null 2>&1 || true
SSH_AUTH_SOCK="$agent_socket" ssh-add -t 8h "$key_file" >/dev/null

# TOFU on first contact: reject changed host keys after the first connection.
git config --global core.sshCommand "ssh -o IdentityAgent=$agent_socket -o StrictHostKeyChecking=accept-new"
git config --global url."ssh://git@github.com/".insteadOf "https://github.com/"

printf '%s\n' "GitHub SSH agent is ready for this sandbox session."
printf '%s\n' "The private key was loaded into ssh-agent and the temporary key file was removed."
