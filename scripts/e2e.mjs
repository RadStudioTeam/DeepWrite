#!/usr/bin/env node
// DeepWrite browser E2E helper (Playwright + headless Chromium, sandbox-ready).
//
// Current scope: real UI login through the dev OTP flow, authenticated app-shell
// checks, a generic page tour, and logout. Deeper feature scenarios (documents,
// editor, copilot, knowledge base, research chat, settings) will be added here
// once their selectors/fixtures are final — keep selectors in SELECTORS below so
// they are easy to update in one place.
//
// Usage:
//   node scripts/e2e.mjs                              # login + shell, base http://127.0.0.1:3000
//   node scripts/e2e.mjs --steps login,shell,tour,logout
//   node scripts/e2e.mjs --base http://127.0.0.1:3000 --out .cache/qa/e2e
//   node scripts/e2e.mjs --steps login,shell,tour --routes /app,/app/docs,/app/knowledge
//
// Options:
//   --base <url>       web app URL (default E2E_BASE_URL or http://127.0.0.1:3000)
//   --out <dir>        screenshot dir (default .cache/qa/e2e)
//   --email <addr>     login email (default: unique e2e.qa.<ts>.<rand>@example.com)
//   --name <name>      display name for first login (default "QA 端到端")
//   --steps <list>     comma list from: login,shell,tour,logout (default login,shell)
//   --routes <list>    routes for the tour step (default /app,/app/docs,/app/knowledge,/app/research,/app/usage,/app/settings)
//   --timeout <ms>     per-action timeout (default 30000)
//   --wait <ms>        settle delay after each navigation (default 600)
//   --strict           exit 2 when the page logged console errors (default: report only)
//   --verbose          print the browser executable/version
//   -h, --help         show this help
//
// Exit codes: 0 ok, 1 a step failed / page errors / unreachable app, 2 --strict console errors,
//             3 Playwright not installed. Screenshots are written into --out.
//
// Requires the web app to be running and reachable (npm run dev / make dev-web at
// :3000, or the Docker web service). Login needs OTP_DEV_MODE=true so the dev code
// is displayed on the login page; otherwise set E2E_OTP_CODE to a code from mail.
// The script configures LD_LIBRARY_PATH/FONTCONFIG_FILE/TMPDIR/PLAYWRIGHT_BROWSERS_PATH
// itself (see scripts/qa/README.md); `source scripts/qa/env.sh` is optional.

import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, '..');
const SYSROOT = path.join(ROOT, '.tools', 'sysroot');
const PLAYWRIGHT_DIR = path.join(ROOT, '.tools', 'qa', 'node_modules', 'playwright');

// ---- browser/tooling environment (must be set before launch) ---------------------
process.env.LD_LIBRARY_PATH = [
  path.join(SYSROOT, 'usr', 'lib', 'x86_64-linux-gnu'),
  path.join(SYSROOT, 'lib', 'x86_64-linux-gnu'),
  process.env.LD_LIBRARY_PATH || '',
].filter(Boolean).join(':');
process.env.PLAYWRIGHT_BROWSERS_PATH = process.env.PLAYWRIGHT_BROWSERS_PATH || path.join(ROOT, '.cache', 'ms-playwright');
process.env.TMPDIR = path.join(ROOT, '.cache', 'tmp', 'playwright');
process.env.XDG_CONFIG_HOME = path.join(ROOT, '.cache', 'chromium', 'config');
process.env.XDG_CACHE_HOME = path.join(ROOT, '.cache', 'chromium', 'cache');
const fontsConf = path.join(SYSROOT, 'etc', 'fonts', 'fonts.conf');
if (fs.existsSync(fontsConf)) process.env.FONTCONFIG_FILE = fontsConf;
for (const d of [process.env.TMPDIR, process.env.XDG_CONFIG_HOME, process.env.XDG_CACHE_HOME]) fs.mkdirSync(d, { recursive: true });

// ---- selectors (single place to update when the UI changes) ----------------------
const SELECTORS = {
  // Login page (apps/web/app/pages/login.vue)
  emailInput: '#login-email',
  nameInput: '#login-name',
  submitButton: 'button.login__submit',
  devCode: '[aria-label="开发模式验证码"]',
  fillDevCodeButton: 'button:has-text("填入验证码")',
  otpBoxes: '.otp__box',
  // App shell (apps/web/app/components/layout/AppSidebar.vue)
  sidebar: 'aside[aria-label="DeepWrite 主导航"]',
  nav: 'nav[aria-label="工作区导航"]',
  navItemLabel: '.nav-item__label',
  logoutButton: 'button[aria-label="退出登录"]',
  userText: '.sidebar__user-text',
  // Dashboard (apps/web/app/pages/app/index.vue)
  dashboardHeading: '#dash-docs-title',
  // Generic page content
  mainHeading: 'main h1, h1',
};
const EXPECTED_NAV = ['工作台', '文档', '知识库', '研究助手', '用量', '设置'];
const DEFAULT_ROUTES = ['/app', '/app/docs', '/app/knowledge', '/app/research', '/app/usage', '/app/settings'];

