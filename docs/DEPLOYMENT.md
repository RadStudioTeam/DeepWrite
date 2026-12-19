# Deploying DeepWrite

Three ways to run it, in increasing order of realism:

1. **Zero-dependency local demo** — API with in-memory store + deterministic mock providers, Nuxt dev server separately. Fastest to see the UI; data resets on restart; no mail server needed (OTP code appears in the login response in development).
2. **Local full stack** — `docker compose up --build -d` with Postgres+pgvector, Redis, MinIO, Mailpit, API and web. OTP codes are shown in the UI (the stack runs in `APP_ENV=development`) and delivered to Mailpit. This is the recommended way to explore the complete system.
3. **Production deployment** — your own Postgres+pgvector, Redis, S3/MinIO, SMTP/Resend, real model keys, `APP_ENV=production`, TLS, and a reverse proxy.

The same Go binary and static web bundle are used in all cases; only configuration differs.

## 1. Local demo (no Docker)

Prerequisites: Go 1.27+, Node 24+, npm. (Any Postgres/Redis are optional; memory mode is the default.)

```bash
cp .env.example .env            # defaults: memory store, mock LLM/hash embed/mock search, log mail
npm --prefix apps/web ci        # or: npm install
make dev-api                    # terminal 1 → http://localhost:8080
make dev-web                    # terminal 2 → http://localhost:3000
```

Open http://localhost:3000, enter any email. In development `OTP_DEV_MODE=true`, so the 6-digit code is returned to the login page and displayed under the form; it is also printed by the log mailer. Demo mode is labelled across the UI.

What works in this mode: login, spaces, documents/editor, AI compose (streaming mock drafts), knowledge bases with local file storage and hash embeddings + async ingestion, retrieval, research chat with citations, mock web search, usage/quotas, audit logs, team members. Data lives in memory and disappears on restart.

To use real models without the full stack, set `LLM_PROVIDER=openai`, `LLM_BASE_URL`, `LLM_MODEL`, `LLM_API_KEY` (and optionally `LLM_INPUT_PRICE_PER_MTOK`/`LLM_OUTPUT_PRICE_PER_MTOK`) in `.env`; set `EMBED_PROVIDER=openai` + `EMBED_*` if you want real embeddings. Set `ALLOW_DEMO_MODE=false` to enforce production-style checks. Run `go run ./cmd/api` from `apps/api` or `make dev-api`; the root `.env` is loaded automatically.

## 2. Local full stack with Docker Compose

```bash
cp .env.example .env            # optional; compose has safe local defaults for everything
docker compose up --build -d    # web http://localhost:3000, Mailpit UI http://localhost:8025
docker compose logs -f api
```

Services:

| Service | Image | Purpose | Host exposure |
|---|---|---|---|
| `web` | built from `apps/web/Dockerfile` (nginx) | static SPA + `/api` reverse proxy, SSE unbuffered; `/healthz`+`/readyz` proxied to API, `/metrics` denied at edge | `:3000` |
| `api` | built from `apps/api/Dockerfile` | Go API + migrations at startup | internal only |
| `postgres` | `pgvector/pgvector:pg17` | source of truth + vectors | internal only |
| `redis` | `redis:7-alpine` | OTP/rate limits/caches/concurrency slots | internal only |
| `minio` | `pgsty/minio:RELEASE.2026-08-04T00-00-00Z` | uploaded source files (community build; official MinIO images are no longer anonymously pullable) | internal only |
| `mailpit` | `axllent/mailpit` | captures OTP mail in local dev | UI on `127.0.0.1:8025` |
| `searxng` | `searxng/searxng` | optional self-hosted search (`--profile search`) | UI on `127.0.0.1:8888` |

Notes:

