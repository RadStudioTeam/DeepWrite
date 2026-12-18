# DeepWrite sandbox QA environment (no Docker / no root)

This directory documents and drives the local QA environment that was built inside the
workspace because the sandbox has no root, no Docker, no system PostgreSQL and no browser.
Everything lives under the workspace so it survives environment restarts and never needs
root.

> **Environment restarts stop running processes.** Files persist, but PostgreSQL and any
> dev server must be started again after the sandbox restarts: `scripts/dev-db.sh start`.

## Quick start

```bash
# PostgreSQL 15.18 + pgvector 1.0.0 on 127.0.0.1:5432 (idempotent; initializes on first run)
scripts/dev-db.sh start
scripts/dev-db.sh status
scripts/dev-db.sh psql -c "select extversion from pg_extension where extname='vector';"

# Headless Chromium screenshot (self-configures the environment)
node scripts/qa-screenshot.mjs http://127.0.0.1:3000/ .cache/qa/home.png --full
node scripts/qa-screenshot.mjs http://127.0.0.1:3000/ .cache/qa/home-mobile.png --width 390 --height 844 --full

# Verify the whole QA environment (Chromium launch + render + fonts + Postgres status)
node scripts/qa/check-env.mjs

# Optional: put Go, Playwright CLI, LD_LIBRARY_PATH, fonts, TMPDIR, DATABASE_URL in a shell
. scripts/qa/env.sh
```

Default database URL (matches `scripts/dev-db.sh`):

```
postgres://deepwrite:deepwrite@127.0.0.1:5432/deepwrite?sslmode=disable
```

Role `deepwrite` (password `deepwrite`) owns database `deepwrite`; extension `vector`
is installed in it. Auth is `trust` on loopback only, so the URL works unchanged.

## What is installed where

| Path | Contents |
| --- | --- |
| `.tools/pgroot/` | PostgreSQL 15.18 server/client binaries + pgvector 1.0.0 (`vector.so`, extension SQL). Debian layout, run in place via relocation. |
| `.tools/pgdata/` | PostgreSQL data directory (initialized by `dev-db.sh start`; wiped by `reset`). |
| `.tools/pg.log` | PostgreSQL server log. |
| `.tools/run/` | PostgreSQL Unix socket directory. |
| `.tools/sysroot/` | Shared libraries and fonts extracted from Debian bookworm debs: `libicu72`, `libxml2`, `libreadline8`, Chromium's X/GTK/NSS/Pango/Cairo deps, plus DejaVu/Liberation/Unifont/Noto Color Emoji/Noto CJK fonts and a fontconfig file. |
| `.tools/qa/` | Playwright 1.66.1 (`node_modules/playwright`). |
| `.cache/ms-playwright/` | Chromium 1260 (`chromium-1260` = Chrome for Testing 161.0.8219.4), `chromium_headless_shell-1260`, `ffmpeg-1013`. |
| `.cache/debs/` | Downloaded `.deb`s (PG libraries + sysroot package set). |
| `.cache/qa/` | Default place for QA screenshots/artifacts. |
| `.cache/npm/` | npm cache (default `~/.npm` is not writable in the sandbox). |
| `scripts/dev-db.sh` | PostgreSQL lifecycle: `start`, `stop`, `status`, `reset`, `psql [args]`, `logs`. |
| `scripts/qa-screenshot.mjs` | Headless Chromium screenshot CLI. |
| `scripts/qa/fetch-sysroot-libs.mjs` | Re-resolves + re-extracts Chromium/font deps into `.tools/sysroot` from the Debian package index. |
| `scripts/qa/check-env.mjs` | Environment self-check. |
| `scripts/qa/env.sh` | Shell environment exports. |

No application source, docs, deploy files or root files were touched by this setup.

## PostgreSQL details

- **Version:** PostgreSQL 15.18 (Debian 15.18-0+deb12u1), pgvector 1.0.0.
- **Why 15.18 + pgvector 1.0.0:** the PGDG `postgresql-15-pgvector_1.0.0-1.pgdg12+1`
  binary is built for PG 15.20 (its packaging `Depends` says `postgresql-15 (>> 15.20)`),
  but it loads and works correctly against the already-extracted Debian 15.18 server
  (same major-version ABI). Downloading the 15 MB PGDG server deb was not practical
  (~8 KB/s from `apt.postgresql.org` in this sandbox); Debian's mirror was ~3 MB/s.
  Verified: `CREATE EXTENSION vector`, `extversion = 1.0.0`, cosine distance, HNSW index
  creation all work.
- **JIT:** disabled (`jit = off` in `.tools/pgdata/postgresql.conf`) because
  `libLLVM-14.so.1` is not installed; all queries work, they just run interpreted.
