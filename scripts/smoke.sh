#!/usr/bin/env bash
# DeepWrite HTTP smoke test — bash + curl + node (no jq required).
#
# Exercises the full MVP path against a running API:
#   health/ready/meta -> OTP login (dev_code) -> document create/update ->
#   AI compose (SSE) -> knowledge base note ingest + poll ready -> retrieve ->
#   AI chat (SSE, RAG citations) -> conversation history -> runs/usage/overview/
#   audit -> logout (cookies cleared, session revoked).
#
# Usage:
#   scripts/smoke.sh                     # API at http://127.0.0.1:8080
#   API_URL=http://localhost:3000 scripts/smoke.sh      # through the web edge
#   API_URL=http://host:8080 scripts/smoke.sh
#   make smoke
#
# The API base is API_URL + /api/v1 (or API_URL itself if it already ends in
# /api/v1); /healthz and /readyz are resolved against the origin.
#
# Requires OTP_DEV_MODE=true (the API logs / returns `dev_code`); the default
# development config (.env.example) has it. If dev_code is absent the run fails
# with a hint — for a production-like API read the code from mail instead.
#
# Environment:
#   API_URL             default http://127.0.0.1:8080
#   SMOKE_HTTP_TIMEOUT  per-request timeout seconds (default 30)
#   SMOKE_SSE_TIMEOUT   SSE timeout seconds (default 120)
#   SMOKE_POLL_TIMEOUT  ingest poll deadline seconds (default 40)
#   SMOKE_POLL_INTERVAL ingest poll interval seconds (default 0.4)
#   SMOKE_KEEP=1        keep the work dir (cookies, SSE bodies, JSON) on success
#   SMOKE_TMP_DIR       parent for the work dir (default .cache/qa)
#
# Output: one PASS/FAIL line per assertion, a summary, and a non-zero exit code
# if anything failed. On failure the work dir is kept and its path is printed.
# Every run uses a fresh unique email so it is safe against memory or postgres
# stores and repeated runs (OTP is rate-limited per email).
set -u
set -o pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
API_URL="${API_URL:-http://127.0.0.1:8080}"
API_URL="${API_URL%/}"
if [[ "$API_URL" == */api/v1 ]]; then
  API_ORIGIN="${API_URL%/api/v1}"
  BASE="$API_URL"
else
  API_ORIGIN="$API_URL"
  BASE="$API_URL/api/v1"
fi
HTTP_TIMEOUT="${SMOKE_HTTP_TIMEOUT:-30}"
SSE_TIMEOUT="${SMOKE_SSE_TIMEOUT:-120}"
POLL_TIMEOUT="${SMOKE_POLL_TIMEOUT:-40}"
POLL_INTERVAL="${SMOKE_POLL_INTERVAL:-0.4}"
SMOKE_TMP_DIR="${SMOKE_TMP_DIR:-$ROOT/.cache/qa}"
SMOKE_KEEP="${SMOKE_KEEP:-0}"

PASSES=0
FAILS=0
HTTP_STATUS=""
RESP=""
CURL_RC=0

usage() {
  cat <<'EOF'
DeepWrite HTTP smoke test (bash + curl + node).

Usage:
  scripts/smoke.sh [--help]

Environment:
  API_URL             API origin or API base (default http://127.0.0.1:8080)
  SMOKE_HTTP_TIMEOUT  per-request timeout seconds (default 30)
  SMOKE_SSE_TIMEOUT   SSE timeout seconds (default 120)
  SMOKE_POLL_TIMEOUT  ingest poll deadline seconds (default 40)
  SMOKE_POLL_INTERVAL ingest poll interval seconds (default 0.4)
  SMOKE_KEEP=1        keep the work dir (cookies, SSE bodies, JSON) even on success
  SMOKE_TMP_DIR       parent for the work dir (default .cache/qa)

The target API must have OTP_DEV_MODE=true (development config) so that
POST /auth/otp/request returns data.dev_code. Each run uses a new unique email.
Exit code: 0 all checks passed, 1 any check failed, 2 bad invocation/environment.
EOF
}

case "${1:-}" in
  -h|--help) usage; exit 0 ;;
  "") ;;
  *) usage >&2; echo "smoke: unknown argument: $1" >&2; exit 2 ;;
esac

for tool in curl node mktemp; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "smoke: required tool '$tool' not found in PATH" >&2
    exit 2
  fi
done

mkdir -p "$SMOKE_TMP_DIR" || { echo "smoke: cannot create $SMOKE_TMP_DIR" >&2; exit 2; }
WORK="$(mktemp -d "$SMOKE_TMP_DIR/smoke.XXXXXX")" || { echo "smoke: mktemp failed under $SMOKE_TMP_DIR" >&2; exit 2; }
COOKIES="$WORK/cookies.txt"
RESP="$WORK/resp.json"

