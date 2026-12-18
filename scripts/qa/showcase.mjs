#!/usr/bin/env node
// Showcase screenshots for the README from the seeded demo account.
//
//   node scripts/seed-demo.mjs                 # first: seed demo@deepwrite.local + .cache/qa/demo-seed.json
//   node scripts/qa/showcase.mjs               # then: clean 1440x1000 + mobile screenshots into .cache/qa/final
//
// Prerequisites: web app running at --base (default http://127.0.0.1:3000), API
// reachable through it, seeded manifest at .cache/qa/demo-seed.json, demo login
// with OTP_DEV_MODE=true (the script retries after the 60s OTP cooldown if the
// seed login just happened).
//
// Screenshots (1440x1000 unless noted):
//   01-login-1440.png, 02-dashboard-1440.png, 03-docs-1440.png,
//   04-editor-copilot-1440.png (featured doc + 续写 draft with KB sources),
//   05-knowledge-detail-1440.png (+ -full), 06-research-chat-1440.png,
//   07-usage-1440.png, 08-settings-team-1440.png, 09-knowledge-list-1440.png,
//   10-dashboard-mobile-390.png, 11-docs-mobile-390.png, 12-research-mobile-390.png,
//   13-editor-mobile-390.png
// Toasts are allowed to expire before capture so views are clean.
import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, '..', '..');
const SYSROOT = path.join(ROOT, '.tools', 'sysroot');
const PLAYWRIGHT_DIR = path.join(ROOT, '.tools', 'qa', 'node_modules', 'playwright');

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

function die(code, msg) {
  console.error(`[showcase] ERROR: ${msg}`);
  process.exit(code);
}

const opts = {
  base: (process.env.E2E_BASE_URL || 'http://127.0.0.1:3000').replace(/\/+$/, ''),
  out: path.join(ROOT, '.cache', 'qa', 'final'),
  manifest: path.join(ROOT, '.cache', 'qa', 'demo-seed.json'),
  timeout: 30000,
};
for (let i = 2; i < process.argv.length; i++) {
  const a = process.argv[i];
  const next = () => {
    if (i + 1 >= process.argv.length) die(1, `${a} needs a value`);
    return process.argv[++i];
  };
  if (a === '--base') opts.base = next().replace(/\/+$/, '');
  else if (a === '--out') opts.out = path.resolve(process.cwd(), next());
  else if (a === '--manifest') opts.manifest = path.resolve(process.cwd(), next());
  else if (a === '--timeout') opts.timeout = Number(next());
  else if (a === '-h' || a === '--help') {
    console.log('Usage: node scripts/qa/showcase.mjs [--base http://127.0.0.1:3000] [--out .cache/qa/final] [--manifest .cache/qa/demo-seed.json]');
    process.exit(0);
  } else die(1, `unknown option ${a}`);
}
if (!fs.existsSync(opts.manifest)) die(1, `manifest not found at ${opts.manifest}; run scripts/seed-demo.mjs first`);
const manifest = JSON.parse(fs.readFileSync(opts.manifest, 'utf8'));
const demo = manifest.user || { email: 'demo@deepwrite.local', name: '林知远' };
fs.mkdirSync(opts.out, { recursive: true });

const require = createRequire(import.meta.url);
const { chromium } = require(PLAYWRIGHT_DIR);

const browser = await chromium.launch({
  headless: true,
  args: ['--no-sandbox', '--disable-dev-shm-usage', '--disable-background-networking', '--force-color-profile=srgb'],
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
  deviceScaleFactor: 1,
  locale: 'zh-CN',
  timezoneId: 'Asia/Shanghai',
});
const page = await context.newPage();
page.setDefaultTimeout(opts.timeout);

const consoleErrors = [];
const pageErrors = [];
const failedRequests = [];
page.on('console', (m) => {
  if (m.type() === 'error') consoleErrors.push(m.text());
});
page.on('pageerror', (e) => pageErrors.push(e.message || String(e)));
page.on('requestfailed', (req) => {
  if (req.url().includes('/__nuxt_dev__/')) return;
  failedRequests.push(`${req.method()} ${req.url()} — ${req.failure()?.errorText || 'failed'}`);
});

const saved = [];
async function shot(name, { fullPage = false } = {}) {
  const file = path.join(opts.out, name);
  await page.screenshot({ path: file, fullPage });
  saved.push(name);
  console.log(`  saved ${name} (${fs.statSync(file).size} bytes)`);
}
function log(msg) {
  console.log(msg);
}
async function goto(route, waitFor) {
  await page.goto(`${opts.base}${route}`, { waitUntil: 'domcontentloaded', timeout: opts.timeout });
  await page.waitForLoadState('networkidle', { timeout: 4000 }).catch(() => {});
  if (waitFor) await page.waitForSelector(waitFor, { state: 'visible', timeout: opts.timeout });
}
async function waitNoToasts() {
  await page.waitForFunction(() => document.querySelectorAll('.toast').length === 0, null, { timeout: 8000 }).catch(() => {});
  await page.waitForTimeout(250);
}
async function settle(ms = 700) {
  await page.waitForTimeout(ms);
}

