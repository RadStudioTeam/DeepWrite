# DeepWrite API Contract (v1)

> Status: MVP contract. Base path `/api/v1`, JSON UTF-8. Streaming endpoints use Server-Sent Events.
> Every endpoint below is implemented by `apps/api`; the browser talks to it through same-origin `/api` (Nuxt dev proxy or nginx).

## Conventions

**Response envelope**

```json
{ "data": { } }
```

Errors use a non-2xx status and the same envelope:

```json
{
  "error": {
    "code": "validation_error",
    "message": "请输入有效的邮箱地址",
    "details": { "field": "email" },
    "request_id": "req_..."
  }
}
```

Lists: `{"data":{"items":[...],"total":42,"limit":50,"offset":0}}`. `limit` defaults to 50, max 100. `offset` defaults to 0.

**Request id / trace id**: send `X-Request-ID` to supply one, otherwise the server generates `req_<uuid>`. It is echoed in the response header and in error bodies. AI runs also store it as `run.trace_id`.

**Auth cookies** (set by `/auth/otp/verify`, `/auth/refresh`, `/auth/switch-space`; cleared by `/auth/logout`):

- `dw_access`: JWT (HS256), 15 min, HttpOnly, SameSite=Lax, Path=/, Secure in production. Claims: `sub` (user id), `sid` (active space id), `role`, `email`, `jti` (session id). Every authenticated request loads that session and rejects the token if the session is revoked/expired or its active space no longer matches `sid`; logout, refresh rotation and switch-space therefore invalidate old access tokens immediately (not after the 15-minute TTL).
- `dw_refresh`: opaque rotating refresh token, 30 days, HttpOnly, SameSite=Lax, Path=/api/v1/auth, Secure in production. Stored hashed; every refresh rotates and revokes the old token.

The client never sees or stores tokens; browsers rely on cookies. Unsafe methods (POST/PATCH/PUT/DELETE) with an `Origin` header must come from an allowed origin. Non-browser clients without `Origin` are allowed.

**Roles**: `owner` > `admin` > `member` within a space. `space = tenant boundary`; every resource belongs to exactly one space.

**Time**: UTC ISO-8601 in responses. Date-only query params (`from`, `to`) are interpreted in the deployment timezone (default `Asia/Shanghai`) and are inclusive.

**Costs**: `cost_micros` is integer USD micro-units (1,000,000 = $1.00). Display as `$0.0000`.

**Validation limits (MVP)**: title 1–160 chars, KB name 1–80, description ≤ 500, instruction ≤ 2,000, compose text ≤ 12,000 chars, context ≤ 8,000 chars each, chat message ≤ 8,000, `kb_ids` ≤ 10, `top_k` 1–20 (default 6), `max_tokens` 64–2,000.

**Error codes**: `validation_error` (400), `unauthenticated` (401), `invalid_otp` / `otp_expired` / `otp_too_many_attempts` (400), `quota_exceeded` (402; also used when a plan resource limit is reached), `forbidden` (403), `not_found` (404), `user_not_found` (404, add-member by unknown email), `conflict` (409, also space/membership conflicts), `file_too_large` / `request_too_large` (413), `unsupported_media_type` (415), `rate_limited` (429), `provider_unavailable` (502/503), `mail_unavailable` (503), `internal_error` (500).

**Rate limits**: OTP request ≤ 1 per 60s per email and ≤ 5 per hour per email; AI endpoints ≤ 20 requests/min per user. Return `429` with `Retry-After` (seconds) where applicable.

**Quota (free plan)**: 100,000 model tokens per calendar month per space (prompt + completion + embedding tokens), 100 documents, 5 knowledge bases, 50 sources per KB, 20 MB per upload, 2 concurrent AI generations. AI calls that would exceed the token budget are rejected before any stream starts (`402 quota_exceeded`). Usage is metered after each call; a call may overshoot slightly.

## Auth

### `GET /meta` (public)