- The compose file intentionally runs `APP_ENV=development` with `OTP_DEV_MODE=true` so first-run login is painless; the OTP code appears in the login UI. Mail is also sent to Mailpit. The container images are production-shaped; only configuration is demo-friendly.
- The API creates the MinIO bucket (`deepwrite`) if missing. API startup applies embedded migrations under an advisory lock. Compose waits for Postgres, Redis, MinIO and Mailpit health before starting the API; the API container restarts if a dependency is not ready.
- Data persists in named volumes `pgdata` and `minio_data`. `docker compose down` keeps them; `docker compose down -v` deletes all data.
- To use a real model, put keys in `.env` and restart the API: `LLM_PROVIDER`, `LLM_BASE_URL`, `LLM_MODEL`, `LLM_API_KEY`, etc. To use real embeddings, also switch `EMBED_PROVIDER=openai`; existing chunks built with the hash embedder will no longer match and must be re-ingested (delete/re-add sources or create a new KB). This is expected.
- Optional web search: `docker compose --profile search up -d searxng`, then set `SEARCH_PROVIDER=searxng` in `.env` (compose defaults `SEARXNG_URL=http://searxng:8080`) and restart the API. SearxNG's JSON API is enabled by `deploy/searxng/settings.yml`; change the `secret_key` in that file for anything beyond local use. Alternatively set `SEARCH_PROVIDER=serper` + `SERPER_API_KEY`.
- To test a production-like configuration locally, set in `.env`: `APP_ENV=production`, `OTP_DEV_MODE=false`, `MAIL_DRIVER=smtp` (compose already sets SMTP to Mailpit), `COOKIE_SECURE=false` (HTTP localhost), `APP_PUBLIC_URL=http://localhost:3000`, a fresh 32+ char `JWT_SECRET`, and real provider keys; set `ALLOW_DEMO_MODE=false`. Then the login code must be read from Mailpit. Note that `MAIL_DRIVER` is pinned to `smtp` and `SMTP_HOST=mailpit` by the compose file; override those in compose or use a production compose overlay for real mail.
- `TRUSTED_PROXIES` in compose trusts private Docker networks so client IPs come from nginx. If you expose the API directly, restrict `TRUSTED_PROXIES` and do not publish the API port.
- The demo compose uses floating minor/`latest` tags for convenience where noted (Postgres/Redis majors are pinned; the MinIO community build is pinned to a release tag because official MinIO images are no longer anonymously pullable). For production, pin every image by digest — especially nginx/Mailpit/SearxNG and your own S3/MinIO service — and re-run the stack smoke test when upgrading.

## 3. Production deployment

### 3.1 Topology

```
Internet → TLS terminator / reverse proxy (Caddy, nginx, cloud LB)
             ├── /            → web (nginx serving SPA, port 80)
             └── /api/        → API (Go, :8080)      [SSE: proxy_buffering off, read timeout ≥ 300s]
                                   ├── Postgres 16/17 + pgvector
                                   ├── Redis 7
                                   ├── S3 or MinIO
                                   ├── SMTP relay or Resend
                                   └── LLM / embedding / search upstreams
```

- Keep the API on a private network. Only the web/edge is public. The shipped edge proxies `/healthz` and `/readyz` to the API and returns 404 for `/metrics`; add your own authenticated metrics scrape/proxy if you need Prometheus from outside. If you use a different edge, replicate this: never expose `/metrics` publicly, and route readiness checks to the API (not to a static 200).
- TLS terminates at your edge. Set `APP_PUBLIC_URL` to the public HTTPS origin and `COOKIE_SECURE=true`. `CORS_ALLOWED_ORIGINS` can just be the public origin.
- If the public origin differs from `APP_PUBLIC_URL`, add it to `CORS_ALLOWED_ORIGINS` and set `APP_PUBLIC_URL` correctly. The Origin/CSRF allow-list is derived from both.
- `client_max_body_size` must be ≥ `QUOTA_MAX_UPLOAD_BYTES`; the API returns a JSON 413 above the quota. Keep `proxy_request_buffering off` for uploads if nginx sits in front of the API (the shipped nginx config proxies `/api` with request buffering off).
- SSE requires `proxy_buffering off`, `gzip off` for `/api`, and a read timeout of at least the LLM timeout (300s in the shipped config).

### 3.2 Required production configuration

Start from `.env.example` and set at least:

```dotenv
APP_ENV=production
APP_PUBLIC_URL=https://write.example.edu
APP_TIMEZONE=Asia/Shanghai
ALLOW_DEMO_MODE=false

STORE_MODE=postgres
DATABASE_URL=postgres://deepwrite:<strong-password>@postgres:5432/deepwrite?sslmode=require
CACHE_DRIVER=redis
REDIS_URL=redis://:<password>@redis:6379/0
STORAGE_DRIVER=s3
S3_ENDPOINT=s3.example.internal:9000      # or MinIO/S3 endpoint
S3_ACCESS_KEY=...
S3_SECRET_KEY=...
S3_BUCKET=deepwrite
S3_REGION=us-east-1
S3_USE_SSL=true

JWT_SECRET=<openssl rand -hex 32>
COOKIE_SECURE=true
OTP_DEV_MODE=false
OTP_TTL=10m

MAIL_DRIVER=smtp                          # or resend
SMTP_HOST=smtp.example.edu
SMTP_PORT=587
SMTP_TLS=starttls
SMTP_USERNAME=...
SMTP_PASSWORD=...
MAIL_FROM=no-reply@write.example.edu
MAIL_FROM_NAME=DeepWrite
# or: MAIL_DRIVER=resend + RESEND_API_KEY=re_...

LLM_PROVIDER=openai
LLM_BASE_URL=https://api.deepseek.com/v1
LLM_MODEL=deepseek-chat
LLM_API_KEY=sk-...
LLM_INPUT_PRICE_PER_MTOK=0.27
LLM_OUTPUT_PRICE_PER_MTOK=1.10

EMBED_PROVIDER=openai
EMBED_BASE_URL=https://api.openai.com/v1
EMBED_MODEL=text-embedding-3-small
EMBED_API_KEY=sk-...
EMBED_DIMENSIONS=1536
EMBED_INPUT_PRICE_PER_MTOK=0.02

SEARCH_PROVIDER=searxng
SEARXNG_URL=http://searxng:8080
# or SEARCH_PROVIDER=serper + SERPER_API_KEY=...
```

Production validation fails fast on: missing/short or sample/demo `JWT_SECRET`, `OTP_DEV_MODE=true`, `MAIL_DRIVER=log` with OTP dev off, any demo provider (`LLM_PROVIDER=mock`, `EMBED_PROVIDER=hash`, `SEARCH_PROVIDER=mock`) or memory store without explicit `ALLOW_DEMO_MODE=true`, missing provider keys/base URLs for selected providers, missing S3/Redis/Postgres settings, and invalid timezones. `ALLOW_DEMO_MODE=true` in production is an explicit "this is a demo" decision; do not use it for real users. If web search is not needed, you still must configure a real search provider or explicitly opt into demo mode — the research toggle would otherwise return synthetic results.

### 3.3 Providers

**OpenAI-compatible LLM** (`LLM_PROVIDER=openai`): any endpoint implementing `POST {base}/chat/completions` with SSE streaming.

| Vendor | `LLM_BASE_URL` | Model example |
|---|---|---|
| OpenAI | `https://api.openai.com/v1` | `gpt-4o-mini` |
| DeepSeek | `https://api.deepseek.com/v1` | `deepseek-chat` |
| Qwen (DashScope compatible) | `https://dashscope.aliyuncs.com/compatible-mode/v1` | `qwen-plus` |
| Zhipu (BigModel) | `https://open.bigmodel.cn/api/paas/v4` | `glm-4-plus` |
| Volcengine Ark | `https://ark.cn-beijing.volces.com/api/v3` | your endpoint/model id |

Model IDs and pricing change; check the vendor's current docs and set the per-million-token prices used for cost reporting. Unknown prices default to 0.

**Anthropic** (`LLM_PROVIDER=anthropic`): native `/v1/messages` streaming; set `LLM_API_KEY`, `LLM_MODEL`, optional `LLM_BASE_URL`.

**Embeddings**: `EMBED_PROVIDER=openai` uses any OpenAI-compatible `/embeddings` endpoint. Models with configurable dimensions (e.g. `text-embedding-3-small`) can set `EMBED_DIMENSIONS`; use the same embedding model consistently per KB. Changing providers/models makes old chunks unsearchable (dimension/model mismatch) until re-ingested; the API degrades gracefully (it filters by dimension) rather than erroring. `EMBED_PROVIDER=hash` is for demos/tests only.

