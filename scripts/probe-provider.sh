#!/usr/bin/env bash
# probe-provider.sh - call one provider CLI the way RunFoundry does (read-only
# sandbox, JSON stream) with a tiny prompt, and print the final event raw.
# Use it when a step fails with a vague provider error: it shows what the CLI
# itself reports (quota, sign-in, model, decode errors).
#
#   scripts/probe-provider.sh claude|codex|antigravity [prompt] [model]
#
# It runs in a fresh temp folder, so it never touches a run folder.
# PROBE_TIMEOUT sets the limit in seconds (default 120).
set -euo pipefail

provider=${1:-}
prompt=${2:-"Reply with the single word ok"}
model=${3:-}
limit=${PROBE_TIMEOUT:-120}

dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cd "$dir"

# perl's alarm works on macOS, which has no timeout(1).
# fd 3 is the real stderr: the CLIs' own stderr is filtered with their output.
exec 3>&2
run() {
  local status=0
  perl -e 'alarm shift; exec @ARGV' "$limit" "$@" || status=$?
  [[ $status -eq 142 ]] && echo "probe: $provider gave no answer within ${limit}s" >&3
  [[ $status -eq 0 || $status -eq 142 ]] || echo "probe: $provider exited with status $status" >&3
  return 0
}

case $provider in
claude)
  args=(-p --output-format stream-json --verbose --strict-mcp-config --tools "")
  [[ -n $model ]] && args+=(--model "$model")
  printf '%s' "$prompt" | run claude "${args[@]}" 2>&1 | grep -v '"subtype":"init"' | grep -E '"type":"result"|rror' | tail -3 || true
  ;;
codex)
  args=(exec --json --ignore-user-config --sandbox read-only --skip-git-repo-check)
  [[ -n $model ]] && args+=(-m "$model")
  printf '%s' "$prompt" | run codex "${args[@]}" - 2>&1 | grep -E 'agent_message|turn\.|"error"|rror' | tail -3 || true
  ;;
antigravity | agy)
  args=(--input-format stream-json --output-format stream-json --sandbox)
  [[ -n $model ]] && args+=(--model "$model")
  jq -cn --arg p "$prompt" '{event: "user", message: {content: $p}}' | run agy "${args[@]}" 2>&1 |
    grep -E '"event":"result"|rror' | tail -3 || true
  ;;
*)
  sed -n '2,/^set -euo/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'
  exit 2
  ;;
esac
