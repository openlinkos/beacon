#!/bin/sh
# Runs Claude Code for the alert Beacon called about: contrib/oncall/claude-code.sh and its instructions, with a terminal
# besides (shell.py), so that the work on the machine is one session with a shell and not one for each command.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
contrib=$here/../../../contrib/oncall
SHELL_DIR=$(mktemp -d) SHELL_WHILE=$$
export SHELL_DIR SHELL_WHILE
trap 'rm -rf "$SHELL_DIR"' EXIT INT TERM
cat >"$SHELL_DIR/payload.json"
ln -s "$here/shell.py" "$SHELL_DIR/shell"
{
	cat "$contrib/prompt.md"
	cat "$here/house.txt"
	printf '\n## This alert\n\nEvent: %s\nAlert id: %s\nRun: %s\nService: %s\nTitle: %s\n\n```json\n' "$BEACON_EVENT" "$BEACON_ALERT_ID" "$BEACON_RUN" "${BEACON_ALERT_SERVICE-}" "${BEACON_ALERT_TITLE-}"
	cat "$SHELL_DIR/payload.json"
	printf '\n```\n'
} >"$SHELL_DIR/prompt.md"
cat >"$SHELL_DIR/mcp.json" <<END
{"mcpServers": {"beacon": {"type": "http", "url": "$BEACON_MCP_URL", "headers": {"Authorization": "Bearer $(cat "$BEACON_TOKEN_FILE")", "X-Beacon-Run": "$BEACON_RUN"}}}}
END
cd "$SHELL_DIR"
PATH=$SHELL_DIR:$PATH
# no settings, memory or tools of whoever's computer this is: Beacon's tools and the one terminal
"${CLAUDE_BIN:-claude}" -p --output-format stream-json --verbose --setting-sources project \
	--mcp-config mcp.json --strict-mcp-config --tools Bash --allowedTools 'mcp__beacon__*' 'Bash(shell:*)' \
	--permission-mode dontAsk --max-turns 60 --no-session-persistence ${ONCALL_MODEL:+--model "$ONCALL_MODEL"} <prompt.md