**Search**: `SEARCH_PROVIDER=searxng` requires JSON output enabled and `SEARXNG_URL`. `serper` uses `SERPER_API_KEY`. URL fetching (for KB URL sources) always goes through the built-in SSRF-safe fetcher regardless of search vendor; it blocks private/internal addresses at dial time and limits redirects/size/timeout. Do not replace it with a naive fetch.

**Literature metadata (文献库抓取)**: the reference library queries the fixed Crossref and Semantic Scholar public APIs from the API process (outbound HTTPS required). `LITERATURE_TIMEOUT` defaults to `12s`; optional `CROSSREF_MAILTO` enrols in Crossref's polite pool and `SEMANTIC_SCHOLAR_API_KEY` raises Semantic Scholar rate limits. No configuration is required for local development; if outbound access is restricted, the fetch/search endpoints return `502 literature_unavailable` while manual entry and BibTeX/CSL-JSON import remain usable.

**Torch/self-hosted LLMs**: any OpenAI-compatible server (vLLM, Ollama with `/v1`, LiteLLM) works by pointing `LLM_BASE_URL` at it. Embeddings from Ollama/TEI need an OpenAI-compatible `/embeddings` endpoint or an adapter (Phase 2).

### 3.4 Database

- Use PostgreSQL 16/17 with the `vector` extension available. Managed offerings: create the extension (or ensure your DB user may `CREATE EXTENSION IF NOT EXISTS vector` once); migrations are embedded in the API image and run at startup.
- Migration files are `apps/api/migrations/*.sql`, applied in order inside transactions with an advisory lock. To apply manually, run a one-shot API container with the same env (it migrates then listens) or call `postgres.Migrate` from a small Go program; auto-migrate at startup is the MVP path. For zero-downtime releases, run migrations as a pre-deploy job while keeping migrations backward compatible (add columns/tables first, remove later).
- Backups: nightly `pg_dump`/base backup + WAL archiving; test restore. Object storage (source files) should be backed up/replicated separately. Losing the DB loses documents, KB index, runs and usage; losing files loses originals but not extracted chunks.
- Usage/audit/runs grow with traffic. Plan retention/archival for `runs` snapshots and `audit_logs` (e.g. move snapshots to object storage, partition by month).
- Connection pools: the API uses pgxpool defaults scaled to the instance; size per replica and database limits. Use one API replica for the MVP; see scaling below.

### 3.5 Email

OTP is the only email in the MVP. For production use SMTP (university relay, SES SMTP, etc.) or Resend. DNS: SPF/DKIM/DMARC for the From domain; test deliverability to major Chinese mail providers. OTP request rate limits: 1/60s and 5/hour per email, plus per-IP caps; `429` carries Retry-After. If mail delivery fails, the API returns 503 and invalidates the code so the user can retry.

### 3.6 Observability and SLOs

- Logs: JSON to stdout; ship to your platform. Request logs contain `request_id`, method, path (not query), status, duration, user/space when authenticated. Never secrets/OTP/prompts.
- Metrics: scrape `http://api:8080/metrics` internally. Watch HTTP 5xx rate, p95/p99 latency on `/ai/*`, provider error rate, token usage, RAG cache hit ratio, OTP failures. Suggested starting alerts: 5xx > 1% for 5 min; AI provider errors > 10% for 5 min; Postgres connection saturation; Redis down; p95 `/ai/compose` > 30s.
- Traces/audit: use `X-Request-ID` from access logs and `runs.trace_id` to correlate; `/runs/:id` shows spans and snapshots for a user request. Audit logs are available to space owners/admins via API/UI settings. There is no OpenTelemetry exporter yet; adding one is a Phase 2 improvement.
- Health: `/healthz` is liveness (no dependencies), `/readyz` checks store/cache; route healthchecks/readiness to them.

### 3.7 Scaling path

- **One API process** handles ingestion with an in-process worker. For multiple replicas, first make ingestion a shared-queue job (durable queue such as River on Postgres or Redis Streams) and run dedicated workers. Source status and job payloads are already modeled. Do not scale API replicas while relying on the in-process queue for ingestion; duplicates are possible.
- Redis is already required for shared OTP/rate-limit/cache/concurrency state when replicas > 1 (`CACHE_DRIVER=redis`). Memory cache is per process.
- At larger KB sizes, fix the embedding dimension per deployment, add `vector(1536)` + HNSW, and optionally move to Qdrant/Milvus behind a retrieval port. Query caching and source-level invalidation are in place.
- Static web assets can be served from a CDN; the nginx `/api` proxy should remain same-origin, or configure CORS + cookie domain appropriately if the API is on a subdomain.