# --- tiny node helper (JSON get/len + SSE summary) written into the work dir ---
cat > "$WORK/tool.mjs" <<'NODE'
// Subcommands:
//   get <file> <dot.path>   print scalar (or compact JSON for objects/arrays); empty if missing
//   len <file> <dot.path>   array length, else 0
//   sse <file>              validate/parse an SSE body, print KEY=value summary lines
import fs from "node:fs";
const [cmd, file, pathArg] = process.argv.slice(2);
const walk = (v, p) => {
  for (const k of p.split(".")) {
    if (v == null) return undefined;
    v = v[k];
  }
  return v;
};
if (cmd === "get" || cmd === "len") {
  let v;
  try {
    v = walk(JSON.parse(fs.readFileSync(file, "utf8")), pathArg);
  } catch (e) {
    console.error("invalid JSON: " + e.message);
    process.exit(2);
  }
  if (cmd === "len") {
    process.stdout.write(String(Array.isArray(v) ? v.length : 0));
    process.exit(0);
  }
  if (v === undefined) process.exit(0);
  if (v === null) process.stdout.write("null");
  else if (typeof v === "object") process.stdout.write(JSON.stringify(v));
  else process.stdout.write(String(v));
  process.exit(0);
}
if (cmd === "sse") {
  const text = fs.readFileSync(file, "utf8");
  const events = [];
  let ev = "message";
  let data = [];
  const flush = () => {
    if (!data.length) return;
    const raw = data.join("\n");
    let j;
    try {
      j = JSON.parse(raw);
    } catch {
      console.error(`invalid SSE JSON for event '${ev}': ${raw.slice(0, 160)}`);
      process.exit(2);
    }
    events.push({ event: ev, data: j });
    data = [];
  };
  for (const line of text.split(/\r?\n/)) {
    if (line === "") { flush(); ev = "message"; continue; }
    if (line.startsWith(":")) continue; // comment / heartbeat
    if (line.startsWith("event:")) { ev = line.slice(6).trim(); continue; }
    if (line.startsWith("data:")) { data.push(line.slice(5).replace(/^ /, "")); continue; }
  }
  flush();
  const meta = events.find((e) => e.event === "meta");
  const done = events.find((e) => e.event === "done");
  const err = events.find((e) => e.event === "error");
  const deltas = events.filter((e) => e.event === "delta");
  const deltaChars = deltas.reduce((n, e) => n + String((e.data && e.data.text) || "").length, 0);
  const citations =
    (meta && Array.isArray(meta.data.citations) && meta.data.citations) ||
    (done && Array.isArray(done.data.citations) && done.data.citations) ||
    [];
  const sourceIds = [...new Set(citations.map((c) => (c && c.source_id) || "").filter(Boolean))];
  const convId = (meta && meta.data.conversation_id) || (done && done.data.conversation_id) || "";
  const runId = (done && done.data.run_id) || (meta && meta.data.run_id) || "";
  const usage = (done && done.data.usage) || {};
  const vals = {
    SSE_EVENTS: events.map((e) => e.event).join(","),
    SSE_META: meta ? 1 : 0,
    SSE_DELTA_COUNT: deltas.length,
    SSE_DELTA_CHARS: deltaChars,
    SSE_DONE: done ? 1 : 0,
    SSE_ERROR: err ? 1 : 0,
    SSE_RUN_ID: runId,
    SSE_CONVERSATION_ID: convId,
    SSE_CITATIONS: citations.length,
    SSE_CITATION_SOURCE_IDS: sourceIds.join(","),
    SSE_TOTAL_TOKENS: usage.total_tokens || 0,
    SSE_PROMPT_TOKENS: usage.prompt_tokens || 0,
    SSE_COMPLETION_TOKENS: usage.completion_tokens || 0,
    SSE_LATENCY_MS: (done && done.data.latency_ms) || 0,
    SSE_PROVIDER: (meta && meta.data.provider) || "",
    SSE_MODEL: (meta && meta.data.model) || "",
    SSE_ERROR_CODE: (err && err.data && err.data.error && err.data.error.code) || "",
  };
  for (const [k, v] of Object.entries(vals)) {
    process.stdout.write(k + "=" + String(v).replace(/[\r\n]+/g, " ") + "\n");
  }
  process.exit(0);
}
console.error("tool.mjs: unknown subcommand " + cmd);
process.exit(2);
NODE

jget() { node "$WORK/tool.mjs" get "$1" "$2" 2>/dev/null || true; }
jlen() { node "$WORK/tool.mjs" len "$1" "$2" 2>/dev/null || true; }

pass() { PASSES=$((PASSES + 1)); printf '  PASS  %s\n' "$*"; }
fail() { FAILS=$((FAILS + 1)); printf '  FAIL  %s\n' "$*"; }
note() { printf '        %s\n' "$*"; }
step() { printf '\n== %s ==\n' "$*"; }

finish() {
  local code="${1:-0}"
  if [ "$FAILS" -gt 0 ] && [ "$code" -eq 0 ]; then code=1; fi
  printf '\n===== SMOKE %s: %d passed, %d failed =====\n' "$([ "$code" -eq 0 ] && echo PASS || echo FAIL)" "$PASSES" "$FAILS"
  if [ "$code" -ne 0 ] || [ "$SMOKE_KEEP" = "1" ]; then
    printf 'Artifacts kept at: %s\n' "$WORK"
  else
    rm -rf "$WORK"
  fi
  exit "$code"
}

dump_error() {
  local code msg
  code="$(jget "$RESP" error.code)"
  msg="$(jget "$RESP" error.message)"
  if [ -n "$code" ] || [ -n "$msg" ]; then
    note "api error: ${code:-?} ${msg:-}"
  else
    note "body: $(tr '\n' ' ' < "$RESP" 2>/dev/null | head -c 240)"
  fi
}

