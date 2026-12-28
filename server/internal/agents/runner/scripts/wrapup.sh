#!/bin/bash
# Runs a bounded wrap-up turn after a time or cost limit so the agent can write
# a handoff into the ticket description via Still MCP without touching main logs.
cd "$STILL_DIR" || exit 1
echo $$ >wrapup.pid.tmp && mv wrapup.pid.tmp wrapup.pid
finish() {
    cd "$STILL_DIR" && echo "$1" >wrapup.status.tmp && mv wrapup.status.tmp wrapup.status
    exit 0
}
json_str() {
    local s="$1"
    s="${s//\\/\\\\}"
    s="${s//\"/\\\"}"
    printf '"%s"' "$s"
}
key=$(printenv "$KEY_NAME")
[ -n "$key" ] || finish no-key
if [ "${TOOL:-}" = pi ]; then
    export PI_CODING_AGENT_DIR="$STILL_DIR/pi-agent" PI_OFFLINE=1
    if [ -d "$STILL_DIR/tool/bin" ]; then
        export PATH="$STILL_DIR/tool/bin:$PATH"
    fi
    mkdir -p pi-agent pi-sessions
    if [ -n "${PI_MODELS:-}" ]; then
        printf '%s\n' "$PI_MODELS" >pi-agent/models.json || finish no-tool
    fi
    pi_base=(--mode json --provider "$PROVIDER" --model "$MODEL" --session-dir "$STILL_DIR/pi-sessions" --no-approve --no-extensions)
    if [ -n "${STILL_MCP_URL:-}" ] && [ -n "${STILL_MCP_TOKEN:-}" ]; then
        export STILL_MCP_TOKEN
        (umask 077; printf '{"mcpServers":{"still":{"type":"http","url":%s,"headers":{"Authorization":"Bearer ${STILL_MCP_TOKEN}"},"exposure":"direct"}}}\n' \
            "$(json_str "$STILL_MCP_URL")" >"$STILL_DIR/pi-agent/mcp.json") || finish no-tool
        pi_base+=(-e builtin:mcp)
    fi
    cd repo || finish no-repo
    # shellcheck disable=SC2016
    filter='