async function login() {
  log('== Login (demo@deepwrite.local, dev OTP) ==');
  await goto('/login', '#login-email');
  await settle(900);
  await shot('01-login-1440.png');
  await page.fill('#login-email', demo.email);
  await page.fill('#login-name', demo.name);

  let code = '';
  for (let attempt = 1; attempt <= 6 && !code; attempt++) {
    await page.locator('button.login__submit').click();
    // Wait for the on-page dev code or an error alert.
    let state = 'waiting';
    for (let i = 0; i < 50; i++) {
      if (await page.locator('[aria-label="开发模式验证码"]').isVisible().catch(() => false)) {
        state = 'code';
        break;
      }
      const err = (await page.locator('.login__error').first().innerText().catch(() => '')).trim();
      if (err) {
        state = 'error';
        break;
      }
      await page.waitForTimeout(200);
    }
    if (state === 'code') {
      code = (await page.locator('[aria-label="开发模式验证码"]').innerText()).trim();
      break;
    }
    const errText = (await page.locator('.login__error').first().innerText().catch(() => '')).trim();
    if (attempt < 6 && /频繁|稍后|稍候|too many|retry/i.test(errText)) {
      log(`  OTP throttled ("${errText}"); waiting 62s for the per-email cooldown...`);
      await page.waitForTimeout(62000);
      continue;
    }
    if (attempt < 6 && /dev server|unavailable|503|502|network|fetch/i.test(errText)) {
      // The shared dev server can restart under HMR while we are logging in; retry shortly.
      log(`  login request failed transiently ("${errText}"); retrying in 6s...`);
      await page.waitForTimeout(6000);
      continue;
    }
    throw new Error(`login code not available: ${errText || 'no dev code and no error message'}`);
  }
  if (!/^\d{6}$/.test(code)) throw new Error(`unexpected dev code: ${JSON.stringify(code)}`);
  await page.getByRole('button', { name: '填入验证码', exact: true }).click();
  await page.locator('button.login__submit').click();
  await page.waitForURL((u) => !u.pathname.startsWith('/login'), { timeout: opts.timeout });
  await page.waitForLoadState('networkidle', { timeout: 4000 }).catch(() => {});
  await page.waitForSelector('aside[aria-label="DeepWrite 主导航"]', { state: 'visible', timeout: opts.timeout });
  await waitNoToasts();
  log(`  logged in → ${page.url()}`);
}
async function switchSpace(spaceId) {
  const res = await page.request.post(`${opts.base}/api/v1/auth/switch-space`, { data: { space_id: spaceId } });
  if (!res.ok()) throw new Error(`switch-space → HTTP ${res.status()}`);
}