const HELP = `DeepWrite browser E2E helper (Playwright headless Chromium)

Usage:
  node scripts/e2e.mjs [options]

Options:
  --base <url>       web app URL (default E2E_BASE_URL or http://127.0.0.1:3000)
  --out <dir>        screenshot dir (default .cache/qa/e2e)
  --email <addr>     login email (default unique e2e.qa.<ts>.<rand>@example.com)
  --name <name>      display name for first login (default "QA 端到端")
  --steps <list>     comma list from: login,shell,tour,editor,knowledge,research,settings,logout
                     (default login,shell; executed in the order given)
  --routes <list>    comma-separated routes for tour (default ${DEFAULT_ROUTES.join(',')})
  --timeout <ms>     per-action timeout (default 30000)
  --wait <ms>        settle delay after navigation (default 600)
  --strict           exit 2 if the browser logged console errors
  --verbose          print browser executable/version
  -h, --help         show this help

Environment:
  E2E_BASE_URL       base URL if --base is not given
  E2E_OTP_CODE       6-digit code to type when the dev code is not shown on the page
  E2E_EMAIL / E2E_NAME  overrides for --email / --name
  E2E_KB_NAME        knowledge base the research step should select (default: the
                     one created by the knowledge step, else the first in the picker)

Scenarios (composable; login always runs first):
  editor     /app/docs: 新建文档 modal -> editor: edit title, type content, wait 已保存,
             run 续写 in 写作助手, accept 插入到文档, open 版本历史, restore an older
             version (确认恢复), 导出 -> Markdown download; screenshots + checks.
  knowledge  /app/knowledge: 新建知识库 -> detail; add 手写笔记 + upload a text file;
             wait both 已就绪; retrieve a question and check hits; screenshots.
  research   /app/research: pick a KB, send a question, wait for the streamed answer +
             引用来源 citations, rename the conversation (保存标题), reload and open the
             ?c=<id> deep link, verify messages/citations persist; screenshots.
  settings   /app/settings: 新建团队空间 -> 创建并进入, rename it (保存名称), create a
             second user through the API (needs OTP_DEV_MODE), 邀请成员 -> 添加成员,
             verify the member row; screenshot. Switches back to the personal space.
  shell      sidebar + nav + dashboard checks (needs /app).
  tour       visit --routes and screenshot each page.
  logout     click 退出登录; verify browser cookies cleared and /app redirects to /login.

Login performs the real OTP flow through the UI: email -> 发送验证码 -> read the
on-page 开发模式验证码 (or E2E_OTP_CODE) -> 填入验证码 -> 验证并进入工作台.
Exit codes: 0 ok, 1 step/page error, 2 --strict console errors, 3 Playwright missing.
Screenshots: e2e-<step>-*.png, e2e-tour-*.png and e2e-export-*.md under --out.
Example full QA run:
  node scripts/e2e.mjs --steps login,shell,knowledge,research,editor,settings,logout
`;

function die(code, msg) {
  console.error(`[e2e] ERROR: ${msg}`);
  process.exit(code);
}

function parseArgs(argv) {
  const opts = {
    base: (process.env.E2E_BASE_URL || 'http://127.0.0.1:3000').replace(/\/+$/, ''),
    out: path.join(ROOT, '.cache', 'qa', 'e2e'),
    email: process.env.E2E_EMAIL || '',
    name: process.env.E2E_NAME || 'QA 端到端',
    steps: ['login', 'shell'],
    routes: [...DEFAULT_ROUTES],
    timeout: 30000,
    wait: 600,
    strict: false,
    verbose: false,
  };
  const csv = (v) => v.split(',').map((s) => s.trim()).filter(Boolean);
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    const next = () => {
      if (i + 1 >= argv.length) die(1, `option ${a} needs a value`);
      return argv[++i];
    };
    switch (a) {
      case '-h':
      case '--help':
        process.stdout.write(HELP);
        process.exit(0);
      case '--base':
        opts.base = next().replace(/\/+$/, '');
        break;
      case '--out':
        opts.out = path.resolve(process.cwd(), next());
        break;
      case '--email':
        opts.email = next();
        break;
      case '--name':
        opts.name = next();
        break;
      case '--steps':
        opts.steps = csv(next());
        break;
      case '--routes':
        opts.routes = csv(next());
        break;
      case '--timeout':
        opts.timeout = Number(next());
        break;
      case '--wait':
        opts.wait = Number(next());
        break;
      case '--strict':
        opts.strict = true;
        break;
      case '--verbose':
        opts.verbose = true;
        break;
      default:
        die(1, `unknown option ${a} (try --help)`);
    }
  }
  if (!Number.isFinite(opts.timeout) || opts.timeout <= 0) die(1, '--timeout must be > 0');
  if (!Number.isFinite(opts.wait) || opts.wait < 0) die(1, '--wait must be >= 0');
  for (const s of opts.steps) {
    if (!['login', 'shell', 'tour', 'editor', 'knowledge', 'research', 'settings', 'logout'].includes(s)) {
      die(1, `unknown step '${s}' (allowed: login,shell,tour,editor,knowledge,research,settings,logout)`);
    }
  }
  if (!opts.email) {
    opts.email = `e2e.qa.${Math.floor(Date.now() / 1000)}.${Math.floor(Math.random() * 100000)}@example.com`;
  }
  return opts;
}

const opts = parseArgs(process.argv.slice(2));
fs.mkdirSync(opts.out, { recursive: true });

if (!fs.existsSync(PLAYWRIGHT_DIR)) {
  die(3, `Playwright is not installed at ${PLAYWRIGHT_DIR}. See scripts/qa/README.md, then run: node scripts/qa/check-env.mjs`);
}
const require = createRequire(import.meta.url);
const { chromium } = require(PLAYWRIGHT_DIR);

const state = {
  passes: 0,
  fails: 0,
  consoleErrors: [],
  pageErrors: [],
  failedRequests: [],
  httpErrors: [],
  loggedIn: false,
  screenshots: [],
};
// Cross-step state (knowledge creates a KB the research step can pick up, etc.).
const session = { kb: null, docId: null, space: null, secondUserEmail: null };
function pass(msg) {
  state.passes++;
  console.log(`  PASS  ${msg}`);
}
function fail(msg) {
  state.fails++;
  console.log(`  FAIL  ${msg}`);
}
function note(msg) {
  console.log(`        ${msg}`);
}
function step(title) {
  console.log(`\n== ${title} ==`);
}
async function shot(page, name) {
  const file = path.join(opts.out, name);
  await page.screenshot({ path: file, fullPage: false });
  state.screenshots.push(file);
  const rel = path.relative(process.cwd(), file);
  console.log(`        screenshot: ${rel}`);
  return file;
}