# req METHOD PATH [payload_file] -> sets HTTP_STATUS, writes body to $RESP
req() {
  local method="$1" path="$2" payload="${3-}"
  local -a args=(-sS -m "$HTTP_TIMEOUT" -X "$method" -b "$COOKIES" -c "$COOKIES" \
    -D "$WORK/last.headers" -o "$RESP" -w '%{http_code}' -H 'Accept: application/json')
  if [ -n "$payload" ]; then
    args+=(-H 'Content-Type: application/json' --data-binary "@$payload")
  fi
  local out
  out="$(curl "${args[@]}" "$BASE$path" 2>"$WORK/curl.err")" || true
  HTTP_STATUS="${out:-000}"
  if [ -s "$WORK/curl.err" ]; then
    note "curl: $(tr '\n' ' ' < "$WORK/curl.err" | head -c 300)"
  fi
}

# sse_req PATH PAYLOAD -> sets HTTP_STATUS, writes headers to sse.headers, body to sse.body
sse_req() {
  local path="$1" payload="$2"
  local out
  out="$(curl -sS -N -m "$SSE_TIMEOUT" -X POST -b "$COOKIES" -c "$COOKIES" \
    -H 'Content-Type: application/json' -H 'Accept: text/event-stream' \
    --data-binary "@$payload" -D "$WORK/sse.headers" -o "$WORK/sse.body" \
    -w '%{http_code}' "$BASE$path" 2>"$WORK/curl.err")" || true
  HTTP_STATUS="${out:-000}"
  if [ -s "$WORK/curl.err" ]; then
    note "curl: $(tr '\n' ' ' < "$WORK/curl.err" | head -c 300)"
  fi
}

# parse_sse FILE -> sets SSE_* variables; returns 1 if the body is not valid SSE
parse_sse() {
  SSE_EVENTS=""; SSE_META=0; SSE_DELTA_COUNT=0; SSE_DELTA_CHARS=0; SSE_DONE=0; SSE_ERROR=0
  SSE_RUN_ID=""; SSE_CONVERSATION_ID=""; SSE_CITATIONS=0; SSE_CITATION_SOURCE_IDS=""
  SSE_TOTAL_TOKENS=0; SSE_PROMPT_TOKENS=0; SSE_COMPLETION_TOKENS=0; SSE_LATENCY_MS=0
  SSE_PROVIDER=""; SSE_MODEL=""; SSE_ERROR_CODE=""
  local out
  if ! out="$(node "$WORK/tool.mjs" sse "$1" 2>"$WORK/sse.err")"; then
    note "SSE parse error: $(tr '\n' ' ' < "$WORK/sse.err" | head -c 300)"
    return 1
  fi
  eval "$out"
  return 0
}

# check_stream PREFIX -> validates the parsed stream; PREFIX is e.g. "compose"/"chat"
check_stream() {
  local label="$1"
  if [ "$SSE_ERROR" = "1" ]; then
    fail "$label stream contained an error event (code=${SSE_ERROR_CODE:-?})"
    return 1
  fi
  if [ "$SSE_META" = "1" ] && [ "$SSE_DONE" = "1" ] && [ "$SSE_DELTA_COUNT" -ge 1 ] && [ "$SSE_DELTA_CHARS" -gt 0 ]; then
    pass "$label SSE: meta + $SSE_DELTA_COUNT delta(s) ($SSE_DELTA_CHARS chars) + done; run=${SSE_RUN_ID:-?} tokens=${SSE_TOTAL_TOKENS} latency=${SSE_LATENCY_MS}ms"
    return 0
  fi
  fail "$label SSE incomplete: meta=$SSE_META deltas=$SSE_DELTA_COUNT chars=$SSE_DELTA_CHARS done=$SSE_DONE (events: ${SSE_EVENTS:-none})"
  return 1
}

STAMP="$(date -u +%Y%m%d-%H%M%S)"
EMAIL="smoke.qa.$(date -u +%s).$RANDOM@example.com"
printf 'DeepWrite smoke test\n'
printf '  API:      %s\n' "$API_URL"
printf '  API base: %s\n' "$BASE"
printf '  email:    %s\n' "$EMAIL"
printf '  start:    %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"

# ============================================================================
step "1. Health, readiness and meta"
# ============================================================================
health_code="$(curl -sS -m 8 -o "$WORK/health.body" -D "$WORK/health.headers" -w '%{http_code}' "$API_ORIGIN/healthz" 2>"$WORK/health.err")" || true
health_code="${health_code:-000}"
if [ "$health_code" = "000" ]; then
  fail "API not reachable at $API_ORIGIN/healthz"
  note "$(tr '\n' ' ' < "$WORK/health.err" | head -c 200)"
  note "Start it with: make dev-api   (or: cd apps/api && go run ./cmd/api), then re-run scripts/smoke.sh"
  note "Different host/port? API_URL=http://host:port scripts/smoke.sh"
  finish 1
fi
health_html=0
if grep -qiE '<html|<!doctype' "$WORK/health.body" 2>/dev/null; then health_html=1; fi
if [ "$health_code" = "200" ]; then
  pass "GET /healthz → 200"
elif [ "$health_html" = "1" ]; then
  note "/healthz is not proxied by this edge (HTTP $health_code HTML); API liveness is validated via /api/v1/meta below"
else
  fail "GET /healthz → $health_code (expected 200)"
  note "body: $(tr '\n' ' ' < "$WORK/health.body" | head -c 200)"