```json
{ "data": {
  "name": "DeepWrite", "version": "0.1.0", "environment": "development",
  "demo_mode": true,
  "providers": { "llm": "mock", "embed": "hash", "search": "mock" },
  "features": { "streaming": true, "rag": true, "web_search": true, "workflows": false }
}}
```
`demo_mode` is true when the active LLM is the built-in deterministic mock (no API key configured). The UI must label this clearly so generated text is never mistaken for a real model's output.

### `POST /auth/otp/request`
Body `{"email":"teacher@university.edu"}`. Always returns 200 for syntactically valid email (do not reveal registered status):
```json
{ "data": { "message": "验证码已发送，请查收邮箱", "dev_code": "123456" } }
```
`dev_code` is present only when `OTP_DEV_MODE=true` (never in production). OTP: 6 digits, valid 10 minutes, single use, max 5 verification attempts. Sending is throttled.

### `POST /auth/otp/verify`
Body `{"email":"...","code":"123456","name":"可选，首次登录时使用"}`.
Creates the user + personal space on first successful verification. Sets cookies. Returns `AuthPayload`:
```json
{ "data": {
  "user": { "id": "uuid", "email": "teacher@university.edu", "name": "老师", "created_at": "2026-01-01T00:00:00Z" },
  "spaces": [
    { "id": "uuid", "name": "老师的个人空间", "kind": "personal", "role": "owner", "plan": "free", "created_at": "..." }
  ],
  "active_space_id": "uuid"
}}
```
Default display name when `name` is empty: the email local part.

### `POST /auth/refresh`
Uses `dw_refresh` (no body). Rotates the refresh token, re-issues access token for the active space (falling back to the personal space), returns `AuthPayload`. `401` if missing/expired/revoked.

### `POST /auth/logout`
Revokes the session behind the refresh cookie and, if different, the session behind the current access cookie's `jti`; clears cookies. Returns `{"data":{"ok":true}}` even if already logged out. Outstanding access cookies for revoked sessions are rejected immediately by the session check above.

### `GET /auth/me` (auth)
Returns `AuthPayload` for the current session.

### `PATCH /auth/me` (auth)
Body `{"name":"..."}`. Returns `{"data": user}`.

### `POST /auth/switch-space` (auth)
Body `{"space_id":"uuid"}`. User must be a member. Updates the active space on the session, issues a new access cookie, returns `AuthPayload`. Refresh token stays valid.

## Spaces & members

> **Active-space scope**: every `/spaces/:id/...` route below applies to the caller's *active* space (the `sid` in the access token). To manage another space, switch to it first with `POST /auth/switch-space`; using a non-active id returns `404` so existence is not leaked. This keeps authorization, audit and quota context unambiguous. The UI only exposes rename/members for the active space.

- `POST /spaces` (auth) `{ "name": "课题组" }` → `201 {data: Space}`. Creates a `team` space; caller becomes `owner`. Does not switch. Limit 20 spaces per user.
- `PATCH /spaces/:id` (owner/admin) `{ "name"?: "..." }` → `{data: Space}`.
- `GET /spaces/:id/members` (member) → `{data:{items:[Member],total}}`.
  `Member = {user_id,email,name,role,created_at}`.
- `POST /spaces/:id/members` (owner/admin) `{ "email": "...", "role": "member"|"admin" }` → `201 {data: Member}`. Target user must already have an account (`404 user_not_found`, message tells the admin to have them sign in once). Personal spaces cannot have members.
- `PATCH /spaces/:id/members/:user_id` (owner/admin) `{ "role": "admin"|"member" }` → `{data: Member}`. Only the owner may promote/demote admins. The owner's role cannot be changed.
- `DELETE /spaces/:id/members/:user_id` (owner/admin) → `204`. Owner cannot be removed; admins may remove members only; use self-leave? Not in MVP.

Every space lists the caller's role. Changing/removing a member takes effect at next access-token refresh; the API re-checks membership on every request from the store when `sid` is used (so removed members lose access immediately).

## Documents