- **Auth:** `initdb --auth=trust --no-locale --encoding=UTF8 -U postgres`; loopback only.
- **reset** deletes `.tools/pgdata` and re-creates role/db/extension; do not run it
  against data you want to keep.
- Server log: `.tools/pg.log`. pgvector/extension regression check:
  `scripts/dev-db.sh psql -c "select '[1,2,3]'::vector <=> '[1,2,4]'::vector;"`.

## Chromium / Playwright details

- Playwright 1.66.1 in `.tools/qa`; Chromium **161.0.8219.4** (revision 1260) in
  `.cache/ms-playwright`, both the full browser and `chromium-headless-shell`.
- Playwright's browsers were downloaded from the npmmirror mirror because
  `cdn.playwright.dev` was very slow here:
  `PLAYWRIGHT_DOWNLOAD_HOST=https://cdn.npmmirror.com/binaries/playwright`.
- Chromium's shared libraries were extracted into `.tools/sysroot` (`LD_LIBRARY_PATH`)
  because none of them are installed system-wide. 58 Debian bookworm packages resolved
  from the dependency closure (including fonts). `libc6`/`libstdc++` etc. are skipped so
  the system versions are never shadowed.
- Chromium runs headless with `--no-sandbox --disable-dev-shm-usage` (required: no user
  namespaces, small `/dev/shm`). `scripts/qa-screenshot.mjs` sets all env vars itself.
- Fonts: DejaVu + Liberation (Latin), Unifont, Noto Color Emoji, Noto Sans/Serif CJK.
  Chinese and emoji render correctly in screenshots (verified). `FONTCONFIG_FILE` points
  at `.tools/sysroot/etc/fonts/fonts.conf`.
- Scratch dirs are redirected into `.cache/` (`TMPDIR`, `XDG_CONFIG_HOME`, `XDG_CACHE_HOME`)
  because `/tmp` is a 256 MB shared tmpfs that has been observed full. The scripts do
  this automatically; if you run Chromium/Playwright yourself, `source scripts/qa/env.sh`.

### Screenshot CLI

```
node scripts/qa-screenshot.mjs <url> <out.png> [options]

  --width <px>            viewport width (default 1440)
  --height <px>           viewport height (default 1000)
  --full                  full scrollable page (default viewport only)
  --wait <ms>             extra settle delay after load (default 800)
  --wait-for <selector>   wait for a CSS selector before screenshotting
  --timeout <ms>          navigation/selector timeout (default 30000)
  --color-scheme <mode>   light | dark
  --no-network-idle       skip the short network-idle wait after load
  --fail-on-error         exit 2 if console/page/request/HTTP errors were seen
  --verbose               print Chromium executable/version
```

It prints the page title, HTTP status, viewport, saved PNG path/size, and lists console
errors, uncaught page errors, failed requests and HTTP >= 400 responses. Exit codes:
0 ok, 1 navigation/screenshot failure, 2 `--fail-on-error` tripped, 3 Playwright missing.
Screenshots are saved relative to the current working directory (parent dirs are created).

Example for a typical SPA check:

```bash
node scripts/qa-screenshot.mjs http://127.0.0.1:3000/ .cache/qa/home.png --full --wait 1200
node scripts/qa-screenshot.mjs http://127.0.0.1:3000/ .cache/qa/home-1440.png --wait-for "main"
```

## Rebuilding / refreshing the environment

Debian mirror `http://deb.debian.org/debian` is fast; `apt-get install` is unavailable
(no root and no apt lists), so debs are fetched by URL and extracted with
`dpkg-deb -x`.

```bash
# 1. Chromium dependency closure + fonts -> .tools/sysroot (idempotent; cached debs)
node scripts/qa/fetch-sysroot-libs.mjs              # or: --print / explicit package names

# 2. Playwright + browsers (if .tools/qa or .cache/ms-playwright are ever lost)
npm --prefix .tools/qa install playwright --cache "$PWD/.cache/npm"
PLAYWRIGHT_BROWSERS_PATH="$PWD/.cache/ms-playwright" \
PLAYWRIGHT_DOWNLOAD_HOST=https://cdn.npmmirror.com/binaries/playwright \
  node .tools/qa/node_modules/playwright/cli.js install chromium chromium-headless-shell

# 3. PostgreSQL (already extracted; only needed if .tools/pgroot is lost)
#    - Debian PG 15.18 debs are in .tools/pg-debs (extract with: dpkg-deb -x <deb> .tools/pgroot)
#    - pgvector 1.0.0: .cache/debs/postgresql-15-pgvector_1.0.0-1.pgdg12+1_amd64.deb
#      (source: https://apt.postgresql.org/pub/repos/apt/pool/main/p/pgvector/)
#      extract with: dpkg-deb -x <deb> .tools/pgroot
#    - missing libs: libicu72, libxml2, libreadline8, libxslt1.1 -> .tools/sysroot
scripts/dev-db.sh reset   # re-init data dir + role/db/vector after refreshing binaries
```