fi
health_status="$(jget "$WORK/health.body" status)"
health_plain="$(tr -d '[:space:]' < "$WORK/health.body" 2>/dev/null || true)"
if [ "$health_status" = "ok" ]; then
  pass "healthz status=ok (version=$(jget "$WORK/health.body" version))"
elif [ "$health_plain" = "ok" ]; then
  pass "healthz=ok via edge (web health endpoint)"
elif [ "$health_html" = "1" ]; then
  note "/healthz served as HTML by the edge (no API proxy for /healthz in dev); skipping the liveness body check"
else
  fail "unexpected /healthz body: $(tr '\n' ' ' < "$WORK/health.body" | head -c 160)"
fi

ready_code="$(curl -sS -m 8 -o "$WORK/ready.body" -w '%{http_code}' "$API_ORIGIN/readyz" 2>/dev/null)" || true
ready_code="${ready_code:-000}"
ready_status="$(jget "$WORK/ready.body" status 2>/dev/null || true)"
if [ "$ready_code" = "200" ] && [ "$ready_status" = "ready" ]; then
  pass "GET /readyz → ready (store=$(jget "$WORK/ready.body" checks.store), cache=$(jget "$WORK/ready.body" checks.cache))"
elif [ "$ready_code" = "503" ]; then
  fail "GET /readyz → 503 not ready: $(tr '\n' ' ' < "$WORK/ready.body" | head -c 200)"
elif grep -qiE '<html|<!doctype' "$WORK/ready.body" 2>/dev/null; then
  # Dev proxy (Nuxt only proxies /api) or an edge that does not forward /readyz:
  # the SPA shell is returned. API liveness is covered by /api/v1/meta below.
  note "/readyz is not proxied by this edge (HTTP $ready_code HTML); skipping the readiness assertion"
elif [ "$ready_code" = "200" ]; then
  fail "GET /readyz → 200 with unexpected body: $(tr '\n' ' ' < "$WORK/ready.body" | head -c 160)"
else
  fail "GET /readyz → $ready_code (expected 200)"
fi

req GET /meta
if [ "$HTTP_STATUS" = "200" ]; then
  if [ -n "$(jget "$RESP" data.name)" ]; then
    pass "GET /api/v1/meta → 200 (name=$(jget "$RESP" data.name), env=$(jget "$RESP" data.environment), demo_mode=$(jget "$RESP" data.demo_mode), llm=$(jget "$RESP" data.providers.llm), embed=$(jget "$RESP" data.providers.embed), search=$(jget "$RESP" data.providers.search))"
  else
    fail "GET /api/v1/meta → 200 but data.name missing"
    dump_error
  fi
else
  fail "GET /api/v1/meta → $HTTP_STATUS (expected 200)"
  dump_error
fi

# ============================================================================
step "2. OTP login (dev_code)"
# ============================================================================
cat > "$WORK/p.json" <<EOF
{"email":"$EMAIL"}
EOF
req POST /auth/otp/request "$WORK/p.json"
if [ "$HTTP_STATUS" != "200" ]; then
  fail "POST /auth/otp/request → $HTTP_STATUS (expected 200)"
  dump_error
  if [ "$HTTP_STATUS" = "429" ]; then
    note "OTP send is rate-limited (1/60s per email, 5/hour per email, 30/hour per IP); wait and retry."
  fi
  finish 1
fi
DEV_CODE="$(jget "$RESP" data.dev_code)"
if [ -z "$DEV_CODE" ]; then
  fail "POST /auth/otp/request → 200 but no data.dev_code"
  note "This smoke test needs OTP_DEV_MODE=true (development config). The target API appears to be running with OTP_DEV_MODE=false or APP_ENV=production."
  note "Either start the API with .env.example values (OTP_DEV_MODE=true) or read the code from mail/Mailpit and run the manual flow."
  finish 1
fi
if [[ "$DEV_CODE" =~ ^[0-9]{6}$ ]]; then
  pass "POST /auth/otp/request → 200, dev_code delivered (6 digits)"
else
  fail "dev_code is not 6 digits: '$DEV_CODE'"
fi

cat > "$WORK/p.json" <<EOF
{"email":"$EMAIL","code":"$DEV_CODE","name":"QA 冒烟测试"}
EOF
req POST /auth/otp/verify "$WORK/p.json"
if [ "$HTTP_STATUS" != "200" ]; then
  fail "POST /auth/otp/verify → $HTTP_STATUS (expected 200)"
  dump_error
  finish 1
fi
USER_ID="$(jget "$RESP" data.user.id)"
SPACE_ID="$(jget "$RESP" data.active_space_id)"
SPACE_NAME="$(jget "$RESP" data.spaces.0.name)"
SPACE_COUNT="$(jlen "$RESP" data.spaces)"
if [ -n "$USER_ID" ] && [ -n "$SPACE_ID" ] && [ "$SPACE_COUNT" -ge 1 ]; then
  pass "POST /auth/otp/verify → 200 (user=$USER_ID, active_space=$SPACE_ID, spaces=$SPACE_COUNT)"
else
  fail "auth payload incomplete: user='$USER_ID' active_space='$SPACE_ID' spaces=$SPACE_COUNT"
  dump_error
  finish 1
fi
if grep -q 'dw_access' "$COOKIES" 2>/dev/null && grep -q 'dw_refresh' "$COOKIES" 2>/dev/null; then
  pass "cookies set: dw_access + dw_refresh (HttpOnly jar)"
