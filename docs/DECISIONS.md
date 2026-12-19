# DeepWrite — Decisions & Refinements

This records the choices made while turning the initial product/engineering brief into the working MVP, including where we deliberately departed from it and why. Format is lightweight ADR: context → decision → consequences. The architecture detail lives in [ARCHITECTURE.md](./ARCHITECTURE.md).

## A. Product scope for this iteration

**Decision**: Ship a runnable Phase 0 + Phase 1 slice: OTP auth, spaces & roles, LaTeX editor with AI actions, knowledge base ingestion + RAG retrieval, web search (pluggable; mock/SearxNG/Serper), source-grounded research chat, usage/quota ledger, audit logs, runs/tracing, settings/team management, CI/Docker/docs. Workflows/Agents, CSL reference management, DOCX/PDF export and payments stay out of the MVP and are documented as next steps rather than stubbed as fake features.

**Why**: A small, complete loop is more useful than broad scaffolding with dead ends. The requested Phase 0/1 priorities are exactly the parts that need real data and auth to validate. Phase 2 features (workflows) depend on stable runs/provider/trace primitives, which are built now.

**Consequence**: The UI has no "Workflow" or "Billing" nav items that lead to empty pages. The roadmap explains where they will attach. `/meta.features.workflows=false` is honest.

## B. Tenancy: one boundary, not two

**Context**: The brief mentions `tenant_id/space_id` in claims and a minimal `spaces` table.

**Decision**: A **space is the tenant boundary**. Each user gets a personal space; team spaces have members/roles and own the shared quota/usage. Access tokens carry `sid` (active space) and membership is re-checked on every request. No separate `tenants` table.

**Consequence**: Simpler auth, billing and joins; no meaningless "organization with one space" layer. Enterprise/SSO/invoicing later adds an `organizations` layer above spaces without invalidating existing data. The API shapes (`active_space_id`, `spaces[].role`) stay compatible.

## C. Provider integration: direct upstream adapters, not a proxy service

**Decision**: Keep model calls inside the API behind `providers.LLM`, `providers.Embedder`, `providers.Search`. Each vendor is an adapter; selection is by configuration. `openai` covers all OpenAI-compatible vendors (DeepSeek, Qwen, Zhipu, Volcengine) via `LLM_BASE_URL`/`LLM_MODEL`. Embeddings are a separate port and configuration. Space/user-level override and BYOK are deferred.

**Why**: A gateway service adds a network hop and deployment unit before there is any need for one. The real "direct upstream" goal is decoupling call sites from vendors and centralizing governance; ports + a shared runtime achieve that inside the modular monolith.

**Deferred with a plan**: Per-space provider routing belongs next to quota/billing; BYOK needs envelope encryption/KMS, key-level audit and UI. Shipping a "key vault" that stores plaintext keys would be worse than not having it. The resolver in `aiapi` is the single place to add routing.

**Consequence**: Only one platform LLM/embedding/search configuration is active per deployment. Multi-vendor fallback (primary/backup) is a Phase 2 runtime addition; the port already supports it. The `/meta` endpoint exposes which providers and demo mode are active.

## D. Data: PostgreSQL + pgvector is the source of truth; memory implementation for demo/tests

**Decision**: Production store is Postgres with pgvector, accessed through a single `repo.Store` port. A complete in-memory implementation mirrors semantics and powers the zero-dependency demo and fast tests. Postgres integration tests run in CI with a real `pgvector/pgvector:pg17` service.

**Why**: The brief's default choice (pgvector in the existing Postgres) is right. An in-memory mode lets the app run and be tested without Docker (valuable here and for contributors), but it is not a toy stub: it implements the same interface, and shared tests validate both. Production validation refuses memory mode unless explicitly demo-flagged.

**Embedding dimensions**: vectors use pgvector's unconstrained `vector` column plus `vector_dims()` filtering, and may have different dimensions per provider. This avoids a migration/error every time the embedding model changes. Old chunks simply stop matching until re-ingested. HNSW/IVF indexes come later when a fixed dimension/model policy is chosen.

**Trade-off**: An unconstrained vector column cannot use an HNSW index directly. At MVP knowledge-base sizes (tens of thousands of chunks) exact cosine is acceptable; this is documented as the first scaling lever, along with `vector(1536)` + index for a fixed model.

## E. Search: Search API + safe URL fetch; no crawler in the MVP

**Decision**: Implement three clearly separated actions: (1) Search API (SearxNG self-host preferred, Serper fallback, mock for demo), (2) safe URL fetch for user-supplied links (SSRF-protected, size/time/redirect limited, text-extracted; used for KB sources), (3) no general web crawler. Research chat uses search snippets as cited context; it does not secretly crawl result pages.

