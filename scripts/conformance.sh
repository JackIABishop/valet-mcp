#!/usr/bin/env bash
#
# Drives a built valet binary with the official MCP Inspector CLI, over both
# transports, against a fresh demo database. The Inspector uses the reference
# TypeScript SDK, which validates structuredContent against each tool's
# output schema, so a passing run means a real client accepts what Valet says.
#
# Usage: scripts/conformance.sh [path/to/valet]

set -euo pipefail

valet=$(realpath "${1:-./valet}")
work=$(mktemp -d)
trap 'kill "${http_pid:-}" 2>/dev/null || true; rm -rf "$work"' EXIT

inspector=(npx -y @modelcontextprotocol/inspector@2.19.0 --cli)
token=$(openssl rand -hex 32)
port=${PORT:-18080}

"$valet" demo --db "$work/demo.db" 2>/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }

echo "stdio: tools/list"
tools=$("${inspector[@]}" "$valet" --db "$work/demo.db" --method tools/list 2>/dev/null)
count=$(jq '.tools | length' <<<"$tools")
[ "$count" -eq 10 ] || fail "expected 10 tools, got $count"
jq -e '[.tools[] | select(.annotations.readOnlyHint == null)] | length == 0' <<<"$tools" >/dev/null \
  || fail "every tool needs annotations"

for tool in get_style_brief get_wardrobe get_rotation_state get_outfit_history; do
  echo "stdio: tools/call $tool"
  result=$("${inspector[@]}" "$valet" --db "$work/demo.db" --method tools/call --tool-name "$tool" 2>/dev/null)
  jq -e '.isError == false' <<<"$result" >/dev/null || fail "$tool returned an error: $result"
done

echo "stdio: tools/call get_changeover_plan with an argument"
result=$("${inspector[@]}" "$valet" --db "$work/demo.db" --method tools/call \
  --tool-name get_changeover_plan --tool-arg season=winter 2>/dev/null)
jq -e '.isError == false' <<<"$result" >/dev/null || fail "get_changeover_plan: $result"

VALET_TOKEN=$token "$valet" --db "$work/demo.db" --http "127.0.0.1:$port" 2>/dev/null &
http_pid=$!
for _ in $(seq 50); do curl -fs "http://127.0.0.1:$port/healthz" >/dev/null && break; sleep 0.1; done

echo "http: bearer token"
"${inspector[@]}" "http://127.0.0.1:$port/mcp" --transport http \
  --header "Authorization: Bearer $token" --method tools/list 2>/dev/null \
  | jq -e '.tools | length == 10' >/dev/null || fail "bearer token over HTTP"

echo "http: token in path"
"${inspector[@]}" "http://127.0.0.1:$port/mcp/$token" --transport http \
  --method tools/call --tool-name get_wardrobe 2>/dev/null \
  | jq -e '.isError == false' >/dev/null || fail "path token over HTTP"

echo "http: wrong token is a 404"
status=$(curl -s -o /dev/null -w '%{http_code}' -X POST "http://127.0.0.1:$port/mcp" \
  -H "Authorization: Bearer wrong" -d '{}')
[ "$status" = 404 ] || fail "wrong token returned $status"

echo "conformance: ok"
