#!/usr/bin/env bash
# End-to-end durability check: terminate both runtime processes while a detached
# Assembly is in flight, restart against the same project/storage, and retrieve
# the recovered result by its instance-scoped execution handle.
set -euo pipefail

XIRON_BIN="${1:?usage: durable-restart.sh <xiron-binary> <engine-binary>}"
XIRON_ENGINE_BIN="${2:?usage: durable-restart.sh <xiron-binary> <engine-binary>}"
PROJECT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
RUNTIME_LOG="$(mktemp)"
RESULT_FILE="$(mktemp)"
ERROR_FILE="$(mktemp)"
runtime_pid=""

# The CLI can daemonize Xiron Engine while the foreground CLI process exits. Match
# only the unique temporary binary paths created by the validation script so
# both foreground and reparented processes are cleaned up without touching
# unrelated Xiron runtimes on the host.
kill_binary_processes() {
  local binary="$1"
  local pid command
  while read -r pid command; do
    case "$command" in
      "$binary"*)
        kill -9 "$pid" 2>/dev/null || true
        ;;
    esac
  done < <(ps -eo pid=,args=)
}

cleanup() {
  if [[ -n "$runtime_pid" ]]; then
    kill "$runtime_pid" 2>/dev/null || true
    wait "$runtime_pid" 2>/dev/null || true
  fi
  kill_binary_processes "$XIRON_ENGINE_BIN"
  kill_binary_processes "$XIRON_BIN"
  rm -f "$RUNTIME_LOG" "$RESULT_FILE" "$ERROR_FILE"
}
trap cleanup EXIT

start_runtime() {
  XIRON_EXECUTION_DURABILITY=durable "$XIRON_BIN" --engine-path "$XIRON_ENGINE_BIN" >>"$RUNTIME_LOG" 2>&1 &
  runtime_pid=$!

  for attempt in $(seq 1 30); do
    if ! kill -0 "$runtime_pid" 2>/dev/null; then
      cat "$RUNTIME_LOG" >&2
      echo "durable Xiron runtime exited during startup" >&2
      return 1
    fi

    if grep -q "Xiron project runtime started" "$RUNTIME_LOG"; then
      return 0
    fi
    sleep 1
  done

  cat "$RUNTIME_LOG" >&2
  echo "durable Xiron/Xiron Engine runtime did not become ready" >&2
  return 1
}

cd "$PROJECT_ROOT"
start_runtime

if ! handle="$("$XIRON_BIN" run sdk-durable-work --detach --json --params '{"jobId":"job-durable-ci","nullableLabel":null}' 2>"$ERROR_FILE")"; then
  cat "$ERROR_FILE" >&2
  cat "$RUNTIME_LOG" >&2
  exit 1
fi
execution_id="$(jq -r '.execution_id // empty' <<<"$handle")"
instance_id="$(jq -r '.instance_id // empty' <<<"$handle")"
if [[ -z "$execution_id" || -z "$instance_id" ]]; then
  printf '%s\n' "$handle" >&2
  echo "detached run did not return an execution and instance ID" >&2
  exit 1
fi

# The Assembly's command runs for 25 seconds. Allow it to enter the capability
# before killing both processes, leaving enough work to recover after restart.
sleep 3
kill -9 "$runtime_pid" 2>/dev/null || true
wait "$runtime_pid" 2>/dev/null || true
kill_binary_processes "$XIRON_ENGINE_BIN"
kill_binary_processes "$XIRON_BIN"
runtime_pid=""

start_runtime

for attempt in $(seq 1 90); do
  if "$XIRON_BIN" result "$instance_id" "$execution_id" --json >"$RESULT_FILE" 2>"$ERROR_FILE"; then
    break
  fi
  sleep 1
done

if ! jq -e '.result.output == "recovered-once" and .result.success == true and .result.exitCode == 0' "$RESULT_FILE" >/dev/null 2>&1; then
  echo "durable execution did not recover to the expected terminal result" >&2
  cat "$ERROR_FILE" >&2
  cat "$RESULT_FILE" >&2
  cat "$RUNTIME_LOG" >&2
  exit 1
fi

echo "durable restart recovery passed for execution $execution_id in instance $instance_id"
jq . "$RESULT_FILE"