try {
  await login();

  // 02 — dashboard with seeded documents / runs / usage.
  log('== Dashboard ==');
  await goto('/app', '#dash-docs-title');
  await page.waitForFunction(
    (title) => document.body.innerText.includes(title),
    manifest.documents.featured.title,
    { timeout: 15000 },
  ).catch(() => {});
  await settle(1200);
  await waitNoToasts();
  await shot('02-dashboard-1440.png');

  // 03 — documents list.
  log('== Documents list ==');
  await goto('/app/docs', '.docs-items');
  await page.waitForFunction((t) => document.body.innerText.includes(t), manifest.documents.featured.title, { timeout: 15000 }).catch(() => {});
  await settle(800);
  await shot('03-docs-1440.png');

  // 04 — editor with a 续写 draft and KB sources in the copilot panel.
  log('== Editor + copilot ==');
  await goto(`/app/docs/${encodeURIComponent(manifest.documents.featured.id)}`, '.editor-content[role="textbox"]');
  await page.locator('.ed-status').filter({ hasText: '已保存' }).waitFor({ state: 'visible', timeout: 15000 }).catch(() => {});
  await settle(900);
  const rail = page.locator('#copilot-panel');
  if (!(await rail.isVisible().catch(() => false))) {
    const toggle = page.locator('button.ed-copilot-btn');
    if ((await toggle.count()) > 0) await toggle.first().click();
    await rail.waitFor({ state: 'visible', timeout: 8000 }).catch(() => {});
  }
  // Pick the place-and-space KB as the copilot source so the draft shows citations.
  const kb = manifest.knowledgeBases.find((k) => k.name.includes('地方志')) || manifest.knowledgeBases[0];
  try {
    const kbLabel = page.locator('.cp-kb', { hasText: kb.name }).first();
    await kbLabel.waitFor({ state: 'visible', timeout: 10000 });
    await kbLabel.click();
    await page.waitForFunction(
      (name) => {
        const label = [...document.querySelectorAll('.cp-kb')].find((el) => el.textContent.includes(name));
        return Boolean(label && label.querySelector('input:checked'));
      },
      kb.name,
      { timeout: 5000 },
    );
    log(`  selected KB source for copilot: ${kb.name}`);
  } catch (err) {
    log(`  WARN could not select KB in copilot (${err.message.split('\n')[0]}); continuing without sources`);
  }
  await page.locator('.cp-action').filter({ hasText: '续写' }).first().click();
  await page.getByRole('button', { name: '插入到文档', exact: true }).waitFor({ state: 'visible', timeout: 90000 });
  await settle(900);
  await shot('04-editor-copilot-1440.png');
  await page.getByRole('button', { name: '放弃', exact: true }).click().catch(() => {});
  await settle(400);

  // 05 — knowledge base detail (top: name, stats, sources).
  log('== Knowledge detail ==');
  const kb1 = manifest.knowledgeBases[0];
  await goto(`/app/knowledge/${encodeURIComponent(kb1.id)}`, '.kb-detail-title');
  await page.waitForFunction(
    (n) => document.querySelectorAll('.source .badge-ok').length >= n,
    kb1.sourceCount || 3,
    { timeout: 20000 },
  ).catch(() => {});
  await settle(1000);
  await shot('05-knowledge-detail-1440.png');
  await shot('05-knowledge-detail-full-1440.png', { fullPage: true });

  // 06 — research chat with citations visible.
  log('== Research chat ==');
  const conv = manifest.conversations[0];
  await goto(`/app/research?c=${encodeURIComponent(conv.id)}`, '.cites');
  await settle(1000);
  await page.locator('.thread-scroll').evaluate((el) => el.scrollTo(0, el.scrollHeight)).catch(() => {});
  await settle(500);
  await shot('06-research-chat-1440.png');

  // 07 — usage & runs.
  log('== Usage ==');
  await goto('/app/usage', 'h1.usage-head__title');
  await settle(1400);
  await waitNoToasts();
  await shot('07-usage-1440.png');
  await shot('07-usage-full-1440.png', { fullPage: true }).catch(() => {});

  // 08 — settings while the team space is active (spaces, members, audit).
  log('== Settings (team space) ==');
  await switchSpace(manifest.teamSpace.id);
  await goto('/app/settings', '#settings-spaces-title');
  await page.waitForFunction(() => document.querySelectorAll('.member-row').length >= 3, null, { timeout: 20000 }).catch(() => {});
  await settle(1400);
  await waitNoToasts();
  await shot('08-settings-team-1440.png');
  await shot('08-settings-team-full-1440.png', { fullPage: true }).catch(() => {});
  await switchSpace(manifest.personalSpace.id);
  await settle(300);

  // 09 — knowledge bases list.
  log('== Knowledge list ==');
  await goto('/app/knowledge', '.kb-grid, .kb-empty');
  await settle(1000);
  await waitNoToasts();
  await shot('09-knowledge-list-1440.png');

  // Mobile views (same session, 390x844).
  log('== Mobile (390x844) ==');
  await page.setViewportSize({ width: 390, height: 844 });
  await goto('/app', '#dash-docs-title');
  await settle(1200);
  await waitNoToasts();
  await shot('10-dashboard-mobile-390.png');
  await goto('/app/docs', '.docs-items');
  await settle(900);
  await shot('11-docs-mobile-390.png');
  await goto(`/app/research?c=${encodeURIComponent(conv.id)}`, '.cites');
  await settle(900);
  await page.locator('.thread-scroll').evaluate((el) => el.scrollTo(0, el.scrollHeight)).catch(() => {});
  await settle(400);
  await shot('12-research-mobile-390.png');
  await goto(`/app/docs/${encodeURIComponent(manifest.documents.featured.id)}`, '.editor-content[role="textbox"]');
  await settle(900);
  await shot('13-editor-mobile-390.png');

  log(`\nCaptured ${saved.length} screenshots in ${opts.out}`);
} catch (err) {
  console.error(`[showcase] ERROR: ${err.stack || err}`);
  await shot('99-failure.png').catch(() => {});
  process.exitCode = 1;
} finally {
  if (consoleErrors.length) {
    console.log(`\n--- console errors (${consoleErrors.length}) ---`);
    for (const m of [...new Set(consoleErrors)].slice(0, 10)) console.log(`  - ${m}`);
  }
  if (pageErrors.length) {
    console.log(`\n--- page errors (${pageErrors.length}) ---`);
    for (const m of [...new Set(pageErrors)].slice(0, 10)) console.log(`  - ${m}`);
  }
  if (failedRequests.length) {
    console.log(`\n--- failed requests (${failedRequests.length}) ---`);
    for (const m of [...new Set(failedRequests)].slice(0, 10)) console.log(`  - ${m}`);
  }
  await browser.close().catch(() => {});
  console.log(`\n===== SHOWCASE ${process.exitCode ? 'FAIL' : 'OK'}: ${saved.length} screenshots, console=${consoleErrors.length} page=${pageErrors.length} requests=${failedRequests.length} =====`);
  if (pageErrors.length) process.exitCode = 1;
}
process.exit(process.exitCode || 0);