const browser = await chromium.launch({
  headless: true,
  args: ['--no-sandbox', '--disable-dev-shm-usage', '--disable-background-networking', '--force-color-profile=srgb'],
});
if (opts.verbose) {
  console.log(`[e2e] chromium ${browser.version()} (${chromium.executablePath()})`);
}
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
  deviceScaleFactor: 1,
  locale: 'zh-CN',
  timezoneId: 'Asia/Shanghai',
});
const page = await context.newPage();
page.setDefaultTimeout(opts.timeout);

page.on('console', (msg) => {
  if (msg.type() === 'error') {
    const loc = msg.location();
    state.consoleErrors.push(`${msg.text()}${loc && loc.url ? ` (${loc.url}:${loc.lineNumber ?? 0})` : ''}`);
  }
});
page.on('pageerror', (err) => state.pageErrors.push(err.message || String(err)));
page.on('requestfailed', (req) => {
  // Nuxt dev-server error/HMR beacons are aborted on every navigation; ignore them.
  if (req.url().includes('/__nuxt_dev__/')) return;
  const failure = req.failure();
  state.failedRequests.push(`${req.method()} ${req.url()} — ${failure ? failure.errorText : 'failed'}`);
});
page.on('response', (res) => {
  if (res.status() >= 400) state.httpErrors.push(`${res.status()} ${res.request().method()} ${res.url()}`);
});

function reportBrowserErrors() {
  const sections = [
    ['console errors', state.consoleErrors],
    ['uncaught page errors', state.pageErrors],
    ['failed requests', state.failedRequests],
    ['http errors (>=400)', state.httpErrors],
  ];
  for (const [label, list] of sections) {
    if (!list.length) continue;
    console.log(`\n--- ${label} (${list.length}) ---`);
    for (const item of [...new Set(list)].slice(0, 25)) console.log(`  - ${item}`);
    if (new Set(list).size > 25) console.log(`  ... and ${new Set(list).size - 25} more`);
  }
}

async function gotoApp(route, { waitFor } = {}) {
  await page.goto(`${opts.base}${route}`, { waitUntil: 'domcontentloaded', timeout: opts.timeout });
  await page.waitForLoadState('networkidle', { timeout: Math.min(4000, opts.timeout) }).catch(() => {});
  if (waitFor) await page.waitForSelector(waitFor, { timeout: opts.timeout });
  if (opts.wait > 0) await page.waitForTimeout(opts.wait);
}

// First button whose accessible name is exactly (default) or contains the text.
function btn(name, exact = true) {
  return page.getByRole('button', { name, exact }).first();
}

// Wait for the editor autosave cycle: 保存中… (debounced ~1.5s) then 已保存[ · HH:mm].
async function waitSaved(timeout = 20000) {
  await page.locator('.ed-status').filter({ hasText: '保存中' }).waitFor({ state: 'visible', timeout: 8000 }).catch(() => {});
  await page.locator('.ed-status').filter({ hasText: '已保存' }).waitFor({ state: 'visible', timeout });
  // Let the saved-state DOM settle so a following action sees the new version.
  await page.waitForTimeout(250);
}

// The copilot rail is always present on wide viewports and behind a 写作助手 button on narrow ones.
async function openCopilot() {
  const rail = page.locator('#copilot-panel');
  if (await rail.isVisible().catch(() => false)) return true;
  const toggle = page.locator('button.ed-copilot-btn');
  if ((await toggle.count()) > 0) {
    await toggle.first().click().catch(() => {});
    await rail.waitFor({ state: 'visible', timeout: 5000 }).catch(() => {});
  }
  return rail.isVisible().catch(() => false);
}

// Wait until the source row whose title contains `title` shows the ready badge.
async function waitSourceReady(title, timeout = 40000) {
  const row = page.locator('.source', { hasText: title }).first();
  await row.locator('.badge-ok').waitFor({ state: 'visible', timeout });
  return row;
}

// Create a second account through the API (dev OTP) so the settings step can invite it.
async function ensureApiUser(email, name) {
  const api = `${opts.base}/api/v1`;
  const otpRes = await fetch(`${api}/auth/otp/request`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ email }),
  });
  const otpBody = await otpRes.json().catch(() => ({}));
  const code = otpBody?.data?.dev_code;
  if (!otpRes.ok || !code) {
    throw new Error(`OTP request for ${email} failed (HTTP ${otpRes.status}, dev_code missing); OTP_DEV_MODE must be enabled`);
  }
  const verifyRes = await fetch(`${api}/auth/otp/verify`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ email, code, name }),
  });
  if (!verifyRes.ok) throw new Error(`OTP verify for ${email} failed (HTTP ${verifyRes.status})`);
  return email;
}