else
  fail "expected dw_access and dw_refresh cookies after verify"
  note "cookie jar: $(grep -oE 'dw_[a-z]+' "$COOKIES" 2>/dev/null | sort -u | tr '\n' ' ')"
  finish 1
fi

req GET /auth/me
if [ "$HTTP_STATUS" = "200" ] && [ "$(jget "$RESP" data.user.id)" = "$USER_ID" ]; then
  pass "GET /auth/me → 200 with the same user (name=$(jget "$RESP" data.user.name))"
else
  fail "GET /auth/me → $HTTP_STATUS or user mismatch"
  dump_error
fi

# ============================================================================
step "3. Document create / update / version"
# ============================================================================
cat > "$WORK/p.json" <<EOF
{"title":"QA 冒烟测试文档 $STAMP","content_md":"# 研究问题\n\n本研究关注间隔重复与写作反馈对学术写作质量的影响。"}
EOF
req POST /documents "$WORK/p.json"
DOC_ID="$(jget "$RESP" data.id)"
if [ "$HTTP_STATUS" = "201" ] && [ -n "$DOC_ID" ]; then
  pass "POST /documents → 201 (id=$DOC_ID, version=$(jget "$RESP" data.version), word_count=$(jget "$RESP" data.word_count))"
else
  fail "POST /documents → $HTTP_STATUS (expected 201 with data.id)"
  dump_error
  finish 1
fi

cat > "$WORK/p.json" <<EOF
{"content_md":"# 研究问题\n\n本研究关注间隔重复与写作反馈对学术写作质量的影响。\n\n## 方法\n\n共 128 名本科生参与实验，研究周期为 12 周。"}
EOF
req PATCH "/documents/$DOC_ID" "$WORK/p.json"
DOC_VERSION="$(jget "$RESP" data.version)"
if [ "$HTTP_STATUS" = "200" ] && [ "$DOC_VERSION" = "2" ]; then
  pass "PATCH /documents/$DOC_ID → 200, version incremented 1 → 2 (word_count=$(jget "$RESP" data.word_count))"
else
  fail "PATCH /documents/$DOC_ID → $HTTP_STATUS, version=$DOC_VERSION (expected 200, version 2)"
  dump_error
fi

req GET "/documents/$DOC_ID"
if [ "$HTTP_STATUS" = "200" ] && printf '%s' "$(jget "$RESP" data.content_md)" | grep -q '128'; then
  pass "GET /documents/$DOC_ID → 200, updated content persisted"
else
  fail "GET /documents/$DOC_ID → $HTTP_STATUS or content missing"
  dump_error
fi

req GET "/documents/$DOC_ID/versions"
if [ "$HTTP_STATUS" = "200" ] && [ "$(jlen "$RESP" data.items)" -ge 2 ]; then
  pass "GET /documents/$DOC_ID/versions → 200, $(jlen "$RESP" data.items) snapshots"
else
  fail "GET /documents/$DOC_ID/versions → $HTTP_STATUS, items=$(jlen "$RESP" data.items) (expected ≥2)"
fi

# ============================================================================
step "4. AI compose (SSE)"
# ============================================================================
cat > "$WORK/p.json" <<EOF
{"action":"continue","instruction":"请围绕研究问题续写研究背景。","text":"","context_before":"# 研究问题\n\n本研究关注间隔重复与写作反馈对学术写作质量的影响。","document_id":"$DOC_ID","max_tokens":128}
EOF
sse_req /ai/compose "$WORK/p.json"
if [ "$HTTP_STATUS" = "200" ] && grep -qi '^content-type: *text/event-stream' "$WORK/sse.headers" 2>/dev/null; then
  pass "POST /ai/compose → 200 text/event-stream"
  if parse_sse "$WORK/sse.body"; then
    check_stream "compose"
    if [ -n "$SSE_RUN_ID" ]; then
      pass "compose meta/done carry run_id=$SSE_RUN_ID (provider=$SSE_PROVIDER model=$SSE_MODEL)"
    else
      fail "compose stream has no run_id"
    fi
    if [ "$SSE_TOTAL_TOKENS" -gt 0 ]; then
      pass "compose usage reported: prompt=$SSE_PROMPT_TOKENS completion=$SSE_COMPLETION_TOKENS total=$SSE_TOTAL_TOKENS"
    else
      fail "compose done.usage.total_tokens is 0/missing"
    fi
  else
    fail "compose SSE body could not be parsed"
    note "body: $(tr '\n' ' ' < "$WORK/sse.body" | head -c 300)"
  fi
else
  fail "POST /ai/compose → $HTTP_STATUS (expected 200 text/event-stream)"
  if grep -qi 'text/event-stream' "$WORK/sse.headers" 2>/dev/null; then
    note "headers say text/event-stream; parsing body"
    parse_sse "$WORK/sse.body" && check_stream "compose"
  else
    note "body: $(tr '\n' ' ' < "$WORK/sse.body" | head -c 320)"
  fi
fi

# ============================================================================
step "5. Knowledge base: note ingest + poll ready"
# ============================================================================
cat > "$WORK/p.json" <<EOF
{"name":"QA 冒烟知识库 $STAMP","description":"smoke test knowledge base"}
EOF
req POST /knowledge-bases "$WORK/p.json"
KB_ID="$(jget "$RESP" data.id)"
if [ "$HTTP_STATUS" = "201" ] && [ -n "$KB_ID" ]; then
  pass "POST /knowledge-bases → 201 (id=$KB_ID)"
