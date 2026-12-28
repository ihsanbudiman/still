#!/bin/bash
# Runs the agent and leaves its log and exit code for Still to read.
cd "$STILL_DIR" || exit 1
echo $$ >pid.tmp && mv pid.tmp pid
finish() {
    cd "$STILL_DIR" && echo "$1" >status.tmp && mv status.tmp status
    exit 0
}
json_str() {
    local s="$1"
    s="${s//\\/\\\\}"
    s="${s//\"/\\\"}"
    printf '"%s"' "$s"
}
# KEY_NAME is the variable with a placeholder: the real key is only added on the
# way to the provider. On InstaBox it is named after the key, and a new machine
# may get it a moment late, which only a new login shell sees.
key=$(printenv "$KEY_NAME")
if [ -z "$key" ] && [ "$KEY_WAIT" -gt 0 ]; then
    sleep 1
    KEY_WAIT=$((KEY_WAIT - 1)) exec bash -l "$STILL_DIR/run.sh"
fi
[ -n "$key" ] || finish no-key
# pi_ready tells whether the pi in PATH is the one that Still knows.
pi_ready() {
    [ "$(timeout -k 10 60s pi --version </dev/null 2>/dev/null)" = "${PI_PACKAGE##*@}" ]
}
if [ "${TOOL:-}" = pi ]; then
    # Its own settings folder, so nothing else on the machine changes the run.
    export PI_CODING_AGENT_DIR="$STILL_DIR/pi-agent" PI_OFFLINE=1
    if [ -d "$STILL_DIR/tool/bin" ]; then
        export PATH="$STILL_DIR/tool/bin:$PATH"
    fi
    mkdir -p pi-agent pi-sessions && printf '%s\n' "$PI_MODELS" >pi-agent/models.json || finish no-tool
    if [ "${RETRY_FRESH:-}" = 1 ]; then
        rm -rf "$STILL_DIR/pi-sessions"/*
    fi
    pi_args=(--mode json --provider "$PROVIDER" --model "$MODEL" --session-dir "$STILL_DIR/pi-sessions" --no-approve --no-extensions)
    if [ -n "${STILL_MCP_URL:-}" ] && [ -n "${STILL_MCP_TOKEN:-}" ]; then
        export STILL_MCP_TOKEN
        (umask 077; printf '{"mcpServers":{"still":{"type":"http","url":%s,"headers":{"Authorization":"Bearer ${STILL_MCP_TOKEN}"},"exposure":"direct"}}}\n' \
            "$(json_str "$STILL_MCP_URL")" >"$STILL_DIR/pi-agent/mcp.json") || finish no-tool
        pi_args+=(-e builtin:mcp)
    fi
    # From here and not from the repository, whose .npmrc could name another
    # registry. The own prefix needs no root.
    if ! pi_ready; then
        timeout -k 10 300s npm install -g --prefix "$STILL_DIR/tool" --ignore-scripts --no-audit --no-fund \
            "$PI_PACKAGE" </dev/null >stderr.log 2>&1 || finish no-tool
        export PATH="$STILL_DIR/tool/bin:$PATH"
        pi_ready || finish no-tool
    fi
    cd repo || finish no-repo
    # Pi repeats every answer and command output several times, piece by piece.
    # Only what Still reads goes into the log, which it fetches as a whole, and long
    # texts are cut: Still skips a line of more than 512 KiB, and with it the cost.
    # Pi itself needs Node, so it is there.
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
// A line of noise can be very long, so it is dropped as soon as its type is known.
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
    run_pi() {
        local prompt_file="$1"
        shift
        # kill.sh needs the process ID of timeout.
        sh -c 'echo "$$" >../tool.pid; exec "$@"' sh timeout -k 30 "${MAX_SECONDS}s" \
            pi "$@" \
            <"$prompt_file" 2>>../stderr.log | node -e "$filter" >>../log.jsonl 2>>../stderr.log
        return "${PIPESTATUS[0]}"
    }
    SECONDS=0
    if [ "${RETRY_CONTINUE:-}" = 1 ] && [ -s ../retry_prompt.md ] && [ -n "$(ls -A "$STILL_DIR/pi-sessions" 2>/dev/null)" ]; then
        before_log=$(wc -c <../log.jsonl 2>/dev/null || echo 0)
        run_pi ../retry_prompt.md "${pi_args[@]}" --continue
        code=$?
        after_log=$(wc -c <../log.jsonl 2>/dev/null || echo 0)
        if [ "$code" -ne 0 ] && [ "$code" -ne 124 ] && [ "$code" -ne 137 ] && [ "$after_log" -le "$before_log" ]; then
            run_pi ../prompt.md "${pi_args[@]}"
            code=$?
        fi
    else
        run_pi ../prompt.md "${pi_args[@]}"
        code=$?
    fi
else
    command -v claude >/dev/null || finish no-tool
    export ANTHROPIC_API_KEY="$key" DISABLE_AUTOUPDATER=1 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1
    claude_args=(-p --model "$MODEL" --output-format stream-json --verbose --max-budget-usd "$MAX_USD" --permission-mode bypassPermissions)
    if [ -n "${STILL_MCP_URL:-}" ] && [ -n "${STILL_MCP_TOKEN:-}" ]; then
        (umask 077; printf '{"mcpServers":{"still":{"type":"http","url":%s,"headers":{"Authorization":%s}}}}\n' \
            "$(json_str "$STILL_MCP_URL")" "$(json_str "Bearer $STILL_MCP_TOKEN")" >"$STILL_DIR/mcp.json") || finish no-tool
        claude_args+=(--mcp-config "$STILL_DIR/mcp.json" --strict-mcp-config)
    fi
    cd repo || finish no-repo
    run_claude() {
        local prompt_file="$1"
        shift
        sh -c 'echo "$$" >../tool.pid; exec "$@"' sh timeout -k 30 "${MAX_SECONDS}s" \
            claude "$@" \
            <"$prompt_file" >>../log.jsonl 2>>../stderr.log
        return $?
    }
    # The limit also holds while Still is down.
    SECONDS=0
    if [ "${RETRY_CONTINUE:-}" = 1 ] && [ -n "${CLAUDE_RESUME_ID:-}" ] && [ -s ../retry_prompt.md ]; then
        before_log=$(wc -c <../log.jsonl 2>/dev/null || echo 0)
        run_claude ../retry_prompt.md "${claude_args[@]}" --resume "$CLAUDE_RESUME_ID"
        code=$?
        after_log=$(wc -c <../log.jsonl 2>/dev/null || echo 0)
        if [ "$code" -ne 0 ] && [ "$code" -ne 124 ] && [ "$code" -ne 137 ] && [ "$after_log" -le "$before_log" ]; then
            run_claude ../prompt.md "${claude_args[@]}"
            code=$?
        fi
    else
        run_claude ../prompt.md "${claude_args[@]}"
        code=$?
    fi
fi
# 137 means killed: by timeout when the agent ignored the limit, or before it by
# the system, which does that when memory runs out.
if [ "$code" -eq 137 ] && [ "$SECONDS" -ge "$MAX_SECONDS" ]; then
    code=124
fi
finish "$code"