// ---- login: real OTP flow through the UI ------------------------------------------
async function doLogin() {
  step('Login (dev OTP via UI)');
  console.log(`        base:  ${opts.base}`);
  console.log(`        email: ${opts.email}`);
  try {
    await gotoApp('/login', { waitFor: SELECTORS.emailInput });
  } catch (err) {
    fail(`could not open ${opts.base}/login: ${err.message.split('\n')[0]}`);
    note('Is the web app running? Try: make dev-web (Nuxt on :3000) or docker compose up -d web');
    note('Different URL? node scripts/e2e.mjs --base http://host:port');
    return false;
  }
  pass('opened /login and found the email field');

  await page.fill(SELECTORS.emailInput, opts.email);
  if (opts.name) await page.fill(SELECTORS.nameInput, opts.name);
  await page.click(SELECTORS.submitButton);
  pass('submitted the email form (发送验证码)');

  // The code step either shows the dev code on the page, or we use E2E_OTP_CODE.
  const devCodeEl = page.locator(SELECTORS.devCode);
  let code = '';
  try {
    await devCodeEl.waitFor({ state: 'visible', timeout: 10000 });
    code = (await devCodeEl.innerText()).trim();
  } catch {
    code = (process.env.E2E_OTP_CODE || '').trim();
    if (!code) {
      fail('dev code was not displayed on the login page');
      note('This flow needs OTP_DEV_MODE=true so the UI shows 开发模式验证码, or set E2E_OTP_CODE=<6 digits from mail>');
      return false;
    }
  }
  if (!/^\d{6}$/.test(code)) {
    fail(`login code is not 6 digits: ${JSON.stringify(code)}`);
    return false;
  }
  pass('OTP step reached and a 6-digit dev code is available');

  // Prefer the page's "填入验证码" button; fall back to typing into the six boxes.
  const fillBtn = page.locator(SELECTORS.fillDevCodeButton).first();
  if ((await fillBtn.count()) > 0) {
    await fillBtn.click();
    note('filled the code with the 填入验证码 button');
  } else {
    const boxes = page.locator(SELECTORS.otpBoxes);
    const n = await boxes.count();
    if (n > 0) {
      for (let i = 0; i < Math.min(n, code.length); i++) await boxes.nth(i).fill(code[i]);
      note('typed the code into the OTP boxes');
    } else {
      fail('could not find a way to enter the OTP code (no 填入验证码 button and no .otp__box inputs)');
      return false;
    }
  }
  await page.click(SELECTORS.submitButton);
  try {
    await page.waitForURL((u) => !u.pathname.startsWith('/login'), { timeout: opts.timeout });
  } catch {
    const errEl = page.locator('.form-error, [role="alert"], .login__error').first();
    const text = (await errEl.count()) ? (await errEl.innerText().catch(() => '')).trim() : '';
    fail(`login did not leave /login${text ? `: ${text}` : ''}`);
    await shot(page, 'e2e-login-failed.png').catch(() => {});
    return false;
  }
  await page.waitForLoadState('networkidle', { timeout: Math.min(4000, opts.timeout) }).catch(() => {});
  if (opts.wait > 0) await page.waitForTimeout(opts.wait);
  state.loggedIn = true;
  pass(`logged in; current URL: ${page.url()}`);
  return true;
}

// ---- authenticated shell ----------------------------------------------------------
async function doShell() {
  step('App shell (authenticated)');
  try {
    await page.waitForSelector(SELECTORS.sidebar, { timeout: opts.timeout });
    pass('sidebar is visible (DeepWrite 主导航)');
  } catch {
    fail('sidebar not visible after login');
    await shot(page, 'e2e-shell-failed.png').catch(() => {});
    return;
  }
  await page.waitForSelector(SELECTORS.nav, { timeout: opts.timeout }).catch(() => {});
  const labels = (await page.locator(`${SELECTORS.nav} ${SELECTORS.navItemLabel}`).allInnerTexts()).map((s) => s.trim());
  const missing = EXPECTED_NAV.filter((l) => !labels.includes(l));
  if (missing.length === 0) pass(`navigation items: ${labels.join(' / ')}`);
  else fail(`navigation is missing: ${missing.join(', ')} (seen: ${labels.join(' / ') || 'none'})`);

  if (await page.locator(SELECTORS.dashboardHeading).count()) {
    pass('dashboard content rendered (最近文档 section present)');
  } else {
    note('dashboard marker not found on this route (not fatal if the route is not /app)');
  }
  await shot(page, 'e2e-01-dashboard.png');
  const title = await page.title();
  pass(`page title: ${JSON.stringify(title)}`);
}

// ---- generic page tour -------------------------------------------------------------
async function doTour() {
  step('Page tour');
  for (let i = 0; i < opts.routes.length; i++) {
    const route = opts.routes[i];
    const slug = route.replace(/^\/+/, '').replace(/[^a-z0-9]+/gi, '-') || 'root';
    try {
      await gotoApp(route);
    } catch (err) {
      fail(`${route}: navigation failed (${err.message.split('\n')[0]})`);
      continue;
    }
    if (new URL(page.url()).pathname.startsWith('/login')) {
      fail(`${route}: redirected to /login (session lost)`);
      continue;
    }
    const heading = await page.locator(SELECTORS.mainHeading).first().innerText().catch(() => '');
    await shot(page, `e2e-tour-${String(i + 1).padStart(2, '0')}-${slug}.png`);
    pass(`${route} → ${new URL(page.url()).pathname}${heading ? ` — ${heading.replace(/\s+/g, ' ').slice(0, 60)}` : ''}`);
  }
}

// ---- logout -------------------------------------------------------------------------
async function doLogout() {
  step('Logout');
  if (!(await page.locator(SELECTORS.logoutButton).count())) {
    note('logout button not visible (mobile drawer closed or not logged in); navigating to /login instead');
    await page.goto(`${opts.base}/login`, { waitUntil: 'domcontentloaded' }).catch(() => {});
    return;
  }
  await page.click(SELECTORS.logoutButton);
  try {
    await page.waitForURL((u) => u.pathname.startsWith('/login'), { timeout: opts.timeout });
    await page.waitForSelector(SELECTORS.emailInput, { timeout: opts.timeout });
    pass('logged out and returned to /login with the email field');
    await shot(page, 'e2e-02-logged-out.png');
  } catch {
    fail(`logout did not return to /login (current URL: ${page.url()})`);
    await shot(page, 'e2e-logout-failed.png').catch(() => {});
    return;
  }
  // The browser must have dropped both HttpOnly auth cookies.
  const after = await context.cookies();
  const authCookies = after.filter((c) => c.name === 'dw_access' || c.name === 'dw_refresh').map((c) => c.name);
  if (authCookies.length === 0) {
    pass('browser cookies cleared: no dw_access / dw_refresh after logout');
  } else {
    fail(`auth cookies still in the browser after logout: ${authCookies.join(', ')}`);
  }
  // A logged-out deep link must bounce back to /login (proves the session is gone,
  // not just client-side state).
  await page.goto(`${opts.base}/app`, { waitUntil: 'domcontentloaded', timeout: opts.timeout }).catch(() => {});
  await page.waitForTimeout(800);
  if (new URL(page.url()).pathname.startsWith('/login')) {
    pass('visiting /app after logout redirects to /login');
  } else {
    fail(`visiting /app after logout stayed at ${page.url()} (expected /login)`);
  }
}