const fs = require("node:fs");
const cut = (value, limit) => typeof value === "string" ? value.slice(0, limit) : undefined;
const usage = (u) => u && { input: u.input, output: u.output, cacheRead: u.cacheRead, cacheWrite: u.cacheWrite, cost: { total: u.cost?.total } };
const short = (value) => typeof value === "string" ? cut(value, 2000) : typeof value === "object" ? undefined : value;
const keep = {
  session: (e) => ({ version: e.version, id: cut(e.id, 100) }),
  agent_settled: (e) => ({ aborted: e.aborted }),
  compaction_end: (e) => ({ aborted: e.aborted, result: e.result && { usage: usage(e.result.usage) } }),
  tool_execution_start: (e) => ({
    toolName: cut(e.toolName, 200),
    args: Object.fromEntries(Object.entries(Object(e.args)).slice(0, 20).map(([key, value]) => [cut(key, 100), short(value)])),
  }),
  message_end: ({ message: m }) => {
    if (m?.role !== "assistant") return;
    let text = "";
    for (const block of Array.isArray(m.content) ? m.content : []) {
      if (block?.type !== "text" || typeof block.text !== "string" || text.length >= 65536) continue;
      text += block.text.slice(0, 65536 - text.length);
    }
    const content = text ? [{ type: "text", text }] : [];
    return { message: { role: m.role, content, usage: usage(m.usage), stopReason: cut(m.stopReason, 100), errorMessage: cut(m.errorMessage, 4000) } };
  },
};
const write = (line) => {
  let e, out;
  try { e = JSON.parse(line); } catch { return; }
  if (e && Object.hasOwn(keep, e.type)) out = keep[e.type](e);
  if (out) fs.writeSync(1, JSON.stringify({ type: e.type, ...out }) + "\n");
};
let parts = [], size = 0, state = "new";
const add = (part) => {
  if (state === "noise") return;
  parts.push(part);
  size += part.length;
  if (state === "new" && size >= 100) {
    const type = /^\{"type":"(\w+)"/.exec(Buffer.concat(parts).toString("latin1", 0, 100))?.[1];
    state = type && !Object.hasOwn(keep, type) ? "noise" : "kept";
    if (state === "noise") parts = [];
  }
};
const end = () => {
  if (parts.length) write(Buffer.concat(parts).toString());
  parts = []; size = 0; state = "new";
};
process.stdin.on("data", (data) => {
  let from = 0;
  for (let to; (to = data.indexOf(10, from)) >= 0; from = to + 1) { add(data.subarray(from, to)); end(); }
  add(data.subarray(from));
}).on("end", end);
'
    run_pi_wrapup() {
        sh -c 'echo "$$" >../wrapup.tool.pid; exec "$@"' sh timeout -k 15 "${WRAPUP_SECONDS}s" \
            pi "$@" <../wrapup.md 2>>../wrapup.stderr.log | node -e "$filter" >../wrapup.log.jsonl 2>>../wrapup.stderr.log
        return "${PIPESTATUS[0]}"
    }
    SECONDS=0
    if [ -n "$(ls -A "$STILL_DIR/pi-sessions" 2>/dev/null)" ]; then
        run_pi_wrapup "${pi_base[@]}" --continue
        code=$?
        if [ "$code" -ne 0 ] && [ "$code" -ne 124 ] && [ "$code" -ne 137 ] && [ ! -s ../wrapup.log.jsonl ]; then
            run_pi_wrapup "${pi_base[@]}"
            code=$?
        fi
    else
        run_pi_wrapup "${pi_base[@]}"
        code=$?
    fi
else
    command -v claude >/dev/null || finish no-tool
    export ANTHROPIC_API_KEY="$key" DISABLE_AUTOUPDATER=1 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1
    claude_base=(-p --model "$MODEL" --output-format stream-json --verbose --max-budget-usd "$WRAPUP_USD" --max-turns 6 --permission-mode bypassPermissions)
    if [ -n "${STILL_MCP_URL:-}" ] && [ -n "${STILL_MCP_TOKEN:-}" ]; then
        (umask 077; printf '{"mcpServers":{"still":{"type":"http","url":%s,"headers":{"Authorization":%s}}}}\n' \
            "$(json_str "$STILL_MCP_URL")" "$(json_str "Bearer $STILL_MCP_TOKEN")" >"$STILL_DIR/mcp.json") || finish no-tool
        claude_base+=(--mcp-config "$STILL_DIR/mcp.json" --strict-mcp-config)
    fi
    cd repo || finish no-repo
    run_claude_wrapup() {
        sh -c 'echo "$$" >../wrapup.tool.pid; exec "$@"' sh timeout -k 15 "${WRAPUP_SECONDS}s" \
            claude "$@" <../wrapup.md >../wrapup.log.jsonl 2>>../wrapup.stderr.log
        return $?
    }
    SECONDS=0
    if [ -n "${CLAUDE_SESSION_ID:-}" ]; then
        run_claude_wrapup "${claude_base[@]}" --resume "$CLAUDE_SESSION_ID"
        code=$?
    else
        run_claude_wrapup "${claude_base[@]}" --continue
        code=$?
    fi
    if [ "$code" -ne 0 ] && [ "$code" -ne 124 ] && [ "$code" -ne 137 ] && [ ! -s ../wrapup.log.jsonl ]; then
        run_claude_wrapup "${claude_base[@]}"
        code=$?
    fi
fi
if [ "$code" -eq 137 ] && [ "$SECONDS" -ge "$WRAPUP_SECONDS" ]; then
    code=124
fi
finish "$code"