else
  fail "POST /knowledge-bases → $HTTP_STATUS (expected 201 with data.id)"
  dump_error
  finish 1
fi

cat > "$WORK/p.json" <<EOF
{"title":"QA 笔记 · 研究方法","content":"本研究采用混合研究方法，共招募 128 名本科生参与实验。主要结论是：间隔重复与写作反馈相结合能显著提升学术写作质量。研究周期为 12 周。样本量为 128 人。"}
EOF
req POST "/knowledge-bases/$KB_ID/sources/text" "$WORK/p.json"
SOURCE_ID="$(jget "$RESP" data.id)"
if [ "$HTTP_STATUS" = "202" ] && [ -n "$SOURCE_ID" ]; then
  pass "POST /knowledge-bases/$KB_ID/sources/text → 202 (source=$SOURCE_ID, status=$(jget "$RESP" data.status))"
else
  fail "POST .../sources/text → $HTTP_STATUS (expected 202 with data.id)"
  dump_error
  finish 1
fi

START_TS="$(date -u +%s)"
SOURCE_STATUS=""
SOURCE_CHUNKS=0
SOURCE_ERROR=""
while :; do
  req GET "/knowledge-bases/$KB_ID/sources/$SOURCE_ID"
  SOURCE_STATUS="$(jget "$RESP" data.status)"
  SOURCE_CHUNKS="$(jget "$RESP" data.chunk_count)"
  SOURCE_ERROR="$(jget "$RESP" data.error)"
  if [ "$SOURCE_STATUS" = "ready" ] || [ "$SOURCE_STATUS" = "failed" ]; then break; fi
  if [ "$(( $(date -u +%s) - START_TS ))" -ge "$POLL_TIMEOUT" ]; then break; fi
  sleep "$POLL_INTERVAL"
done
ELAPSED="$(( $(date -u +%s) - START_TS ))"
if [ "$SOURCE_STATUS" = "ready" ]; then
  if [ "${SOURCE_CHUNKS:-0}" -ge 1 ]; then
    pass "source ingested → ready in ${ELAPSED}s (chunks=$SOURCE_CHUNKS)"
  else
    fail "source is ready but chunk_count=${SOURCE_CHUNKS:-0} (expected ≥1)"
  fi
elif [ "$SOURCE_STATUS" = "failed" ]; then
  fail "source ingestion failed: ${SOURCE_ERROR:-unknown error}"
else
  fail "source not ready after ${POLL_TIMEOUT}s (last status=${SOURCE_STATUS:-unknown}, chunk_count=${SOURCE_CHUNKS:-0})"
  note "check the API log for the ingest worker; retry with a larger SMOKE_POLL_TIMEOUT"
fi

# ============================================================================
step "6. Retrieval"
# ============================================================================
cat > "$WORK/p.json" <<'EOF'
{"query":"本研究的样本量是多少？主要结论是什么？","top_k":3}
EOF
req POST "/knowledge-bases/$KB_ID/retrieve" "$WORK/p.json"
CHUNK_COUNT="$(jlen "$RESP" data.chunks)"
CHUNKS_JSON="$(jget "$RESP" data.chunks)"
if [ "$HTTP_STATUS" = "200" ] && [ "$CHUNK_COUNT" -ge 1 ]; then
  pass "POST /knowledge-bases/$KB_ID/retrieve → 200, $CHUNK_COUNT chunk(s), latency_ms=$(jget "$RESP" data.latency_ms), cache_hit=$(jget "$RESP" data.cache_hit)"
  if printf '%s' "$CHUNKS_JSON" | grep -q "$SOURCE_ID"; then
    pass "retrieved chunks reference the ingested source $SOURCE_ID"
  else
    fail "retrieved chunks do not reference source $SOURCE_ID"
  fi
  TOP_SCORE="$(jget "$RESP" data.chunks.0.score)"
  if [ -n "$TOP_SCORE" ]; then
    pass "top chunk score=$TOP_SCORE (source_title=$(jget "$RESP" data.chunks.0.source_title))"
  else
    fail "top chunk has no score"
  fi
else
  fail "POST .../retrieve → $HTTP_STATUS, chunks=$CHUNK_COUNT (expected 200 with chunks ≥1)"
  dump_error
fi

# ============================================================================
step "7. AI chat (SSE) + RAG citations + conversation history"
# ============================================================================
cat > "$WORK/p.json" <<EOF
{"conversation_id":null,"message":"请根据知识库回答：本研究的样本量是多少？主要结论是什么？","kb_ids":["$KB_ID"],"use_search":false}
EOF
sse_req /ai/chat "$WORK/p.json"
CONV_ID=""
if [ "$HTTP_STATUS" = "200" ] && grep -qi '^content-type: *text/event-stream' "$WORK/sse.headers" 2>/dev/null; then
  pass "POST /ai/chat → 200 text/event-stream"
  if parse_sse "$WORK/sse.body"; then
    check_stream "chat"
    CONV_ID="$SSE_CONVERSATION_ID"
    if [ "$SSE_CITATIONS" -ge 1 ]; then
      pass "chat citations: $SSE_CITATIONS (source_ids=${SSE_CITATION_SOURCE_IDS:-none})"
      case ",$SSE_CITATION_SOURCE_IDS," in
        *",$SOURCE_ID,"*) pass "chat citations include the ingested source $SOURCE_ID" ;;
        *) fail "chat citations do not include source $SOURCE_ID (got: ${SSE_CITATION_SOURCE_IDS:-none})" ;;
      esac
    else
      fail "chat returned 0 citations for a RAG chat over a ready KB"
    fi
    if [ -n "$CONV_ID" ]; then
      pass "chat created conversation_id=$CONV_ID (run=$SSE_RUN_ID)"
    else
      fail "chat meta has no conversation_id"
    fi
  else
    fail "chat SSE body could not be parsed"
    note "body: $(tr '\n' ' ' < "$WORK/sse.body" | head -c 300)"
  fi