// ---- editor: create doc, autosave, AI 续写, version history, export ------------------
async function doEditor() {
  step('Editor: create doc, autosave, AI 续写, versions, export');
  const stamp = `${Date.now().toString(36)}${Math.floor(Math.random() * 100)}`;
  const title = `QA 端到端文稿 ${stamp}`;
  const titleEdited = `${title} · 修订`;
  try {
    await gotoApp('/app/docs');
    await btn('新建文档').click();
    await page.waitForSelector('#new-doc-title', { timeout: opts.timeout });
    await page.fill('#new-doc-title', title);
    await btn('创建文档').click();
    await page.waitForURL((u) => /^\/app\/docs\/[^/]+$/.test(u.pathname), { timeout: opts.timeout });
  } catch (err) {
    fail(`create document via /app/docs modal failed: ${err.message.split('\n')[0]}`);
    await shot(page, 'e2e-editor-create-failed.png').catch(() => {});
    return;
  }
  const docId = new URL(page.url()).pathname.split('/').pop();
  session.docId = docId;
  pass(`created document via UI → /app/docs/${docId}`);

  const editor = page.locator('.editor-content[role="textbox"]');
  try {
    await editor.waitFor({ state: 'visible', timeout: opts.timeout });
    await page.locator('.ed-status').filter({ hasText: '已保存' }).waitFor({ state: 'visible', timeout: opts.timeout });
  } catch (err) {
    fail(`editor did not load: ${err.message.split('\n')[0]}`);
    await shot(page, 'e2e-editor-load-failed.png').catch(() => {});
    return;
  }
  // Edit the title inside the editor and wait for autosave.
  try {
    await page.locator('input[aria-label="文档标题"]').fill(titleEdited);
    await waitSaved();
    pass('edited the title in the editor and autosave completed (已保存)');
  } catch (err) {
    fail(`title edit/autosave failed: ${err.message.split('\n')[0]}`);
  }
  // Type body content (two paragraphs, so the document has a real version history).
  try {
    await editor.click();
    await page.keyboard.insertText('本研究以数字人文方法考察地方志文献中的空间叙事，尝试在文本细读与计算分析之间建立对话。');
    await page.keyboard.press('Enter');
    await page.keyboard.insertText('现有研究多聚焦于版本源流，较少讨论方志编纂者如何通过体例安排塑造地方记忆。');
    await page.waitForTimeout(250);
    await waitSaved();
    const typed = (await editor.innerText()).trim();
    if (typed.length > 20) pass(`typed body content (${typed.length} chars) and autosave completed (已保存)`);
    else fail(`typed content did not reach the editor (text length ${typed.length})`);
  } catch (err) {
    fail(`typing/autosave failed: ${err.message.split('\n')[0]}`);
  }
  await shot(page, 'e2e-editor-01-typed.png');

  // 写作助手 → 续写 (no selection needed) → accept 插入到文档.
  try {
    if (!(await openCopilot())) throw new Error('写作助手 panel is not visible at 1440x1000');
    const before = (await editor.innerText()).trim();
    await page.locator('.cp-action').filter({ hasText: '续写' }).first().click();
    await btn('插入到文档').waitFor({ state: 'visible', timeout: 90000 });
    pass('AI 续写 finished: draft ready (插入到文档)');
    await shot(page, 'e2e-editor-02-copilot.png');
    await btn('插入到文档').click();
    await page.waitForTimeout(600);
    await waitSaved().catch(() => {});
    const after = (await editor.innerText()).trim();
    if (after.length > before.length + 5) pass(`accepted 续写 → text inserted (+${after.length - before.length} chars)`);
    else fail(`accepted 续写 but editor text did not grow (before=${before.length}, after=${after.length})`);
  } catch (err) {
    fail(`AI 续写 flow failed: ${err.message.split('\n')[0]}`);
    await shot(page, 'e2e-editor-copilot-failed.png').catch(() => {});
  }

  // 版本历史: open drawer, pick an older (non-current) version, 恢复此版本 → 确认恢复.
  try {
    await btn('版本历史').click();
    await page.locator('#vh-title').waitFor({ state: 'visible', timeout: 10000 });
    await page.locator('.vh-item').first().waitFor({ state: 'visible', timeout: 10000 });
    const itemCount = await page.locator('.vh-item').count();
    pass(`version history opened: ${itemCount} version(s) listed`);
    await shot(page, 'e2e-editor-03-versions.png');
    const v2 = page.locator('.vh-item').filter({ hasText: '第 2 版' }).first();
    const target = (await v2.count()) > 0 ? v2 : page.locator('.vh-item').nth(Math.min(1, itemCount - 1));
    await target.click();
    await btn('恢复此版本').waitFor({ state: 'visible', timeout: 10000 });
    await btn('恢复此版本').click();
    const confirm = page.getByRole('button', { name: '确认恢复', exact: true });
    await confirm.waitFor({ state: 'visible', timeout: 8000 });
    await confirm.click();
    await page.waitForTimeout(900);
    const res = await page.request.get(`${opts.base}/api/v1/documents/${docId}`);
    const body = await res.json().catch(() => ({}));
    const version = body?.data?.version;
    if (typeof version === 'number' && version >= 3) pass(`restored an older version → document is now version ${version}`);
    else fail(`restore did not create a new version (API version=${version}, HTTP ${res.status()})`);
  } catch (err) {
    fail(`version history/restore failed: ${err.message.split('\n')[0]}`);
    await shot(page, 'e2e-editor-versions-failed.png').catch(() => {});
    await page.keyboard.press('Escape').catch(() => {});
  }

  // 导出 → Markdown (real browser download).
  try {
    await btn('导出').click();
    const menu = page.locator('[role="menu"][aria-label="选择导出格式"]');
    await menu.waitFor({ state: 'visible', timeout: 8000 });
    const [download] = await Promise.all([
      page.waitForEvent('download', { timeout: 20000 }),
      menu.locator('[aria-label="导出 Markdown"]').click(),
    ]);
    const suggested = download.suggestedFilename();
    const dest = path.join(opts.out, `e2e-export-${stamp}.md`);
    await download.saveAs(dest);
    const md = fs.readFileSync(dest, 'utf8');
    if (/\.md$/.test(suggested) && md.trim().length > 0) {
      pass(`exported Markdown "${suggested}" (${md.length} chars) → ${path.relative(process.cwd(), dest)}`);
      session.exportFile = dest;
    } else {
      fail(`export produced unexpected output: filename=${suggested}, chars=${md.length}`);
    }
  } catch (err) {
    fail(`export failed: ${err.message.split('\n')[0]}`);
  }
  await shot(page, 'e2e-editor-04-final.png').catch(() => {});
}