## 4. CI/CD and release process

GitHub Actions (`.github/workflows/ci.yml`):

- **api**: gofmt, `go vet`, golangci-lint (v2 config in `apps/api/.golangci.yml`), `go test -race ./...` with a `pgvector/pgvector:pg17` service (`TEST_DATABASE_URL`), build binary, HTTP smoke test.
- **web**: `npm ci`, `nuxt typecheck`, unit tests (`npm test --if-present`), `nuxt generate`, assert `index.html`.
- **docker**: build API and web images, `docker compose config -q`.

Release:

1. Merge to `main` after green CI; tag `vX.Y.Z`.
2. Build/push `api` and `web` images pinned to the tag. Web image embeds the static bundle, so build it from that tag; API config is runtime env.
3. Back up DB, then run migrations (auto on API start or pre-deploy job). Migrations must be backward compatible for rolling updates.
4. Roll API instances first (readiness via `/readyz`), then web. For zero-downtime: two API instances behind the proxy, or blue/green at the reverse proxy. Keep old image for rollback; migrations are forward-only (rollback = deploy previous binary if schema remains compatible).
5. Smoke test the login → compose → KB ingest → chat path on the new release; check metrics/logs. Roll back image if 5xx/provider errors spike.

Local test commands are in `AGENTS.md`. A browser smoke pass can use the Playwright tooling described in `scripts/qa/README.md`; screenshots are for QA, not committed.

## 5. Security checklist before going live

- [ ] `APP_ENV=production`, strong unique `JWT_SECRET` (rotate with care: rotating logs everyone out), `COOKIE_SECURE=true`, TLS everywhere, HSTS at the edge.
- [ ] `OTP_DEV_MODE=false`, real mail configured and deliverability tested, SPF/DKIM/DMARC set.
- [ ] `ALLOW_DEMO_MODE=false`, real LLM/embed/search configured, pricing set so usage costs are meaningful.
- [ ] Postgres/Redis/MinIO credentials strong and not default; network isolation; no public DB ports; Redis auth/TLS as appropriate.
- [ ] Edge denies `/metrics` publicly; API not exposed directly; `/healthz` and `/readyz` accessible only to the LB.
- [ ] S3 bucket private, least-privilege credentials, SSE at rest; upload size cap consistent across nginx/API/quota.
- [ ] Egress restricted to required provider/search hosts; SSRF fetcher is used for all URL imports.
- [ ] Audit review ownership assigned; alerting on auth failures/provider errors/5xx; retention policy for logs/runs/audit and backups.
- [ ] Privacy/compliance review for student/teacher data and uploaded content; data-residency requirements; DPAs with providers; user-visible terms/privacy pages (not part of this MVP).
- [ ] Rate limits and quotas sized; consider a WAF/bot protection at the edge for OTP and AI endpoints.
- [ ] Team space membership review: owners can remove members; removed members lose access immediately; last owner cannot be removed. Role changes are re-checked per request.

## 6. Sandbox QA notes (this repository's build environment)

The environment used to build this MVP lacks Docker/root, so verification used:

- `scripts/dev-db.sh` — local PostgreSQL 15 + pgvector extracted under `.tools/` (start/stop/status/reset/psql).
- `scripts/qa-screenshot.mjs` — Playwright Chromium screenshot helper (configures fonts/libs/temp dirs automatically). See `scripts/qa/README.md`.
- `scripts/qa/check-env.mjs` — verifies DB, Chromium, fonts, env.

These are development/QA helpers, not required for deployment. The Docker images/compose could not be executed inside that sandbox (no Docker daemon); they are validated by the GitHub Actions `docker` job, which builds and boots the full stack (Postgres/pgvector, Redis, the community MinIO build, Mailpit, API and web/nginx) and runs the HTTP smoke test through the edge. Run `docker compose up --build -d` locally to reproduce.