else
  fail "POST /ai/chat → $HTTP_STATUS (expected 200 text/event-stream)"
  if grep -qi 'text/event-stream' "$WORK/sse.headers" 2>/dev/null; then
    parse_sse "$WORK/sse.body" && check_stream "chat"
    CONV_ID="$SSE_CONVERSATION_ID"
  else
    note "body: $(tr '\n' ' ' < "$WORK/sse.body" | head -c 320)"
  fi
fi

if [ -n "$CONV_ID" ]; then
  req GET "/conversations/$CONV_ID"
  MSG_COUNT="$(jlen "$RESP" data.messages)"
  if [ "$HTTP_STATUS" = "200" ] && [ "$MSG_COUNT" -ge 2 ]; then
    pass "GET /conversations/$CONV_ID → 200, $MSG_COUNT persisted message(s)"
    if [ "$(jget "$RESP" data.messages.1.role)" = "assistant" ]; then
      pass "assistant message persisted (chars=$(printf '%s' "$(jget "$RESP" data.messages.1.content)" | wc -c | tr -d ' '), citations=$(jlen "$RESP" data.messages.1.citations))"
    else
      note "message order: roles=$(jget "$RESP" data.messages.0.role),$(jget "$RESP" data.messages.1.role); skipping assistant-order assertion"
    fi
  else
    fail "GET /conversations/$CONV_ID → $HTTP_STATUS, messages=$MSG_COUNT (expected 200 with ≥2 messages)"
    dump_error
  fi
fi

# ============================================================================
step "8. Runs, usage, overview, audit"
# ============================================================================
req GET "/runs?limit=50"
RUNS_JSON="$(jget "$RESP" data.items)"
RUN_COUNT="$(jlen "$RESP" data.items)"
if [ "$HTTP_STATUS" = "200" ] && [ "$RUN_COUNT" -ge 1 ]; then
  pass "GET /runs → 200, $RUN_COUNT run(s)"
  for kind in compose chat; do
    if printf '%s' "$RUNS_JSON" | grep -q "\"kind\":\"$kind\""; then
      pass "runs include kind=$kind"
    else
      fail "runs do not include kind=$kind"
    fi
  done
else
  fail "GET /runs → $HTTP_STATUS, items=$RUN_COUNT (expected 200 with runs)"
  dump_error
fi

req GET /usage/summary
USED_TOKENS="$(jget "$RESP" data.plan.used_tokens)"
if [ "$HTTP_STATUS" = "200" ] && [ -n "$USED_TOKENS" ] && [ "$USED_TOKENS" -gt 0 ] 2>/dev/null; then
  pass "GET /usage/summary → 200, plan.used_tokens=$USED_TOKENS (remaining=$(jget "$RESP" data.plan.remaining_tokens)), daily=$(jlen "$RESP" data.daily) day(s)"
else
  fail "GET /usage/summary → $HTTP_STATUS, plan.used_tokens=${USED_TOKENS:-missing} (expected 200 and >0 after AI calls)"
  dump_error
fi

req GET /overview
OV_DOCS="$(jget "$RESP" data.stats.documents)"
OV_KBS="$(jget "$RESP" data.stats.knowledge_bases)"
if [ "$HTTP_STATUS" = "200" ] && [ "${OV_DOCS:-0}" -ge 1 ] && [ "${OV_KBS:-0}" -ge 1 ]; then
  pass "GET /overview → 200, stats.documents=$OV_DOCS, stats.knowledge_bases=$OV_KBS, stats.month_tokens=$(jget "$RESP" data.stats.month_tokens), provider.llm=$(jget "$RESP" data.provider.llm), demo_mode=$(jget "$RESP" data.provider.demo_mode)"
  if printf '%s' "$(jget "$RESP" data.recent_documents)" | grep -q "$DOC_ID"; then
    pass "overview.recent_documents includes the created document"
  else
    fail "overview.recent_documents does not include document $DOC_ID"
  fi
else
  fail "GET /overview → $HTTP_STATUS, stats.documents=${OV_DOCS:-?}, stats.knowledge_bases=${OV_KBS:-?}"
  dump_error
fi

req GET "/audit-logs?limit=50"
AUDIT_JSON="$(jget "$RESP" data.items)"
AUDIT_COUNT="$(jlen "$RESP" data.items)"
if [ "$HTTP_STATUS" = "200" ] && [ "$AUDIT_COUNT" -ge 1 ]; then
  pass "GET /audit-logs → 200, $AUDIT_COUNT event(s)"
  for action in auth.login document.create ai.compose kb.create source.create ai.chat; do
    if printf '%s' "$AUDIT_JSON" | grep -q "\"action\":\"$action\""; then
      pass "audit includes action=$action"
    else
      fail "audit missing action=$action"
    fi
  done
