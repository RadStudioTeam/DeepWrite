# DeepWrite Architecture

> Status: MVP implemented in this repository (Phase 0 + Phase 1 of the roadmap, plus foundations for Phase 2).
> The binding HTTP contract is [API.md](./API.md). Decisions and trade-offs are recorded in [DECISIONS.md](./DECISIONS.md).

## 1. What DeepWrite is

DeepWrite is a research-writing workbench for university teachers, researchers and small teams. It combines four jobs that are usually split across four tools:

1. **Write** long-form LaTeX with an AI copilot (continue / rewrite / polish / outline).
2. **Read** a personal or team knowledge base (RAG) built from PDFs, DOCX, Markdown, HTML and web pages.
3. **Research** with a source-grounded assistant that can use the knowledge base and, optionally, web search.
4. **Operate** it like a real multi-tenant product: spaces, roles, OTP login, quotas, usage accounting, audit logs and observability.

The MVP is deliberately a **vertical slice**: from login to a cited answer and a saved document. Workflows/Agents, CSL reference management and billing are designed for but not faked in this release.

## 2. System shape

```mermaid
flowchart LR
    subgraph Browser
      SPA["Nuxt 4 SPA<br/>(static, Chinese editorial UI)"]
    end

    subgraph Edge
      NGINX["nginx<br/>static + /api reverse proxy"]
    end

    subgraph API["Go API (single deployable, modular monolith)"]
      CORE["httpapi core<br/>auth · spaces · usage · audit<br/>middleware · metrics"]
      AI["aiapi module<br/>documents · knowledge · AI SSE"]
      PROV["providers<br/>LLM · Embed · Search"]
      SVC["rag · writing · extract<br/>queue · storage"]
      CORE --> AI
      AI --> PROV
      AI --> SVC
    end

    subgraph Data
      PG[("PostgreSQL 17<br/>+ pgvector")]
      REDIS[("Redis<br/>OTP · limits · cache")]
      S3[("MinIO / S3<br/>source files")]
    end

    subgraph Upstream
      LLM["LLM API<br/>OpenAI-compatible / Anthropic"]
      EMB["Embedding API"]
      SEARCH["SearxNG / Serper"]
      WEB["Public web pages"]
    end

    SPA --> NGINX --> CORE
    NGINX --> AI
    CORE --> PG
    AI --> PG
    AI --> REDIS
    AI --> S3
    PROV --> LLM
    PROV --> EMB
    PROV --> SEARCH
    SEARCH --> WEB
```

The API is a **modular monolith**, not a microservice fleet. It has one binary and one database for the MVP, but strict internal ports:

- `internal/domain` — entities and sentinel errors; imports nothing internal.
- `internal/repo` — `Store` persistence port; implemented by `repo/postgres` (production) and `repo/memory` (zero-dependency demo/test).
- `internal/providers` — LLM / Embedder / Search ports; vendor adapters live in subpackages.
- `internal/infra` — cache, mailer, storage, queue ports and drivers.
- `internal/service` — auth, RAG, writing, extraction; use cases depend on ports, never on HTTP or vendor SDKs.
- `internal/httpapi` — core transport, auth/spaces/usage/audit/meta/runs endpoints, middleware. Feature modules register routes through `RouteRegistrar`.
- `internal/aiapi` — the AI feature module (documents, knowledge, conversations, SSE) mounted into the authenticated `/api/v1` group. It imports the core HTTP helpers, never the other way around.
- `internal/bootstrap` + `cmd/api` — configuration, wiring, graceful shutdown.

Why a modular monolith: for a small research team, transactional consistency between a run, its usage ledger and a document (or a chat message) matters more than independent scaling. Each seam is already a port, so the queue, vector store, storage and providers can be extracted later without rewriting handlers.

### Dependency rule

```
domain  ←  repo / providers(interfaces) / infra(interfaces)  ←  service  ←  httpapi  ←  aiapi  ←  bootstrap  ←  cmd/api
```

Nothing above may be imported by anything below it. `cmd/api` only wires; `internal/bootstrap` owns construction and shutdown. The old `packages/go/core/model` tower of shared packages is intentionally avoided: shared models are `domain`, and nothing else "sinks" into `pkg/`.

## 3. The tenancy model: space is the tenant

The proposal mentioned `tenant_id/space_id` in claims. We deliberately **collapse tenant and space into one boundary** for the MVP:

- Every user gets a **personal space** on first login.
- A user can create **team spaces** and become their owner; spaces hold members with `owner | admin | member`.
- Every resource (document, KB, source, conversation, run, usage, audit) carries `space_id`.
- The access JWT carries the active `space_id` (`sid`); switching spaces re-issues the access cookie. Membership is re-checked against the store on every request, so removed members lose access immediately.
- Quota and usage are accounted **per space** (a team shares one monthly token pool).

This is sufficient multi-tenancy without inventing an organization layer with no UI. When enterprise SSO, consolidated invoicing or cross-space admin is needed, add `organizations` above spaces with `organization_id` on `spaces`; tokens already separate identity (`sub`) from scope (`sid`). A separate tenant table would have added a third level with no product behavior today.

**Resource ACL**: MVP grants all members read/write access inside a space. Per-document ACL (`document_permissions`) is a Phase 2 addition; the `space_id` filter in every repository query is the security boundary and is covered by cross-space tests.

## 4. Providers: direct to upstream, pluggable by construction

The "gateway" concern is solved by moving model calls behind ports, not by running a proxy service.

| Port | Implementations | Config |
|---|---|---|
| `providers.LLM` | mock, OpenAI-compatible (`/chat/completions`), Anthropic (`/v1/messages`) | `LLM_PROVIDER`, `LLM_BASE_URL`, `LLM_MODEL`, `LLM_API_KEY` |
| `providers.Embedder` | deterministic hash (demo/tests), OpenAI-compatible (`/embeddings`) | `EMBED_*` |
| `providers.Search` | mock, SearxNG, Serper; all share the SSRF-safe fetcher | `SEARCH_*` |

`openai` is a **generic OpenAI-compatible adapter**: DeepSeek, Qwen (DashScope compatible mode), Zhipu and Volcengine Ark all expose this shape, so one adapter covers them by configuration. Anthropic has a native adapter. Adding another vendor means adding a small adapter package and a case in the module wiring — no handler, database or UI changes.

**What is deliberately not in the MVP**: per-space/per-user provider override and BYOK encrypted keys. The provider port already takes the request, and `Space` is the natural place for routing settings, but platform-managed keys are the only credential path today. The commercial requirement is documented as a Phase 2/3 item (envelope encryption + KMS + key audit); we don't ship a half-secure key vault.

**Governance** lives outside the vendor adapters so every vendor gets it: timeouts from config, bounded retries with jittered backoff on 429/5xx/network errors (only before the first streamed token), a per-provider circuit breaker (5 failures → open 30s), token estimation fallback, pricing → `cost_micros`, and `runs` with trace spans. Mock and hash providers are deterministic, zero-cost and clearly flagged via `demo_mode` in `/meta` and on every SSE `meta` event.

## 5. Retrieval and the context caches

### Ingestion pipeline

```
upload / note / URL
        │
        ▼
  source record (pending) ──enqueue──▶ worker
                                      ├─ extract text (pdf / docx / html / text; no OCR)
                                      ├─ normalize
                                      ├─ chunk ~900 runes, 120 overlap
                                      ├─ embed in batches
                                      ├─ atomic replace chunks + vectors + KB touch
                                      └─ ready | failed (+ safe error)
```

Constraints and choices:

- **Async with recovery**: upload returns `202`. An in-process bounded worker pool processes jobs; sources left `pending`/`processing` are re-enqueued at startup. Failed sources can be retried. This is honest for one API replica. To scale horizontally, replace the queue port with a shared worker/queue (e.g. River on Postgres, or Redis Streams) and move ingestion to a dedicated worker command — the handler and store contracts do not change.
- **Extraction is pure Go**: PDF text layer (`ledongthuc/pdf`), DOCX XML, readable HTML, CSV/text; text decoding falls back to GB18030 for Chinese files. Scanned PDFs/OCR are explicitly out of scope and return a clear error.
- **Chunk IDs and vectors** are replaced atomically per source; deletion cascades. Each source ingest creates an `ingest` run and an `embedding` usage record (priced with `EMBED_INPUT_PRICE_PER_MTOK`).
- **File size**: bounded at the edge (nginx 25 MB), the handler (`http.MaxBytesReader`) and the plan quota (20 MB free). Original files live in object storage; the database stores only the key.

