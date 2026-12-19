<div align="center">

# DeepWrite

### 研究与写作，在同一张纸上发生。

面向高校教师、研究者与团队的一体化 **AI 写作 · 文献知识库（RAG）· 研究工作台**。

Go 1.27 · Gin · PostgreSQL + pgvector · Redis · MinIO/S3 · Nuxt 4 · CodeMirror 6 · KaTeX · LaTeX

</div>

---

DeepWrite 把研究工作里最常被割裂的四件事收进一个工作台：**读文献、管知识、做研究、写成稿**。它不是一个套壳聊天框：每段 AI 生成都可以基于你指定的知识库与联网检索结果，附上可点击的来源；每次生成都留下 run、trace、token 与成本记录；每个空间都有独立的配额、审计与成员权限。

本仓库是可直接运行的 **MVP 实现**：Phase 0 工程底座 + Phase 1 核心闭环（认证、空间、写作、RAG 知识库、研究对话、配额与用量、审计）已经落地；Phase 2 已率先交付**文献库与引用**（BibTeX / CSL-JSON 导入导出、`\cite` 补全、GB/T 7714 / APA / IEEE 参考文献表，接入预览与导出），工作流/Agent 与 DOCX 导出仍为后续阶段，Phase 3（计费、企业能力）预留了清晰的扩展点。没有用假页面冒充未完成的功能——路线图与边界见下文。

## 界面预览

<!-- 截图由真实运行的本地实例经 headless Chromium 捕获；路径见 docs/screenshots/ -->
![DeepWrite 工作台](docs/screenshots/dashboard.png)

| 编辑器 + AI 写作助手 | 研究助手（RAG + 引用） |
| --- | --- |
| ![编辑器](docs/screenshots/editor.png) | ![研究助手](docs/screenshots/research.png) |

| 知识库与来源处理 | 登录 |
| --- | --- |
| ![知识库](docs/screenshots/knowledge.png) | ![登录](docs/screenshots/login.png) |

> 更多界面：[文档列表](docs/screenshots/docs.png)。截图来自演示账号 `demo@deepwrite.local` 与脚本生成的示例内容。启动服务后可以复现：`node scripts/seed-demo.mjs`（写入演示空间、文档、知识库、对话与运行记录），再运行 `node scripts/qa/showcase.mjs` 重新捕获截图；详细说明见 [scripts/qa/README.md](scripts/qa/README.md)。

## 已经可以做什么