// ---- knowledge: create KB, note + file ingest, retrieve --------------------------------
async function doKnowledge() {
  step('Knowledge: create KB, note + file ingest, retrieve');
  const stamp = `${Date.now().toString(36)}${Math.floor(Math.random() * 100)}`;
  const kbName = `QA 端到端知识库 ${stamp}`;
  const noteTitle = 'QA 笔记 · 研究方法';
  try {
    await gotoApp('/app/knowledge');
    await btn('新建知识库').click();
    await page.waitForSelector('#kb-name', { timeout: opts.timeout });
    await page.fill('#kb-name', kbName);
    await page.fill('#kb-desc', '端到端测试知识库：记录混合研究方法与写作反馈实验的关键结论。');
    await btn('创建知识库').click();
    await page.waitForURL((u) => /^\/app\/knowledge\/[^/]+$/.test(u.pathname), { timeout: opts.timeout });
  } catch (err) {
    fail(`create KB via /app/knowledge modal failed: ${err.message.split('\n')[0]}`);
    await shot(page, 'e2e-knowledge-create-failed.png').catch(() => {});
    return;
  }
  const kbId = new URL(page.url()).pathname.split('/').pop();
  session.kb = { id: kbId, name: kbName };
  pass(`created knowledge base via UI → /app/knowledge/${kbId}`);

  // 手写笔记 source.
  try {
    await page.getByRole('tab', { name: '手写笔记' }).click();
    await page.waitForSelector('#kb-note-content', { state: 'visible', timeout: 10000 });
    await page.fill('#kb-note-title', noteTitle);
    await page.fill(
      '#kb-note-content',
      '本研究采用混合研究方法，共招募 128 名本科生参与实验。主要结论是：间隔重复与写作反馈相结合能显著提升学术写作质量。研究周期为 12 周。样本量为 128 人。',
    );
    await btn('保存笔记').click();
    await waitSourceReady(noteTitle, 40000);
    pass('手写笔记 source ingested → 已就绪');
  } catch (err) {
    fail(`note ingest failed: ${err.message.split('\n')[0]}`);
    await shot(page, 'e2e-knowledge-note-failed.png').catch(() => {});
  }

  // 文件上传 source (a .txt file injected directly into the file input).
  try {
    await page.getByRole('tab', { name: '文件上传' }).click();
    await page.setInputFiles('#kb-file-input', {
      name: 'qa-literature.txt',
      mimeType: 'text/plain',
      buffer: Buffer.from(
        '文献综述：多项实验表明，间隔重复与及时反馈能够显著改善本科生的学术写作表现。推荐在写作课程中结合形成性评价与同伴互评，并提供可回溯的修改记录。\n',
        'utf8',
      ),
    });
    await page.locator('.picked').waitFor({ state: 'visible', timeout: 5000 });
    const beforeCount = await page.locator('.source').count();
    await btn('上传文件').click();
    await page.waitForFunction(
      (n) => {
        const rows = [...document.querySelectorAll('.source')];
        return rows.length > n && rows.every((r) => r.querySelector('.badge-ok'));
      },
      beforeCount,
      { timeout: 45000 },
    );
    pass(`uploaded qa-literature.txt → ingested, 已就绪 (${await page.locator('.source').count()} sources total)`);
  } catch (err) {
    fail(`file upload/ingest failed: ${err.message.split('\n')[0]}`);
    await shot(page, 'e2e-knowledge-file-failed.png').catch(() => {});
  }

  // Retrieval tester.
  try {
    const tester = page.locator('.tester-card');
    await tester.scrollIntoViewIfNeeded();
    await page.waitForSelector('#kb-retrieve-query', { timeout: 10000 });
    await page.fill('#kb-retrieve-query', '本研究的样本量是多少？主要结论是什么？');
    await page.locator('.tester-submit').click();
    await page.locator('.hit-list').waitFor({ state: 'visible', timeout: 20000 });
    const hits = await page.locator('.hit-list > li').count();
    if (hits > 0) pass(`retrieval tester returned ${hits} chunk(s) for the research question`);
    else fail('retrieval tester returned 0 chunks');
    await tester.scrollIntoViewIfNeeded();
    await shot(page, 'e2e-knowledge-01-ready.png');
  } catch (err) {
    fail(`retrieval tester failed: ${err.message.split('\n')[0]}`);
    await shot(page, 'e2e-knowledge-retrieve-failed.png').catch(() => {});
  }
  await gotoApp('/app/knowledge').catch(() => {});
  await shot(page, 'e2e-knowledge-02-list.png').catch(() => {});
}