**Why**: The brief correctly asks "is this a crawler?" — we make the answer explicit. Search APIs give the fastest, most compliant web capability. Fetching pages the user explicitly supplied is a bounded retrieval feature, not crawling. A crawler raises robots/ToS, politeness, storage and legal issues and is not needed to validate the product.

**Consequence**: Web citations may reflect snippets rather than full-page text. Page-level enrichment/rerank is Phase 2. SearxNG must have JSON format enabled (we ship a settings file); commercial providers are selected by config. URL fetching rejects private/internal IPs at dial time, so local test servers are intentionally not fetchable.

## F. Auth: HttpOnly cookie sessions with refresh rotation; OTP first

**Decision**: OTP login (email code, 6 digits, TTL, attempts, throttles, dev-mode returning a code only outside production) creates user + personal space atomically. Access JWT (15m) + opaque refresh token (30d) are HttpOnly cookies; refresh is path-scoped to `/api/v1/auth`, stored hashed and rotated on every use. No tokens in JS; no localStorage. Origin allow-list + SameSite=Lax for CSRF. Current membership/role are loaded from the store on every request; JWT `role` is informational.

**Why**: A writing app runs in a browser and streams over SSE; HttpOnly cookies avoid XSS token theft and make streaming simple via same-origin fetch. Refresh rotation limits replay. The brief's "JWT Access + Refresh, OTP/email codes" is preserved, with a safer storage choice than Bearer-in-localStorage.

**Trade-off**: Non-browser API clients need cookie handling (or a future API-key auth mode). The current API is browser-first; API keys/BYOK are Phase 2. Cookie-based auth also requires CSRF protections, which are implemented and tested.

**Email**: SMTP (Mailpit in dev) and Resend API drivers are implemented behind `mailer.Mailer`; the development `log` driver never pretends mail was delivered. Production validation rejects `OTP_DEV_MODE=true`. The local compose stack intentionally runs in `APP_ENV=development` with OTP dev mode so the code is shown in the login UI; see DEPLOYMENT for the production switch.

## G. Editor: Lexical behind a wrapper; Markdown canonical (superseded by R)

**Decision**: Use Lexical inside `components/editor` with a DeepWrite-specific imperative API (`getSnapshot`, `getAIContext`, select/insert/replace, citation insert). Persist `content_md` canonically and, optionally, the Lexical JSON state for lossless rehydration. AI insertion is expressed as replace-selection or insert-at-cursor commands, not direct Lexical calls from the copilot.

**Why**: Aligns with the brief's "editor is a replaceable UI kernel" principle. Markdown keeps AI context, export, diffs and future CSL/citation tooling independent of the editor library; Lexical JSON preserves rich state for the UI. The server never has to parse Lexical JSON.

**Consequence**: AI compose sends selected text + context, not a structured editor AST. Rewrite/polish replace the selection; continue/outline/custom insert at the cursor (with selected text preserved). Export is Markdown/TXT in the MVP; DOCX/PDF arrive in Phase 2 with a server-side renderer.

## H. Ingestion queue: in-process with durable state and startup recovery

**Decision**: Upload/note/URL sources are created `pending`, processed asynchronously by a bounded in-process worker pool, and tracked in Postgres/memory. Sources stuck in pending/processing are re-enqueued at startup. The queue sits behind an internal port so a durable/distributed queue can replace it.

**Why**: The brief calls for async workers (PDF parsing, embedding, long generation). For a single-replica MVP, a separate queue service/Redis worker adds operational weight without user value. Durable source status + startup recovery gives predictable behavior; provider retries handle transient embedding failures. Failed sources are visible and retryable.

**Consequence**: With multiple API replicas, duplicate/lost jobs are possible; Redis mode is already recommended for OTP/rate limits/caches, and moving to a shared queue is required before horizontal scaling ingestion. This is documented rather than hidden.

## I. Context caches: fewer, with correct invalidation

**Decision**: Implement query-embedding cache (10m), RAG retrieval cache (5m, prefix-invalidated on KB changes), Postgres conversation history, and Redis/memory OTP/rate-limit/concurrency state. Defer prompt/completion caching and rerank caching. Every run keeps input/output snapshots + trace spans for audit/replay.

**Why**: The brief's three layers include "prompt/completion cache" and "conversation memory" hot/cold. Blindly caching completions is risky for writing quality and consistency (stale RAG, edited documents, user retries); conversation history in Postgres is already fast at MVP scale, and a Redis hot mirror would add a cache-coherence problem. What we do cache is compute-heavy and safely invalidatable. Trace/snapshots give the audit benefit the brief wanted from "record every trace".