If Chromium ever fails after a change, run `node scripts/qa/fetch-sysroot-libs.mjs` and
`node scripts/qa/check-env.mjs`; missing libraries show up in
`ldd .cache/ms-playwright/chromium-1260/chrome-linux64/chrome | grep 'not found'`.

## End-to-end / browser QA toolkit (added in QA phase 2)

```bash
# 1. API contract smoke: bash + curl + node (no jq). Works against memory or Postgres API.
scripts/smoke.sh                                   # API_URL default http://127.0.0.1:8080 (direct API)
API_URL=http://127.0.0.1:3000 scripts/smoke.sh     # through the web edge (Nuxt dev proxy or nginx)
# 48 assertions direct: health/ready/meta, OTP dev-code login, doc create/version/update,
# /ai/compose SSE, KB note ingest→ready→retrieve, /ai/chat SSE + RAG citations + conversation,
# runs/usage/overview/audit, logout (Set-Cookie clear, old refresh + access tokens → 401).
# Prints PASS/FAIL per check; keeps artifacts under .cache/qa/smoke.* on failure.
# Through the Nuxt dev proxy /healthz+/readyz are HTML (dev proxy only forwards /api): those checks
# are reported as skipped notes and /api/v1/meta validates liveness. The nginx edge proxies both.

# 2. Full browser E2E (Playwright). Needs web app up (dev :3000 or compose edge) and OTP_DEV_MODE=true.
node scripts/e2e.mjs --steps login,shell,knowledge,research,editor,settings,logout
# Steps: login (real OTP via UI), shell (sidebar/nav/dashboard), knowledge (create KB, note + .txt
# upload, wait 已就绪, retrieve), research (KB picker, streamed answer + 引用来源, rename 保存标题,
# reload + ?c= deep link), editor (新建文档, title/content autosave 已保存, 续写 → 插入到文档,
# 版本历史 → 恢复此版本 → 确认恢复, 导出 → Markdown download), settings (新建团队空间 → 创建并进入,
# rename 保存名称, create second user via API, 邀请成员 → 添加成员, switch back), logout (browser
# cookies cleared, /app → /login). Screenshots under .cache/qa/e2e/, logs in .cache/qa/*.log.
# Steps run in the order given; login always runs first. Unique email per run; OTP per-IP limit is
# 120/h (email 5/h, 1/60s), so repeated runs are fine. Failed requests are reported, never hidden.

# 3. Demo account + showcase screenshots for the README.
node scripts/seed-demo.mjs        # seeds demo@deepwrite.local (林知远): 4 docs, 2 KBs × 3 ready
                                  # sources, 2 conversations, compose run, team space + 2 members,
                                  # writes .cache/qa/demo-seed.json. Works against memory or Postgres.
node scripts/qa/showcase.mjs      # logs in via the UI as demo, captures clean 1440x1000 + 390x844
                                  # shots into .cache/qa/final/ (toasts expired first). Waits 62s if
                                  # the seed's OTP login just consumed the per-email cooldown.
# Screenshots: 01-login, 02-dashboard, 03-docs, 04-editor-copilot, 05-knowledge-detail (+full),
# 06-research-chat, 07-usage (+full), 08-settings-team (+full), 09-knowledge-list,
# 10-14 mobile 390 (dashboard/docs/research/editor). docs/screenshots/ holds the README selection.
# A memory-store API restart wipes seeded data — re-run seed-demo then showcase (~2 min including
# the OTP cooldown wait). Postgres mode keeps it.
```

Notes:
- `scripts/seed-demo.mjs` is idempotent for the team space/member accounts but *adds* documents,
  KBs and conversations on each run; restart the memory API (or use a fresh DB) for a clean seed.
- To run `go test -race` (no system gcc here) use `. tools/env.sh && . .tools/cc-env.sh` (zig 0.14.1
  as `CC="zig cc"`; caches under `.cache/zig*`). Verified: full `go test -race -count=1 ./...` passes.
- Postgres suites TRUNCATE all application tables when `TEST_DATABASE_URL` is set. Never point it at
  a DB whose data you care about: `make test-api-pg` now requires an explicit `TEST_DATABASE_URL` and
  refuses to run without one. Create a disposable DB for integration runs (the QA run used
  `deepwrite_qa`, created as postgres with `CREATE EXTENSION vector`).
- `scripts/qa/showcase.mjs` also retries transient "Dev server is unavailable" (503) errors while the
  shared Nuxt dev server restarts; the only console error it normally reports is the expected 429 from
  the first OTP request when it runs within 60s of seeding.
- `.cache/qa/static-review.md` holds the deploy/CI/Makefile review + final re-review; `.cache/qa/final/`
  holds showcase screenshots; `.cache/qa/go-test-race.log` holds the last full test run.