// ---- research: chat with KB, citations, rename, reload/deep link ------------------------
async function doResearch() {
  step('Research: chat with KB, streamed answer + citations, rename, reload/deep link');
  const stamp = `${Date.now().toString(36)}${Math.floor(Math.random() * 100)}`;
  const question = '请根据知识库回答：本研究的样本量是多少？主要结论是什么？';
  let kb = session.kb;

  try {
    await gotoApp('/app/research');
    await btn('新对话').click().catch(() => {});
    await page.waitForTimeout(500);
    const trigger = page.locator('button[title="选择要引用的知识库"]');
    await trigger.waitFor({ state: 'visible', timeout: opts.timeout });
    await trigger.click();
    await page.waitForSelector('#kb-picker-panel', { timeout: 8000 });
    const preferredName = (process.env.E2E_KB_NAME || (kb && kb.name) || '').trim();
    let target = preferredName ? page.locator('label.kb-option', { hasText: preferredName }).first() : null;
    if (!target || (await target.count()) === 0) {
      target = page.locator('label.kb-option').first();
      if ((await target.count()) === 0) throw new Error('no knowledge base in the picker (run the knowledge step first or seed demo data)');
      const name = (await target.locator('.kb-option__name').innerText().catch(() => '')).trim();
      if (name) kb = { ...(kb || {}), name };
    }
    const chosenName = (await target.locator('.kb-option__name').innerText().catch(() => '')).trim();
    await target.click();
    await trigger.click().catch(() => {});
    await page.waitForTimeout(300);
    if (chosenName && (await page.locator('.kb-chips').innerText().catch(() => '')).includes(chosenName)) {
      pass(`selected knowledge base: ${chosenName}`);
    } else {
      fail(`knowledge base selection chip not shown (chose "${chosenName}")`);
    }
  } catch (err) {
    fail(`KB picker selection failed: ${err.message.split('\n')[0]}`);
    await shot(page, 'e2e-research-picker-failed.png').catch(() => {});
  }

  let convId = '';
  try {
    const composer = page.locator('textarea.composer-input');
    await composer.waitFor({ state: 'visible', timeout: opts.timeout });
    await composer.fill(question);
    await page.locator('button[aria-label="发送"]').click();
    // Streaming runs until 停止生成 disappears and the completed answer shows 引用来源.
    await page.locator('button[aria-label="停止生成"]').waitFor({ state: 'hidden', timeout: 90000 }).catch(() => {});
    await page.locator('.cites').first().waitFor({ state: 'visible', timeout: 90000 });
    const assistantText = (await page.locator('.msg--assistant').last().innerText().catch(() => '')).trim();
    const citeCount = await page.locator('.cites').first().locator('.cite').count();
    if (assistantText.length > 20) pass(`streamed answer completed (${assistantText.length} chars incl. citations)`);
    else fail(`assistant answer is empty/too short (${assistantText.length} chars)`);
    if (citeCount > 0) pass(`answer shows 引用来源 with ${citeCount} citation(s)`);
    else fail('answer has no citation block');
    await shot(page, 'e2e-research-01-chat.png');
  } catch (err) {
    fail(`research chat failed: ${err.message.split('\n')[0]}`);
    await shot(page, 'e2e-research-chat-failed.png').catch(() => {});
    return;
  }

  convId = new URL(page.url()).searchParams.get('c') || '';
  if (!convId) {
    // Fallback: pick the most recent conversation through the API with the browser session.
    const res = await page.request.get(`${opts.base}/api/v1/conversations?limit=1`).catch(() => null);
    const body = res ? await res.json().catch(() => ({})) : {};
    convId = body?.data?.items?.[0]?.id || '';
  }
  if (convId) pass(`conversation id in URL: ${convId}`);
  else fail('could not determine the conversation id (no ?c= in URL and conversations list empty)');

  // Rename the conversation (保存标题).
  try {
    // The rename control appears in both the header and the conversation sidebar.
    await page.locator('button[aria-label="重命名对话"]').first().click();
    await page.waitForSelector('#conversation-title-input', { timeout: 8000 });
    const newTitle = `QA 研究对话 ${stamp}`;
    await page.fill('#conversation-title-input', newTitle);
    await btn('保存标题').click();
    await page.waitForSelector('#conversation-title-input', { state: 'hidden', timeout: 10000 });
    await page.waitForTimeout(500);
    const shown = (await page.locator('.chat-title').innerText().catch(() => '')).trim();
    if (shown.includes(newTitle)) pass(`renamed conversation via modal → "${shown}"`);
    else fail(`conversation title after rename is "${shown}" (expected "${newTitle}")`);
  } catch (err) {
    fail(`conversation rename failed: ${err.message.split('\n')[0]}`);
  }

  // Reload the page: messages + citations must come back from the server.
  // Let the SSE response finish closing first, otherwise the navigation itself
  // aborts the still-closing POST /ai/chat and surfaces as a failed request.
  try {
    await page.waitForTimeout(1200);
    await page.reload({ waitUntil: 'domcontentloaded', timeout: opts.timeout });
    await page.locator('.cites').first().waitFor({ state: 'visible', timeout: 30000 });
    const msgs = await page.locator('.msg').count();
    if (msgs >= 2) pass(`after reload: ${msgs} messages and citations restored from the server`);
    else fail(`after reload only ${msgs} message(s) rendered`);
    await shot(page, 'e2e-research-02-reloaded.png');
  } catch (err) {
    fail(`reload/deep-link check failed: ${err.message.split('\n')[0]}`);
    await shot(page, 'e2e-research-reload-failed.png').catch(() => {});
  }

  // Explicit deep link ?c=<id>.
  if (convId) {
    try {
      await gotoApp(`/app/research?c=${encodeURIComponent(convId)}`);
      await page.locator('.cites').first().waitFor({ state: 'visible', timeout: 30000 });
      const msgs = await page.locator('.msg').count();
      if (msgs >= 2) pass(`deep link /app/research?c=${convId} restores the conversation (${msgs} messages)`);
      else fail(`deep link rendered only ${msgs} message(s)`);
      await shot(page, 'e2e-research-03-deeplink.png');
    } catch (err) {
      fail(`deep link /app/research?c=... failed: ${err.message.split('\n')[0]}`);
    }
  }
}