else
  fail "GET /audit-logs → $HTTP_STATUS, items=$AUDIT_COUNT (expected 200 with events)"
  dump_error
fi

# ============================================================================
step "9. Logout clears cookies and revokes the session"
# ============================================================================
# Capture the tokens before logout so revocation can be checked directly.
cp "$COOKIES" "$WORK/cookies.before" 2>/dev/null || true
OLD_REFRESH="$(awk -F'\t' '$6=="dw_refresh"{print $7}' "$WORK/cookies.before" 2>/dev/null | head -1)"
OLD_ACCESS="$(awk -F'\t' '$6=="dw_access"{print $7}' "$WORK/cookies.before" 2>/dev/null | head -1)"
if [ -n "$OLD_REFRESH" ] && [ -n "$OLD_ACCESS" ]; then
  pass "captured session cookies before logout (dw_access + dw_refresh)"
else
  fail "could not capture auth cookies before logout (access=${OLD_ACCESS:+yes} refresh=${OLD_REFRESH:+yes})"
fi

req POST /auth/logout
if [ "$HTTP_STATUS" = "200" ] && [ "$(jget "$RESP" data.ok)" = "true" ]; then
  pass "POST /auth/logout → 200 {ok:true}"
else
  fail "POST /auth/logout → $HTTP_STATUS (expected 200 with data.ok=true)"
  dump_error
fi

# Inspect the actual Set-Cookie headers rather than curl's cookie jar: curl 7.88
# does not drop an HttpOnly root-path cookie on Max-Age=0 (reproduced with a
# minimal server), while browsers do. The wire contract is what matters.
clear_access=0
clear_refresh=0
if grep -qiE '^set-cookie: *dw_access=;.*max-age=0' "$WORK/last.headers" 2>/dev/null; then clear_access=1; fi
if grep -qiE '^set-cookie: *dw_refresh=;.*max-age=0' "$WORK/last.headers" 2>/dev/null; then clear_refresh=1; fi
CLEARED=""
[ "$clear_access" = "1" ] && CLEARED="$CLEARED dw_access"
[ "$clear_refresh" = "1" ] && CLEARED="$CLEARED dw_refresh"
if [ "$clear_access" = "1" ] && [ "$clear_refresh" = "1" ]; then
  pass "logout sets expired Set-Cookie headers for both dw_access and dw_refresh (Max-Age=0)"
else
  fail "logout did not clear both cookies via Set-Cookie (cleared:${CLEARED:- none})"
  note "set-cookie lines: $(grep -i '^set-cookie' "$WORK/last.headers" 2>/dev/null | tr '\n' ' ' | head -c 300)"
fi

# The server-side refresh session must be revoked: replay the old refresh token.
if [ -n "$OLD_REFRESH" ]; then
  rc="$(curl -sS -m "$HTTP_TIMEOUT" -X POST -H "Cookie: dw_refresh=$OLD_REFRESH" \
    -o "$WORK/refresh-after.json" -w '%{http_code}' "$BASE/auth/refresh" 2>/dev/null)" || true
  if [ "${rc:-000}" = "401" ]; then
    pass "old dw_refresh token rejected after logout → 401 (refresh session revoked)"
  else
    fail "old dw_refresh token after logout → ${rc:-000} (expected 401)"
    note "body: $(tr '\n' ' ' < "$WORK/refresh-after.json" 2>/dev/null | head -c 200)"
  fi
fi

# A browser that dropped its cookies is unauthenticated.
rc="$(curl -sS -m "$HTTP_TIMEOUT" -o "$WORK/me-after.json" -w '%{http_code}' "$BASE/auth/me" 2>/dev/null)" || true
if [ "${rc:-000}" = "401" ]; then
  pass "GET /auth/me with no cookies after logout → 401"
else
  fail "GET /auth/me with no cookies after logout → ${rc:-000} (expected 401)"
  note "body: $(tr '\n' ' ' < "$WORK/me-after.json" 2>/dev/null | head -c 200)"
fi

# The access JWT must be bound to its session: even a client that kept the old
# dw_access cookie (curl's jar does) must be rejected once the session is revoked.
if [ -n "$OLD_ACCESS" ]; then
  rc="$(curl -sS -m "$HTTP_TIMEOUT" -o "$WORK/me-oldaccess.json" -w '%{http_code}' \
    -H "Cookie: dw_access=$OLD_ACCESS" "$BASE/auth/me" 2>/dev/null)" || true
  if [ "${rc:-000}" = "401" ]; then
    pass "old dw_access token rejected after logout → 401 (access token bound to the revoked session)"
  else
    fail "old dw_access token after logout → ${rc:-000} (expected 401: access JWT must be invalidated with its session)"
    note "body: $(tr '\n' ' ' < "$WORK/me-oldaccess.json" 2>/dev/null | head -c 200)"
  fi
fi

# ============================================================================
printf '\nCreated: user=%s space=%s doc=%s kb=%s source=%s conversation=%s\n' \
  "${USER_ID:-?}" "${SPACE_ID:-?}" "${DOC_ID:-?}" "${KB_ID:-?}" "${SOURCE_ID:-?}" "${CONV_ID:-?}"
finish