`Document`:
```json
{
  "id": "uuid", "space_id": "uuid",
  "title": "论文标题", "content_md": "# 标题\n正文……", "content_json": null,
  "word_count": 1234, "version": 3,
  "created_by": "uuid", "updated_by": "uuid",
  "created_at": "...", "updated_at": "..."
}
```
`content_md` is the canonical Markdown (used by AI context and export); `content_json` is an optional Lexical serialized state for lossless editor rehydration. `word_count` counts CJK characters plus Latin words.

- `GET /documents?q=&limit=&offset=` → summaries (`id,title,excerpt,word_count,version,created_by,updated_at,created_at`), newest-updated first. `q` matches title or content (case-insensitive), optional.
- `POST /documents` `{ "title"?: "未命名文档", "content_md"?: "", "content_json"?: null }` → `201 {data: Document}`. Creates version 1.
- `GET /documents/:id` → `{data: Document}`.
- `PATCH /documents/:id` `{ "title"?, "content_md"?, "content_json"?, "version_label"? }` → `{data: Document}`. If Markdown content changed, increments `version` and stores a snapshot (`document_versions`) in the same operation; title-only updates don't create a version. PATCH is full-replace for content fields (not merge).
- `DELETE /documents/:id` → `204`. Hard delete (versions cascade).
- `GET /documents/:id/versions?limit=&offset=` → summaries: `{document_id,version,title,label,word_count,created_by,created_at}` newest first.
- `GET /documents/:id/versions/:version` → full snapshot incl. `content_md`, `content_json`.
- `GET /documents/:id/export?format=md|txt` → `text/markdown; charset=utf-8` (default) or `text/plain`, with `Content-Disposition: attachment; filename="<title>.<ext>"`. `txt` returns plain text with Markdown syntax stripped minimally. DOCX/PDF exports are Phase 2.

Roles: any space member can read/write documents in the space for MVP. Word count is computed server-side.

## Knowledge bases & RAG

`KnowledgeBase = {id,space_id,name,description,source_count,chunk_count,created_by,created_at,updated_at}`.

`Source = {id,kb_id,space_id,type:"file"|"url"|"note",title,uri,status:"pending"|"processing"|"ready"|"failed",error,mime_type,size_bytes,chunk_count,created_at,updated_at}`.

- `GET /knowledge-bases` → `{items:[KnowledgeBase],total}`.
- `POST /knowledge-bases` `{name, description?}` → `201 {data: KnowledgeBase}`. Enforces KB quota.
- `GET /knowledge-bases/:id` → `{data:{...KnowledgeBase, sources:[Source]}}` (sources newest first).
- `PATCH /knowledge-bases/:id` `{name?,description?}` → `{data: KnowledgeBase}`.
- `DELETE /knowledge-bases/:id` → `204`; cascades sources/chunks/embeddings and deletes stored files.
- `POST /knowledge-bases/:id/sources/file` — `multipart/form-data`, field `file`. Allowed: `.txt .md .markdown .pdf .docx .html .htm .csv`; also validates magic/MIME. Max size: plan limit (20 MB) → `413 file_too_large`; wrong type → `415 unsupported_media_type`. Creates a `pending` source, stores the original file, queues ingestion, returns `202 {data: Source}`.
- `POST /knowledge-bases/:id/sources/text` `{title?, content}` → `202 {data: Source}`. `title` defaults "笔记 · <date>"; max content 2,000,000 chars.
- `POST /knowledge-bases/:id/sources/url` `{url, title?}` → `202 {data: Source}`. URL must be http/https, public (SSRF guard blocks loopback/private/link-local/metadata IPs, validates every redirect hop, max 3 redirects, 15s timeout, 3 MB). Fetches page text + title in the worker.
- `GET /knowledge-bases/:id/sources/:source_id` → `{data: Source}` (poll while `pending`/`processing`).
- `POST /knowledge-bases/:id/sources/:source_id/retry` → `202 {data: Source}` (failed or stuck sources).
- `DELETE /knowledge-bases/:id/sources/:source_id` → `204`; removes chunks/embeddings and stored file.
- `POST /knowledge-bases/:id/retrieve` `{query, top_k?}` → `{data:{chunks:[RetrievedChunk],latency_ms,cache_hit}}`; `RetrievedChunk = {chunk_id,source_id,source_title,ordinal,content,score,url?}`. Used by the KB test panel and tests.