// ---- settings: team space create/rename, invite a second user ---------------------------
async function doSettings() {
  step('Settings: create/rename team space, invite second user');
  const stamp = `${Date.now().toString(36)}${Math.floor(Math.random() * 100)}`;
  const spaceName = `QA 课题组 ${stamp}`;
  const renamed = `${spaceName} · 已改名`;
  try {
    await gotoApp('/app/settings');
    await page.locator('#settings-spaces-title').waitFor({ state: 'visible', timeout: opts.timeout });
    await btn('新建团队空间').click();
    await page.waitForSelector('#create-space-name', { timeout: opts.timeout });
    await page.fill('#create-space-name', spaceName);
    await btn('创建并进入').click();
    await page.locator('.space-row', { hasText: spaceName }).locator('.space-row__current').waitFor({ state: 'visible', timeout: 20000 });
    session.space = spaceName;
    pass(`created team space via modal and entered it: ${spaceName}`);
  } catch (err) {
    fail(`team space creation failed: ${err.message.split('\n')[0]}`);
    await shot(page, 'e2e-settings-create-failed.png').catch(() => {});
    return;
  }

  // Rename the (current) space.
  try {
    await page.locator(`button[aria-label="重命名空间：${spaceName}"]`).click();
    await page.waitForSelector('#rename-space-name', { timeout: 8000 });
    await page.fill('#rename-space-name', renamed);
    await btn('保存名称').click();
    await page.locator('.space-row', { hasText: renamed }).waitFor({ state: 'visible', timeout: 15000 });
    pass(`renamed team space → ${renamed}`);
  } catch (err) {
    fail(`team space rename failed: ${err.message.split('\n')[0]}`);
  }

  // Invite a second user: create the account through the API first (OTP dev flow).
  try {
    const secondEmail = `e2e.member.${Date.now().toString(36)}.${Math.floor(Math.random() * 100)}@example.com`;
    await ensureApiUser(secondEmail, 'QA 成员');
    session.secondUserEmail = secondEmail;
    await btn('邀请成员').click();
    await page.waitForSelector('#add-member-email', { timeout: 8000 });
    await page.fill('#add-member-email', secondEmail);
    await btn('添加成员').click();
    await page.locator('.member-row', { hasText: secondEmail }).waitFor({ state: 'visible', timeout: 15000 });
    pass(`invited second user via 邀请成员 → 添加成员: ${secondEmail}`);
  } catch (err) {
    fail(`invite member failed: ${err.message.split('\n')[0]}`);
    await shot(page, 'e2e-settings-invite-failed.png').catch(() => {});
  }
  await shot(page, 'e2e-settings-01-team.png').catch(() => {});

  // Leave the account back in its personal space so later steps/seeded state are unaffected.
  try {
    const personal = page.locator('.space-row', { hasText: '个人空间' }).first();
    if ((await personal.count()) > 0 && (await personal.locator('.space-row__switch').count()) > 0) {
      await personal.locator('.space-row__switch').click();
      await page.waitForTimeout(1200);
      await personal.locator('.space-row__current').waitFor({ state: 'visible', timeout: 15000 });
      pass('switched back to the personal space');
    } else {
      note('no switch-back button found for the personal space (continuing in the team space)');
    }
  } catch (err) {
    fail(`switch back to personal space failed: ${err.message.split('\n')[0]}`);
  }
}

// ---- run ----------------------------------------------------------------------------
let failed = false;
try {
  const contentSteps = opts.steps.filter((s) => s !== 'login');
  if (contentSteps.length > 0 || opts.steps.includes('login')) {
    console.log('\n== Login (real OTP via UI) ==');
    const ok = await doLogin();
    if (!ok) failed = true;
  }
  if (!failed) {
    for (const name of contentSteps) {
      if (name === 'login') continue;
      if (name === 'shell') await doShell();
      else if (name === 'tour') await doTour();
      else if (name === 'editor') await doEditor();
      else if (name === 'knowledge') await doKnowledge();
      else if (name === 'research') await doResearch();
      else if (name === 'settings') await doSettings();
      else if (name === 'logout') await doLogout();
    }
  }
} catch (err) {
  failed = true;
  console.error(`[e2e] ERROR: ${err.stack || err}`);
} finally {
  reportBrowserErrors();
  console.log(`\n===== E2E ${failed || state.fails > 0 ? 'FAIL' : 'PASS'}: ${state.passes} passed, ${state.fails} failed; console=${state.consoleErrors.length} page=${state.pageErrors.length} requests=${state.failedRequests.length} http>=400=${state.httpErrors.length} =====`);
  console.log(`Screenshots: ${opts.out}`);
  await browser.close().catch(() => {});
  if (failed || state.fails > 0) process.exit(1);
  if (state.pageErrors.length > 0) {
    console.log('Uncaught page errors were reported; treating the run as failed.');
    process.exit(1);
  }
  if (opts.strict && state.consoleErrors.length > 0) {
    console.log('--strict: console errors were reported; exiting 2.');
    process.exit(2);
  }
  process.exit(0);
}