**Future**: Provider-native prompt caching (Anthropic cache-control, etc.), explicit user-triggered "reuse answer", RAG rerank caches, and Redis hot conversation windows once latency/volume justifies them.

## J. Billing and quotas: metering first, no fake checkout

**Decision**: Implement a `free` plan with enforced quotas (monthly tokens, docs, KBs, sources/KB, upload size, concurrent runs, AI rate). Every AI/ingest operation writes a run + usage ledger rows; cost is estimated in USD micros from configurable per-million-token prices. `/overview` and `/usage/summary` expose plan, usage and daily series. Payments/orders/invoices/paid plan assignment are not implemented.

**Why**: Real payments require a market/PSP decision the brief has not made; fake "upgrade" buttons would be dishonest. Metering, quota enforcement and usage surfaces are the hard part of commercialization and are done now.

**Consequence**: One assignable plan; `plan` is stored per space for forward compatibility. Pro limits/prices can be added via config/service, and a payment provider later flips the plan atomically after webhook verification.

## K. Workflows/Agents: primitives now, product later

**Decision**: Do not expose workflow/agent endpoints or a builder yet. Keep the execution substrate ready: `runs` with kinds/trace/snapshots, provider requests with `tools`/`response JSON schema` fields, modular route registration, per-space auth/quotas, and a worker abstraction. The roadmap details the Phase 2 design.

**Why**: A workflow canvas without a reliable run/trace/runtime would be a demo. The differential value (research pipelines with citations and audit) depends on the MVP's RAG + run + provider foundations. The brief itself sequences workflows in Phase 2.

## L. Citations: grounded source markers now, CSL later

**Decision**: RAG/web citations are numbered source references (`[1]`) with title, excerpt, chunk id/url, injected into prompts and shown in the UI. A full reference manager (CSL-JSON items, APA/IEEE/GB/T 7714 styles, bibliography insertion) is Phase 2.

**Why**: Correct source attribution is essential in this iteration and visible end-to-end. CSL requires a metadata model, style engine and bibliography UI that deserves dedicated design; a half-baked formatter would not serve academic users. The LaTeX canonical storage and citation shape leave room for CSL citations as structured references.

## M. Frontend delivery: static SPA + nginx same-origin

**Decision**: Build Nuxt with `ssr: false` to a static bundle. nginx serves the SPA, reverse-proxies `/api`, disables buffering for SSE, and sets the edge body limit; Nuxt's dev proxy mirrors this locally. API is `/api/v1` same-origin everywhere.

**Why**: The app is authenticated and client-rendered; SSR adds server runtime, auth-cookie complexity and deployment surface without SEO benefit for the workspace. Static hosting behind the same nginx guarantees first-party cookies, SSE and error handling with one origin. The marketing/login page is server-rendered enough via static HTML. If a public, SEO-indexed marketing site is needed later, it can be a separate preset; the API is unchanged.

## N. Demo mode is explicit, deterministic and labelled

**Decision**: `LLM_PROVIDER=mock`, `EMBED_PROVIDER=hash`, `SEARCH_PROVIDER=mock` make the product fully explorable with no keys/network. The mock LLM produces context-aware Chinese drafts/citations (not random noise); the hash embedder provides lexical similarity so RAG works. `/meta.demo_mode` and SSE `meta.demo_mode` surface the state; the UI labels drafts/answers and search results (demonstration) prominently. Production validation requires `ALLOW_DEMO_MODE=true` to allow mock in `APP_ENV=production`.

**Why**: The system must be testable and demoable without paid keys. A bad demo (error on first AI action) undermines evaluation, but silently fake AI would be deceptive. Deterministic mocks also make tests stable.

## O. Observability: structured logs + Prometheus + trace ids, OTel later

**Decision**: JSON slog logs with request id; Prometheus metrics on the default registry (`/metrics`); request-id ↔ run `trace_id`; per-run trace spans and snapshots stored for replay. OpenTelemetry/export and distributed tracing are not wired.

**Why**: One process and one database don't need a collector to be operable; the brief's required metrics (QPS, latency, provider error rate, token usage, cache hit ratio) and audit traceability are covered. The `trace_id` and span model are compatible with adding OTel spans later.

## P. Testing and release engineering

**Decision**: Memory-backed unit/HTTP tests + Postgres/pgvector integration tests (CI service) + frontend typecheck/generate + Docker image build checks. CI also enforces gofmt/vet. Browser QA is scripted with Playwright screenshots in this environment and included in the release checklist. Migrations are embedded and auto-applied at startup with an advisory lock.

**Why**: The riskiest code is SQL/transactions/pgvector, auth cookies, SSE and streaming persistence; those are tested at the boundaries. Browser QA catches layout/UX issues that types cannot. Docker build checks catch context/copy mistakes, especially for the static nginx bundle.