### Retrieval

- Query embedding → pgvector cosine top-K (`<=>`), filtered by active space, selected KBs, `source.status = 'ready'`, and vector dimension. Vectors use the unconstrained `vector` type with a `vector_dims()` filter, so changing the embedding model degrades cleanly (old chunks simply no longer match) instead of throwing dimension errors. Re-ingest to upgrade; an HNSW index can be added once dimensions are fixed.
- The memory implementation computes cosine in Go over chunks and applies the same dimension filter, so the demo path exercises the same semantics.
- `top_k` is 1–20 for the test endpoint; AI calls take up to 6 per selected KB, dedupe, cap at 10.
- Citations are 1-based and carry source title, chunk id, excerpt and (for web pages) URL. Web search snippets become citations after RAG citations; the prompt tells the model to cite `[n]`.

### Cache layers implemented vs deferred

The original plan proposed three cache layers. We refined "context cache" into things with clear invalidation semantics rather than caching everything:

| Layer | MVP | Notes |
|---|---|---|
| Query-embedding cache | ✅ 10 min | key includes provider + model + dimensions + hash(normalized query); saves embed calls for repeated searches |
| RAG retrieval cache | ✅ 5 min | key = space + KB set + top_k + query hash; `DeletePrefix("rag:<space>:")` on any ingestion/source/KB change |
| Conversation history | ✅ Postgres | Full history is durable and auditable; chat prompt uses the last ~10 messages. A Redis hot-window mirror is not needed at MVP volumes and would create a second source of truth. |
| Prompt/completion result cache | ❌ deferred | Caching answers raises correctness/staleness problems (RAG or document edits, user expectations); provider prompt caching and a user-controlled "reuse answer" feature belong in Phase 2 with explicit invalidation. |
| Rerank cache | ❌ deferred | Rerank is optional; when added, cache keyed by query hash + chunk-set hash. |
| OTP / rate-limit / concurrency slots | ✅ Redis or memory | Shared state for multi-replica auth and AI limits. |

Every traced run stores the input snapshot, output snapshot, provider, model, tokens, cost, latency and trace spans; this is the replay/audit substrate, not a cache.

## 6. Auth and security

- **OTP login**: 6-digit code, 10-minute TTL, single use, max 5 attempts, 60-second resend cooldown and hourly caps. Stored hashed (HMAC with the app secret) in Redis/memory. Email never reveals whether an account exists. A first successful verification atomically creates user + personal space + owner membership. Mail goes through SMTP (Mailpit in dev), Resend API, or a development log driver.
- **Tokens**: 15-minute HS256 JWT (`sub`, `sid` active space id, `jti` session id; current role is loaded from the DB) + 30-day opaque refresh token. Both are `HttpOnly`, `SameSite=Lax` cookies; the refresh token is path-scoped to `/api/v1/auth`, stored only as a SHA-256 hash, and **rotated on every refresh** (old session revoked atomically). Every authenticated request verifies that the JWT's session is still active and that its active space matches, so logout, refresh rotation and space switching invalidate old access tokens immediately instead of waiting for the JWT TTL. Tokens never enter JavaScript. This is safer than the common localStorage Bearer pattern and works with SSE via same-origin fetch.
- **CSRF**: SameSite=Lax + Origin/Referer allow-list check for unsafe methods that carry an Origin header. `credentials: include` CORS is limited to configured origins.
- **Authorization**: every query is scoped by `space_id`; role checks happen in handlers/services and membership is re-validated on each request. No client-supplied user or space ids are trusted.
- **SSRF**: URL sources go through a safe fetcher that only allows http/https, resolves hostnames and blocks private/loopback/link-local/CGNAT/reserved IPs **at dial time** (DNS-rebinding resistant), validates every redirect, limits redirects to 3, body to 3 MB and time to 15 s. Tests cover `127.0.0.1`, private ranges, metadata IP and non-http schemes.
- **Uploads**: extension allow-list + magic/size validation, generated storage keys (no user path), size caps at nginx, API and quota layers.
- **Output risk**: system prompts and demo labels constrain the assistant; output moderation policies, URL allow/deny lists and sensitive-content controls are Phase 2/3 (the provider port has JSON-schema/tool seams ready).
- **Secrets**: env/config only; never logged; OTP codes and reset secrets never in audit metadata. Cookie/auth headers are excluded from access logs. `.env` is git-ignored; production validation rejects short or sample/demo JWT secrets, dev OTP, mock providers without an explicit demo flag, and non-postgres stores.