### 写作
- **LaTeX 编辑器**封装在独立组件层：CodeMirror 6 源码编辑（语法高亮、行号、章节/列表/引用/公式工具栏、撤销/重做、快捷键，以及 `\` 触发的命令/片段补全、`\begin{` 触发的环境补全与 `\cite{` 触发的文献键补全，公式环境内自动优先数学命令），右侧 KaTeX 实时预览标题、列表、公式、表格、引用与自动生成的参考文献表（GB/T 7714 / APA / IEEE）；正文以 LaTeX 源码（`content_tex`）保存，旧 Markdown 文档打开时自动转换为可编辑的 LaTeX 视图。
- **文献库与引用**：按空间管理参考文献（手动新建/编辑/删除、搜索），支持**在线抓取**（DOI 解析，或关键词同时检索 Crossref / Semantic Scholar，勾选多条一键导入并按 DOI / 题名+年份去重）、BibTeX 与 CSL-JSON 导入导出；文档页「引用」面板可切换样式并一键插入 `\cite{键名}`；AI 写作会注入文献库键名，要求只引用真实条目。
- **AI 写作动作**：续写、改写、润色、生成提纲、自定义指令；可结合选中的知识库与联网检索结果。流式输出可随时停止；草稿可插入光标、替换选区、重新生成或放弃，输出为可直接插入的 LaTeX 片段。
- **有据可依**：生成时注入编号来源，草稿下方展示引用来源（标题、摘要、链接），可把 `[n]` 引用标记插入正文；演示模式有清晰标识。
- **写作过程可回溯**：自动保存、版本历史、恢复旧版本、LaTeX/TXT 导出（旧 Markdown 文档保留 .md 导出）；每次 AI 调用记录 run/trace、token、成本与延迟。
- 侧边 AI 助手与正文解耦：CodeMirror 与 LaTeX 渲染的细节不进入业务代码，替换编辑器内核只需改封装层。

### 阅读与知识库（RAG）
- 导入 **PDF、DOCX、Markdown、TXT、HTML、CSV、网页链接、手写笔记**；PDF 仅提取文本层，扫描件会给出明确失败提示（不做 OCR）。
- 异步处理流水线：提取 → 规范化 → 分块（约 900 字符，120 重叠）→ 批量嵌入 → 原子写入 pgvector → 状态 `pending/processing/ready/failed`；启动时恢复未完成任务，失败可重试、可删除。
- **检索测试面板**：直接查看 top-k 片段、相似度分数、延迟与缓存命中；「研究助手」与「AI 写作」都复用同一检索链路。
- 向量与文本分离存储；pgvector 余弦检索按空间、知识库、来源状态与向量维度过滤；更换嵌入模型不会导致查询报错，重新导入即可。
- 上下文缓存：查询嵌入缓存（10 分钟）、RAG 检索缓存（5 分钟，知识库变更即失效）；每次生成都有可审计的 trace/snapshot，而不是靠缓存冒充上下文。

### 研究助手
- 多轮对话、流式回答、停止生成、知识库多选、联网检索开关、编号引用卡片、对话列表/重命名/删除，`/app/research?c=<id>` 可深链。
- 对话历史持久化在 Postgres；回答引用来源、上下文与运行记录可追溯。
- 联网能力是可插拔的 **Search API**：SearxNG（推荐自建）、Serper、或演示 mock；用户提供的 URL 走独立的 SSRF 安全抓取链路，不是爬虫。

### 多租户与运营
- **空间即租户**：个人空间 + 团队空间；`owner/admin/member` 角色；成员增删改、即时生效的权限校验；个人空间不可加成员，最后一位 owner 不可移除。
- **邮箱 OTP 登录**：SMTP / Resend / 开发 log 驱动；6 位验证码、10 分钟有效、单次使用、错误次数限制、重发与频率限制；首次登录原子创建用户 + 个人空间。
- **会话安全**：15 分钟 JWT access + 30 天可轮换 refresh，双 HttpOnly Cookie（refresh 仅限 `/api/v1/auth` 路径）；刷新即吊销旧会话；Origin/CSRF 校验；不在 JS 中保存 token。
- **配额与用量**：按空间计算自然月 token 用量；文档数、知识库数、来源数、上传大小、并发生成、AI 请求速率均可限制；超额在生成开始前拒绝（`402`）。
- **成本台账**：每次 LLM/嵌入调用写入 `runs` 与 `billing_usage`；按配置的每百万 token 单价估算美元微单位成本；仪表盘与用量页展示。
- **审计日志**：登录、空间/成员、文档、知识库、来源、AI 调用等操作留痕（不含正文、提示词与验证码）；owner/admin 可查。
- **可观测性**：JSON 结构化日志（request/trace id，不含密钥/Cookie/OTP）；Prometheus 指标（HTTP、Provider、token、缓存命中）；健康检查 `/healthz`、`/readyz`；运行 trace spans 与输入/输出快照。

### 演示模式（无需任何 API Key）
`LLM_PROVIDER=mock`、`EMBED_PROVIDER=hash`、`SEARCH_PROVIDER=mock` 时，DeepWrite 可以完全离线体验全部流程：确定性但贴合上下文的 mock 模型会生成中文草稿并引用来源；本地 n-gram 哈希嵌入让 RAG 真正可检索；mock 搜索返回明确标注的演示结果。`/meta`、SSE `meta` 与界面都会显式提示「演示模式」，避免把模拟输出误认为真实模型结果。测试与本地评测大量使用这一模式；生产环境必须显式指定 `ALLOW_DEMO_MODE=true` 才能启用。

## 快速开始

### 方式 A：Docker 全栈（推荐首次体验）

需要 Docker + Docker Compose。无需 API Key。

```bash
docker compose up --build -d
# 打开 http://localhost:3000
# 邮件查看：http://localhost:8025（Mailpit）
```

- 登录：输入任意邮箱 → 点击「发送验证码」。本地/演示栈默认 `OTP_DEV_MODE=true`，验证码会直接显示在登录页（同时也会发到 Mailpit），随后点「填入验证码」并登录。
- 演示模式：默认 `LLM_PROVIDER=mock`，可见界面的「演示模式」标识；数据存于 Postgres + pgvector，文件存于 MinIO，缓存/OTP 在 Redis。
- 可选自建搜索：`docker compose --profile search up -d searxng`，然后设置 `SEARCH_PROVIDER=searxng` 并重启 API。
- 停止：`docker compose down`（保留数据；`down -v` 会清空数据）。
- 端口：Web `3000`；Mailpit UI `8025`；可选 SearxNG `8888`。API 与数据库只在内网暴露。

> 该 compose 默认以 `APP_ENV=development` 运行，以便登录页直接显示验证码；它适合本地演示与验收。面向真实用户的配置见 [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)，其中包含生产校验、TLS、SMTP、真实模型与安全清单。

### 方式 B：本地开发（无需 Docker）

需要 Go 1.27+、Node 24+、npm。

```bash
cp .env.example .env
npm --prefix apps/web ci
make dev-api     # 终端 1：API → http://localhost:8080（默认内存存储 + mock 模型）
make dev-web     # 终端 2：Web → http://localhost:3000（代理 /api → :8080）
```

默认是开发/演示配置：OTP 验证码显示在登录页；数据保存在内存中，重启后清空；上传文件写到 `.data/storage`。要接真实模型，编辑 `.env` 中的 `LLM_*`（以及可选的 `EMBED_*`），重启 API 即可。要接本地 PostgreSQL，设置 `STORE_MODE=postgres` 与 `DATABASE_URL`；若没有系统 Postgres，可用 `docker compose up -d postgres`，或在构建沙箱中使用 `scripts/dev-db.sh`。

### 方式 C：使用真实模型

以 DeepSeek 为例（任何 OpenAI 兼容接口均可）：

```dotenv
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
SEARCH_PROVIDER=searxng        # 或 serper + SERPER_API_KEY
SEARXNG_URL=http://localhost:8888
```

Anthropic 使用 `LLM_PROVIDER=anthropic`。完整的环境变量、厂商示例、嵌入维度/重新导入说明、邮件与部署说明见 [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)。

## 架构一图流

```mermaid
flowchart LR
  SPA["Nuxt 4 SPA<br/>写作 · 知识库 · 研究助手"] -->|same-origin /api| NGINX["nginx / edge"]
  NGINX --> API["Go API（模块化单体）<br/>httpapi core + aiapi module"]
  API --> PG[("PostgreSQL + pgvector")]
  API --> REDIS[("Redis")]
  API --> S3[("MinIO / S3")]
  API --> LLM["LLM API"]
  API --> EMB["Embedding API"]
  API --> SEARCH["SearxNG / Serper"]
```

- **分层单向依赖**：`domain ← repo/providers/infra ← service ← httpapi ← aiapi ← bootstrap ← cmd/api`；没有 `pkg/` 下沉帝国，也没有 `internal/httpapi` 依赖 `aiapi` 的反向引用（模块通过 `RouteRegistrar` 挂载）。
- **能力层可插拔**：LLM / Embedding / Search 各自独立接口与适配器；OpenAI 兼容适配器覆盖 DeepSeek、通义、智谱、火山等；存储支持本地与 S3/MinIO；缓存支持内存与 Redis；向量检索通过 `Store` 端口。
- **异步处理**：上传/网页/笔记 → 持久化来源状态 → 内嵌 worker 池 → 启动恢复；未来换共享队列不改编排逻辑。
- **异步生成**：`/ai/compose` 与 `/ai/chat` 使用 SSE：`meta → delta* → done|error`；退出前完成 run/usage/消息/审计落库；客户端断开时及时取消并释放并发槽。
- 这样做的取舍、与最初设想的差异（空间即租户、缓存收敛、为何暂不做爬虫/工作流/CSL/BYOK）见 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) 与 [docs/DECISIONS.md](docs/DECISIONS.md)。

## 技术栈

| 层 | 选型 | 说明 |
| --- | --- | --- |
| Web | Nuxt 4.7（SPA）、Vue 3.5、TypeScript、CodeMirror 6、KaTeX、lucide-vue-next | 打包为静态 SPA；nginx 反向代理 `/api`；Noto Serif/Sans SC 本地字体 |
| API | Go 1.27、Gin 1.12、pgx v5、go-redis v9、MinIO Go SDK、JWT v5 | 单一可部署二进制；模块化单体；Prometheus 默认注册表 |
| 数据库 | PostgreSQL 16/17 + pgvector（compose 使用 `pgvector/pgvector:pg17`） | 业务表 + 向量；嵌入列不固定维度，按 `vector_dims` 过滤 |
| 缓存 | Redis 7（或内存，开发） | OTP、限流、并发槽、查询嵌入缓存、RAG 缓存 |
| 对象存储 | MinIO / S3（或本地目录，开发） | 仅存原始上传文件，数据库保存 key |
| 邮件 | SMTP（Mailpit 本地）、Resend API、开发 log | 仅 OTP 邮件 |
| 搜索 | SearxNG（自建，JSON API）、Serper、mock | 默认 mock，生产接 SearxNG/Serper |
| 测试 | go test -race、Postgres 集成测试、Nuxt typecheck/generate、Playwright QA 脚本 | 详见「验证」 |
| 部署 | Docker 多阶段构建、docker compose、GitHub Actions | 生产清单与扩缩容路径见文档 |

## 目录结构

```
apps/api/                  Go API（见 AGENTS.md 的完整地图）
  cmd/api/                 进程入口（只做启动/退出）
  cmd/migrate/             显式迁移命令（启动时也会自动迁移）
  internal/domain/         领域实体（无内部依赖）
  internal/repo/           Store 端口；memory/ 与 postgres/ 两套实现
  internal/providers/      LLM / Embedding / Search 端口与适配器
  internal/infra/          cache, mailer, storage, queue
  internal/service/        auth, rag, writing, extract
  internal/httpapi/        核心 HTTP：auth/spaces/usage/runs/overview/audit/meta + 中间件
  internal/aiapi/          AI 模块：documents/knowledge/ai/conversations
  internal/bootstrap/      装配与生命周期
  migrations/              嵌入式 SQL 迁移
apps/web/                  Nuxt SPA
  app/pages/               /, /login, /app, /app/docs, /app/knowledge, /app/research, /app/usage, /app/settings
  app/components/          layout, ui, dashboard, editor, copilot, knowledge, research, auth
  app/composables/         useAuth, useApi, useToast, useRuntimeMeta
  app/assets/css/main.css  设计令牌与共享样式
deploy/                    nginx.conf, searxng/settings.yml
docs/                      API, ARCHITECTURE, DECISIONS, DEPLOYMENT, screenshots/
scripts/                   dev-db.sh, smoke.sh, QA/Playwright 工具
docker-compose.yml         本地/演示全栈
AGENTS.md                  工程规范（人类与 coding agent 必读）
```

## 验证

以下结果来自本仓库开发环境的实际运行（2026-12-18，Asia/Shanghai）。可复现命令见 [AGENTS.md](AGENTS.md) 与 [scripts/qa/README.md](scripts/qa/README.md)。

| 检查 | 结果 |
| --- | --- |
| 后端测试（`go test -race -count=1 ./...`，含真实 PostgreSQL 15 + pgvector 1.0.0 集成测试） | **全部通过**：18 个有测试的包，189 个 Test 函数及子测试；`go vet` 干净，`gofmt` 无差异，`golangci-lint run` 0 issues |
| 后端主要覆盖 | auth（OTP/HMAC/限流/单次消费/刷新轮换/会话绑定/RBAC）、HTTP 中间件/CORS/Origin/审计、文档版本与 409、Postgres 迁移/事务/乐观锁/pgvector 检索/用量时区、知识库导入（txt/md/html/docx/pdf/GB18030）、SSE 生成与取消、配额/并发/限流、Provider 适配器（OpenAI/Anthropic/embed/search）与熔断重试、SSRF 抓取拦截、队列恢复、存储安全 |
| API 冒烟（`scripts/smoke.sh`，OTP→文档→AI SSE→知识库→检索→对话→用量→审计→登出） | **48/48 通过**（内存存储与 Postgres 模式各跑通一次；登出后旧 access token 立即 401） |
| 浏览器深度 E2E（`scripts/e2e.mjs`，真实 UI + 真实 API + 演示模型） | **34/34 通过**，0 console error / 0 page error / 0 failed request：登录、文档创建与自动保存、AI 续写并插入、版本历史与恢复、导出、知识库创建、笔记与文件导入、检索、研究对话流式回答与引用、重命名、刷新/深链恢复、团队空间创建/重命名/邀请成员、登出 |
| 浏览器单元测试（Vitest） | **39/39 通过**（格式化、编辑器请求构造/校验/字数、LaTeX 投影与预览渲染/工具栏编辑/命令与环境补全、上传/URL/表单校验、标题/引用渲染辅助） |
| 前端构建 | `npm run typecheck` 0 errors；`npm run generate` 生成 10 条路由静态输出（含 198 个本地字体分片，约 12 MB） |
| 视觉验收 | 16 张干净截图（1440×1000 与 390×844）由真实实例捕获，见上；页面无横向溢出 |
| 部署产物 | 本构建沙箱没有 Docker daemon，未在本地拉起；已由 GitHub Actions CI 实际验证：API 竞态测试 + 冒烟、Web 类型检查/单测/构建、Docker 镜像构建，以及 **Docker Compose 全栈 + nginx 入口的端到端冒烟** 全部通过（见 [Actions](https://github.com/RadStudioTeam/DeepWrite/actions)）。本地可运行 `make docker-up` 复现 |
| 真实上游 | 未配置真实 LLM 密钥做在线调用（适配器用 httptest/假 SSE 测试）；真实 URL 抓取（Example Domain）与失败重试已在浏览器里走通；SearxNG/Serper、Redis、S3/MinIO 与 SMTP 的真实服务连接只能在 Compose/生产环境验证，本环境分别用内存/本地实现与模拟服务覆盖了业务语义 |

```bash
# API：单元/HTTP 测试 + Postgres 集成测试（TEST_DATABASE_URL 指向带 pgvector 的库）
cd apps/api
go test -race ./...
TEST_DATABASE_URL='postgres://deepwrite:deepwrite@127.0.0.1:5432/deepwrite?sslmode=disable' go test -race -count=1 ./...

# Web：单元测试 + 类型检查 + 静态构建
cd apps/web
npm test
npm run typecheck
npm run generate

# 运行中的 API 冒烟（OTP→文档→AI→知识库→检索→对话→用量/审计）
API_URL=http://127.0.0.1:8080 bash scripts/smoke.sh

# 浏览器端到端（需要 web :3000 与开启 OTP_DEV_MODE 的 API）
node scripts/e2e.mjs --steps login,shell,knowledge,research,editor,settings,logout --strict
```

> 备注：GitHub 上的 CI 同样包含 `go test -race`、golangci-lint、前端测试/构建与 Docker Compose 全栈冒烟，当前 `main` 已全绿。本沙箱没有系统 C 编译器；QA 用自带的 Zig `cc`（`.tools/cc-env.sh`）解锁了 `-race`。普通开发机只需安装 gcc/clang 即可。本地冒烟需要 API 处于开发模式并返回 `dev_code`（见 [docs/API.md](docs/API.md)）。

## 路线图

| 阶段 | 内容 | 状态 |
| --- | --- | --- |
| Phase 0 工程底座 | Monorepo、AGENTS.md、配置加载与强校验、Auth（OTP + JWT + 刷新轮换）、邮件驱动、Provider 接口、CI/Docker/文档 | ✅ 已完成 |
| Phase 1 MVP 闭环 | 编辑器 + AI 改写/续写/润色/提纲、知识库导入→分块→嵌入→检索→引用、研究对话、成本/用量、缓存、联网搜索（Search API + 安全 URL Fetch）、团队空间与配额 | ✅ 已完成（详见下方未包含项） |
| Phase 2 工作流/Agent | 节点编排（检索/生成/改写/总结/引用/导出）、工具注册与权限、运行可追溯、上下文/RAG 缓存增强、CSL 参考文献管理与 APA/IEEE/GB/T 导出、DOCX/PDF 导出 | 🚧 进行中：文献库、在线抓取（Crossref / Semantic Scholar / DOI）、BibTeX/CSL-JSON 导入导出、GB/T 7714 / APA / IEEE 引用与 HTML/PDF/TeX 参考文献表已落地；工作流/Agent 与 DOCX 导出待后续（原语已就绪：runs/trace、providers tools/json_schema 字段、RouteRegistrar、队列端口） |
| Phase 3 商业化 | 付费套餐、订单/发票、SSO、企业审计/合规导出、插件市场、BYOK 密钥托管 | 🗺️ 已设计未实现 |

### MVP 明确未包含（不伪装成已完成）
- 工作流画布/Agent Builder（无空壳入口；Phase 2 设计见 DECISIONS）。
- DOCX 导出（当前是 LaTeX/TXT 导出与浏览器端文本型 PDF/HTML 导出，旧 Markdown 文档保留 Markdown 导出）；完整 CSL 样式引擎（当前内置 GB/T 7714、APA、IEEE 三种常用样式，RAG 来源仍使用编号引用 `[n]` + 来源卡片）。
- 真实支付、套餐购买、发票（当前是配额 + 成本台账）。
- 每空间模型路由与 BYOK（当前是部署级 provider 选择；密钥只来自环境变量）。
- OCR（扫描版 PDF 明确报错）、通用网页爬虫、多副本共享任务队列。
- OpenTelemetry 导出（当前是结构化日志 + Prometheus + run trace/快照）。

## 安全设计速览

- **登录与会话**：HttpOnly + SameSite=Lax 双 Cookie，refresh 轮换 + 旧会话吊销；Origin/CSRF 校验；OTP 仅存 HMAC、限流、错误次数与单次使用；生产禁用开发验证码。
- **租户隔离**：所有查询按空间过滤；每个请求重新校验成员关系与当前角色；删除成员立即生效。
- **URL 抓取**：仅 http/https，阻断私网/回环/链路本地/CGNAT/保留地址，拨号时校验解析 IP（防 DNS rebinding），逐跳校验重定向，限制跳数/大小/超时；上传内容 magic/大小校验，安全存储 key。
- **密钥与日志**：不记录 Cookie/Authorization/OTP/提示词/正文；错误响应不泄露 SQL/上游细节；生产配置校验拒绝弱默认值。
- **AI 安全**：系统提示要求引用与克制编造；演示模式显式标识；引用卡片 URL 使用 `noopener noreferrer`；不把不可信内容当 HTML 渲染。
- **供应链**：`npm ci` 与 `go.sum` 固定依赖；CI 含 gofmt/vet/golangci-lint、竞态测试、前端类型检查/单元测试/构建、API 与全栈冒烟、Docker 构建检查。

完整威胁模型、已知限制和上线清单见 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) 第 6 节、[docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) 第 5 节。

## 文档

- [docs/API.md](docs/API.md) — 可依赖的 HTTP / SSE 契约（认证、文档、知识库、AI、会话、用量、错误码）
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — 边界、数据模型、检索与缓存、安全、可观测性、扩展路径
- [docs/DECISIONS.md](docs/DECISIONS.md) — 为什么这么选，以及相对最初设想的调整
- [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) — 本地/Docker/生产部署、Provider 配置、数据库/备份、CI/CD、上线检查
- [AGENTS.md](AGENTS.md) — 人类与 coding agent 的工程规范、安全红线、扩展指南
- [scripts/qa/README.md](scripts/qa/README.md) — 本仓库构建环境的 Postgres/Chromium QA 工具说明

## License

MIT（见 [LICENSE](LICENSE)）。如需用于商业闭源分发，请替换为你的授权协议并移除本仓库中的示例品牌与文案。