**Gaps acknowledged**: No load/performance test suite yet; no fully automated Playwright suite in CI (script exists; can be promoted); no blue/green automation. DEPLOYMENT describes the manual production checklist and rolling/blue-green steps.

## Q. What we changed in the original brief

| Brief | Refinement |
|---|---|
| `tenant_id/space_id` claims | Space is the tenant; only `space_id` in claims, personal + team spaces |
| "从中转 Gateway 升级为直连上游" | No gateway service; direct adapters behind ports inside the modular monolith |
| SearxNG + commercial search; URL fetch | Implemented Search API + SSRF-safe URL fetch; crawler explicitly deferred |
| Three cache layers | Two retrieval/embedding caches + durable conversation history + auth/limit state; prompt completion cache deferred with rationale |
| Models: OpenAI/Claude/DeepSeek/Zhipu/Qwen/Volcengine | OpenAI-compatible adapter covers DeepSeek/Qwen/Zhipu/Volcengine; Anthropic native; only OpenAI-compatible embeddings |
| Editor | LaTeX source in CodeMirror 6 behind the wrapper + KaTeX live preview; `content_tex` canonical, legacy `content_md` converted on read; UI talks to wrapper API |
| CSL citations backend | Numbered source markers now; CSL service Phase 2 |
| Async workers | In-process worker with durable status + startup recovery; distributed queue Phase 2 |
| Billing plans/invoices | Quotas + usage ledger + cost; payment/plans Phase 3 |
| Workflows/Agents Phase 2 | Not exposed yet; primitives (runs/traces/tools fields/registrar) ready |
| Email library SMTP/API | SMTP + Resend + dev log drivers implemented |
| AGENTS.md | Repository operating manual with boundaries, security red lines, commands and extension guides |

## S. Reference library & `\cite` formatting (Phase 2 citation slice)

**Decision**: Deliver the reference-manager slice of Phase 2 before workflows: a per-space `references` table + CRUD/search/import/export API (`internal/service/references` for pure BibTeX/CSL-JSON parsing and export), `\cite{key}` completion in the editor, and three built-in bibliography styles (GB/T 7714, APA, IEEE) formatted client-side and applied consistently to live preview, HTML/PDF export and a self-contained `thebibliography` block appended to TeX export. AI compose injects up to 60 reference keys and instructs the model to cite only them with `\cite{key}`. The citation style choice is stored per document in the browser (localStorage), not in the document schema.

**Why**: References are the missing link between "AI writing" and an academic authoring tool, and they pair naturally with the LaTeX editor already shipped. Keeping formatting in the frontend avoids a server round-trip on every keystroke and lets preview/export share one pure module; keeping the server API as metadata + BibTeX/CSL-JSON keeps storage neutral. Deferring full CSL processing keeps the first slice shippable and testable.

**Consequence**: Unsupported CSL styles or complex disambiguation aren't covered; `\cite` labels are pragmatic (numeric `[n]` for GB/T/IEEE, author-year for APA). Adding a full CSL engine later can replace the client formatter without changing the stored reference shape or API contract. **Follow-up**: online *capture* is part of the reference manager, not just manual entry/import — `providers.Literature` adapts Crossref and Semantic Scholar behind fixed-host, bounded-timeout HTTP clients, exposed as `/references/fetch`, `/references/lookup` and `/references/fetch/import` (with per-space DOI/title+year dedupe and key collision suffixes).

## R. Editor: LaTeX source with live preview (supersedes G)

**Decision**: Replace the Lexical rich-text editor with a LaTeX source editor (CodeMirror 6 + legacy `stex` mode) and a live preview pane (browser-side LaTeX subset renderer with KaTeX for math). Persist LaTeX source in `content_tex` (migration `0002`), keep `content_md` for legacy documents and derive an editable LaTeX view on read. Export gains `format=tex`; `md`/`txt` remain for legacy/plain use. AI compose prompts request LaTeX body fragments.

**Why**: The product targets research papers; LaTeX is the format researchers actually use for math, citations and journal submission. A source editor keeps users in control of exact markup, while the preview gives fast feedback without shipping a full TeX distribution. Adding `content_tex` avoids silently reinterpreting existing Markdown bodies.

**Consequence**: Word counts, excerpts and plain export use a LaTeX→plain projection; preview supports a pragmatic subset (sections, paragraphs, lists, quotes, abstract, verbatim, tabular, inline/display math, basic formatting, safe links) and falls back to escaped source for unsupported constructs. PDF/DOCX compilation remains Phase 2. The wrapper API (`getSnapshot`, `getAIContext`, selection/insert commands) is unchanged, so page and copilot logic stay decoupled from the editor engine.