## 7. Data model

```mermaid
erDiagram
    users ||--o{ memberships : joins
    spaces ||--o{ memberships : has
    spaces ||--o{ documents : owns
    spaces ||--o{ knowledge_bases : owns
    knowledge_bases ||--o{ kb_sources : contains
    kb_sources ||--o{ chunks : split_into
    chunks ||--o| embeddings : embedded_as
    spaces ||--o{ conversations : owns
    conversations ||--o{ messages : contains
    spaces ||--o{ runs : records
    spaces ||--o{ billing_usage : meters
    spaces ||--o{ audit_logs : records
    users ||--o{ sessions : authenticates
    documents ||--o{ document_versions : snapshots
```

Key points:

- `chunks` and `embeddings` are separate so vectors can be re-embedded or swapped without rewriting text; `embeddings.embedding` is a pgvector `vector` with no fixed dimension; dimension filtering happens at query time.
- `runs` is the execution record (trace id, provider/model, tokens, cost, latency, input/output snapshots, spans, error, status); `billing_usage` is the append-only ledger for quotas and cost aggregation. An ingest run has one `embedding` usage row pointing at it; `UsageSummary.Runs` counts distinct run ids.
- `document_versions` stores snapshots on content change; LaTeX source (`content_tex`) is canonical, legacy Markdown (`content_md`) is derived into a LaTeX view on read, and `content_json` is kept only for backward compatibility.
- `audit_logs` holds who/what/when/ip and small metadata only; no document bodies or prompts.
- All ids are UUID strings generated by services; timestamps are `timestamptz` UTC.

## 8. Writing and research flows

**Compose (editor)** — the editor sends action, selected text, surrounding context, selected KBs, optional web search and `document_id` (for audit/run association; the editor owns insertion). The API validates, rate-limits and pre-checks quota, retrieves sources, builds a bounded prompt (asking for LaTeX body fragments), persists a running `run`, streams `meta → delta* → done/error`, persists the final run + usage, and records an audit entry. The client inserts accepted text through the editor wrapper, so CodeMirror/LaTeX never leaks into the API.

**Chat (research assistant)** — server-side conversation memory in Postgres, automatic conversation creation, user + assistant messages with citations, streaming SSE, run/usage records. Both flows share source collection and the LLM runtime.

**Why SSE rather than WebSocket**: one-way token streams, same-origin cookies, simpler proxies (nginx `proxy_buffering off`), easy reconnection by starting a new request. Agent/Workflow execution in Phase 2 may add a job-based run API; streaming generation remains SSE.

## 9. Frontend

- Nuxt 4 SPA (`ssr: false`) built to static files; nginx serves the SPA and reverse-proxies `/api` so cookies are first-party. In development Nitro's proxy does the same.
- Features are split by page: docs/editor (`components/editor`, CodeMirror LaTeX wrapper + KaTeX preview + copilot), knowledge/research (`components/knowledge`, `components/research`), and the shell/dashboard/settings/usage foundation. Global design tokens live in one CSS file; feature components add scoped styles.
- **The editor engine is an implementation detail**: `components/editor` wraps CodeMirror 6 + the `stex` mode with a DeepWrite imperative API and persists LaTeX source in `content_tex`; legacy Markdown (`content_md`) is converted on read. Toolbar/AI features use wrapper commands only. Live preview is a browser-side subset renderer (KaTeX for math, `trust:false`, all text escaped) — not a full TeX distribution; DOCX/PDF compilation stays Phase 2.
- The API layer keeps tokens out of JS, unwraps the envelope, normalizes errors and refreshes once on 401. SSE parsing is a small fetch/ReadableStream utility.
- Demo mode is always visible: if `/meta.demo_mode` or a stream's `meta.demo_mode` is true, the UI labels generated content as demo output.

## 10. Observability and operations