**Ingestion pipeline** (async worker): file/url → extract plain text (PDF text layer via pure-Go parser; DOCX via XML; HTML via readable-text extraction; no OCR) → normalize → chunk (≈ 900 characters with 120 overlap, token-aware-ish) → embed in batches → atomically replace chunks+embeddings → mark source `ready` with `chunk_count`; failures mark `failed` with a safe, user-readable `error`. Sources stuck in `pending`/`processing` at startup are re-enqueued. The queue is a bounded in-process worker pool for the MVP (swap via `internal/infra/queue` for a distributed queue later); each ingest also records an `ingest` run and an `embedding` usage row. A source with no extractable text fails with a clear message. Uploaded files are stored via the Storage provider (local dir in demo mode; MinIO in compose); DB stores the storage key only.

**Citations**: `{index, source_id?, source_title, chunk_id?, url?, excerpt}` — `index` is 1-based. RAG citations fill `source_id/chunk_id`; web citations fill `url`.

**RAG cache**: retrieved chunks are cached for 5 minutes per (space, KB set, top_k, normalized query); cached entries are invalidated for a space when its KBs change. Chat/compose responses are always freshly generated; only retrieval is cached. Query embeddings are cached for 10 minutes.

## AI writing (SSE)

Both endpoints require auth and respond with `Content-Type: text/event-stream; charset=utf-8`, `Cache-Control: no-cache`, `X-Accel-Buffering: no`. If auth/quota/validation fails, a normal JSON error response is returned *before* the stream starts. A 429 includes `Retry-After`.

SSE frames:
```
event: meta
data: {"run_id":"uuid","provider":"mock","model":"deepwrite-mock","demo_mode":true,"citations":[...],"conversation_id":null}

event: delta
data: {"text":"…"}

event: done
data: {"run_id":"uuid","usage":{"prompt_tokens":420,"completion_tokens":180,"total_tokens":600,"cost_micros":0},"latency_ms":842,"citations":[...]}

event: error
data: {"error":{"code":"provider_unavailable","message":"模型服务暂时不可用，请稍后重试"}}
```
`done` closes the stream; on failure after headers are sent, an `error` event closes it. Runs are persisted in every terminal state.

### `POST /ai/compose`
Editor writing actions. Body:
```json
{
  "action": "continue",            // continue | rewrite | polish | outline | custom
  "instruction": "",                // required for custom; optional extra hint otherwise
  "text": "选中的文字",             // required for rewrite/polish; optional for custom
  "context_before": "光标前最多 8000 字",
  "context_after": "光标后最多 8000 字",
  "document_id": "uuid or null",
  "kb_ids": ["uuid"],
  "use_search": false,
  "max_tokens": 800
}
```
Semantics: `continue` continues after `context_before` (or after `text` if given); `rewrite` rewrites `text` following `instruction` (default: same meaning, clearer expression); `polish` tightens language while preserving meaning; `outline` produces a structured outline from `text`/`instruction`; `custom` follows `instruction`. If `kb_ids` non-empty, retrieve top 6 chunks per KB (deduped, max 10 total) and inject them as numbered sources; if `use_search` is true, add up to 5 web results as sources. Citations are returned in `meta`/`done`, and the model is instructed to reference them as `[1]`, `[2]` when using them. Default `max_tokens`: 800 (continue/custom), 1200 (outline), 1000 (rewrite/polish).

### `POST /ai/chat`
Research assistant. Body:
```json
{
  "conversation_id": "uuid or null",
  "message": "研究问题",
  "kb_ids": ["uuid"],
  "use_search": false
}
```
If `conversation_id` is null, a conversation is created (title = first 40 chars of the message). The user message is persisted before generation; the assistant message is persisted with citations and run id after success (or partial content + error run on failure). RAG top 6 per KB (max 10 total) + up to 5 web results. `meta` includes `run_id, conversation_id, user_message_id, assistant_message_id, provider, model, demo_mode, citations, search_used`. Default `max_tokens`: 1400.

`GET /conversations?limit=&offset=` → `{items:[{id,title,message_count,created_at,updated_at}],total}` newest updated first, only the caller's conversations in the active space.
`POST /conversations` `{title?}` → `201 {data: Conversation}`.
`GET /conversations/:id` → `{data:{...Conversation, messages:[Message]}}` (ascending). `Message = {id,conversation_id,role:"user"|"assistant",content,citations,run_id?,created_at}`.
`PATCH /conversations/:id` `{title}` → `{data: Conversation}`.
`DELETE /conversations/:id` → `204`.

**Provider resilience**: each upstream call has a context timeout (default 60s compose, 90s chat), retries on 429/5xx/network errors (≤2 retries, jittered backoff, honoring `Retry-After` where feasible), and a per-provider circuit breaker (opens after 5 consecutive failures for 30s). Streaming errors after partial output are reported via SSE `error` and recorded on the run. Tokens come from upstream usage when available; otherwise estimated (CJK ≈ 1 token/char, Latin ≈ 4 chars/token). Unknown models cost 0 unless pricing is configured.

**Runs & usage**:
- `GET /runs?kind=&status=&limit=&offset=` → summaries: `{id,kind,status,provider,model,prompt_tokens,completion_tokens,total_tokens,cost_micros,latency_ms,error,created_at}`. Kinds: `compose`, `chat`, `ingest` (embedding usage rows are not runs); statuses: `running`, `succeeded`, `failed`, `cancelled`. Newest first.
- `GET /runs/:id` → full run incl. `trace_id`, `input_snapshot`, `output_snapshot`, `trace` (span array), `finished_at`.
- `GET /usage/summary?from=&to=` → totals for the space and period (default current month to now), plus `plan:{name,monthly_tokens,used_tokens,remaining_tokens}` where `used_tokens` is month-to-date and `daily:[{date,prompt_tokens,completion_tokens,total_tokens,cost_micros,runs}]`. `runs` counts distinct run ids attached to usage records (compose/chat/ingest); query-embedding calls are not metered separately.
- `GET /overview` → `{data:{stats:{documents,knowledge_bases,month_tokens,month_cost_micros},plan:{...},recent_documents:[...],recent_runs:[...],usage_daily:[...],provider:{llm,embed,search,demo_mode}}}`. `usage_daily` covers the last 14 days including today.

**Audit** (owner/admin only): `GET /audit-logs?limit=&offset=` → `{items:[{id,space_id,user_id,user_email?,action,resource_type,resource_id,metadata,ip,created_at}],total}`. Recorded actions include `auth.login`, `space.create`, `space.update`, `member.add`, `member.update`, `member.remove`, `document.create`, `document.update`, `document.delete`, `kb.create`, `kb.update`, `kb.delete`, `source.create`, `source.delete`, `ai.compose`, `ai.chat`. Never include secrets, OTP codes, full document bodies, or raw prompts in audit metadata.

## Health / ops

- `GET /healthz` (no auth) → `{"status":"ok","version":"0.1.0"}`.
- `GET /readyz` (no auth) → checks store and cache; `200 {"status":"ready","checks":{"store":"ok","cache":"ok"}}` or `503 {"status":"not_ready","checks":{...}}`. Raw dependency errors are logged, never returned.
- `GET /metrics` (no auth; the shipped web edge returns 404 for this path — scrape the API on the private network) → Prometheus text: HTTP request count/latency, provider calls/errors/latency, token usage, RAG cache hits/misses, AI runs. Keep labels low-cardinality (no user IDs, no raw paths).
- Structured JSON logs to stdout with `request_id`, `trace_id`, `user_id`, `space_id`, `method`, `path`, `status`, `duration_ms`. Secrets and Authorization/cookie headers are never logged.

## Deferred (explicitly not in MVP)

Workflows/Agents builder, third-party tools, CSL citation formatting & reference manager, DOCX/PDF export, real payments/invoices, BYOK provider keys, SSO, plugin marketplace, OCR, distributed crawler. The repository reserves interfaces and documentation for these without exposing fake endpoints.