- **Logs**: structured JSON (slog) to stdout with request id; access logs include method, path, status, duration, user/space when authenticated. No cookies, auth headers, OTPs, prompts or document bodies.
- **Metrics**: Prometheus on the default registry, exposed at `/metrics` (restrict at the edge in production). HTTP count/latency by method/route/status, auth OTP metrics, AI/provider counters/histograms, tokens, RAG cache hits/misses.
- **Tracing**: request id ↔ run `trace_id`; spans (`retrieve`, `search`, `generate`, `persist`, or `extract`, `chunk`, `embed`, `store` for ingest) with offsets; snapshots on the run. This gives audit/replay without standing up a tracing backend. OpenTelemetry export is a drop-in Phase 2 enhancement.
- **Health**: `/healthz` liveness and `/readyz` dependency checks; Docker healthchecks for API/web and Postgres/Redis.
- **Migrations**: embedded, versioned SQL applied transactionally under an advisory lock at startup (and callable from tests). No destructive migrations; migrations are forward-only.

## 11. Deployment and scale path

- `docker compose up --build -d` starts Postgres+pgvector, Redis, MinIO, Mailpit, API and web. One process for the API in the MVP. nginx terminates HTTP and proxies SSE without buffering; put TLS in front for production.
- Single-node file storage is supported for local dev; S3/MinIO is the deployment default. The API is stateless apart from the in-process ingestion queue, so horizontal scaling requires moving ingestion to a shared queue and using Redis for OTP/limits/caches (already supported).
- Chat/usage data grows with usage; archive `runs.input_snapshot/output_snapshot`, partition usage/audit by month when needed. Backups: Postgres base backups + WAL, MinIO bucket replication.
- CI: Go format/vet/golangci-lint + `go test -race` with Postgres/pgvector service, an API smoke test (HTTP + SSE + RAG), web typecheck/unit tests/generate, Docker image builds, and a full compose-stack smoke test. The browser E2E (`scripts/e2e.mjs`) is scripted and run manually in QA; wiring it into CI (with Playwright browsers) is a follow-up. CD: build/push images, run migrations (auto at startup or a one-shot job), rolling update; blue/green is possible because API/JWT/cookie config and DB migrations are backward compatible.

## 12. Honest scope and risks

- **Single-instance queue**: restart recovery is supported, but crash-during-job loses at most one in-flight ingest, which is re-enqueued if still pending/processing. Multi-replica ingestion needs a shared queue.
- **In-memory archive/demo mode**: `STORE_MODE=memory` loses data on restart and is development-only. It exists so the app and tests can run without external services; product behavior is exercised identically in Postgres tests.
- **Provider coverage**: only mock + OpenAI-compatible + Anthropic are implemented. Vendor-specific features (tool use, prompt caching, native document parsing, embeddings from non-OpenAI shapes) are Phase 2.
- **Citations** have two layers: RAG/web sources stay grounded numbered markers (`[n]`, source cards), while academic references live in a per-space reference library (`references` table, BibTeX/CSL-JSON import/export) cited as `\cite{key}`. Bibliography formatting implements three built-in styles (GB/T 7714, APA, IEEE) client-side for preview/PDF/HTML/TeX; there is no full CSL style engine or dynamic citation processor yet.
- **Billing** is metering + quotas, not payments/invoices. The free plan and its limits are enforced; paid plans, orders and invoices are Phase 3.
- **Workflows/Agents** are not exposed as endpoints/UI yet. The LLM port has tools/JSON-schema fields, runs and traces are the execution substrate, and `RouteRegistrar` makes a workflow module pluggable. Shipping a fake builder would be worse than an honest roadmap.
- **Editor**: MVP toolbar supports headings, emphasis, lists, quotes, code, undo/redo and citation markers; comments, track changes, tables and DOCX/PDF export are Phase 2.
- **Infrastructure not live-tested here**: Redis cache, S3/MinIO storage, SearxNG/Serper search, SMTP over implicit TLS, and real LLM vendors are covered by contract/unit tests or the CI compose stack, but the build sandbox only exercised the memory cache, local storage, mock LLM/embedding, the SSRF-safe URL fetcher against a public page, and SMTP through an in-process fake server. Validate the external services in staging before launch.
- **Logout vs concurrent refresh**: a refresh request racing with logout can rotate to a successor session after logout has resolved the presented refresh token; the access-cookie session is still revoked, and the window is narrow. A full fix needs a session-lineage/revoke-all-sessions store operation (planned).
- **Rate limiting** is per user + per email/IP at the app layer; for multi-instance deployments Redis is required (memory cache is per process). There is no global WAF; configure at the edge.
