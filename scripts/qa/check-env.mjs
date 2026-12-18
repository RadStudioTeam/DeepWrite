#!/usr/bin/env node
// Environment self-check for the DeepWrite sandbox QA setup.
//   node scripts/qa/check-env.mjs
// Verifies Playwright/Chromium (launch + render + CJK fonts) and reports PostgreSQL
// status. Exits 0 when Chromium works; PostgreSQL being down is reported but not fatal
// (run `scripts/dev-db.sh start`).
import fs from 'node:fs';
import path from 'node:path';
import { execFileSync, spawnSync } from 'node:child_process';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, '..', '..');
const SYSROOT = path.join(ROOT, '.tools', 'sysroot');
const manifestPath = path.join(ROOT, '.cache', 'ms-playwright', 'chromium_headless_shell-1260', 'INSTALLATION_COMPLETE');

process.env.LD_LIBRARY_PATH = [
  path.join(SYSROOT, 'usr', 'lib', 'x86_64-linux-gnu'),
  path.join(SYSROOT, 'lib', 'x86_64-linux-gnu'),
  process.env.LD_LIBRARY_PATH || '',
].filter(Boolean).join(':');
process.env.PLAYWRIGHT_BROWSERS_PATH ||= path.join(ROOT, '.cache', 'ms-playwright');
process.env.TMPDIR = path.join(ROOT, '.cache', 'tmp', 'playwright');
process.env.XDG_CONFIG_HOME = path.join(ROOT, '.cache', 'chromium', 'config');
process.env.XDG_CACHE_HOME = path.join(ROOT, '.cache', 'chromium', 'cache');
const fontsConf = path.join(SYSROOT, 'etc', 'fonts', 'fonts.conf');
if (fs.existsSync(fontsConf)) process.env.FONTCONFIG_FILE = fontsConf;
for (const d of [process.env.TMPDIR, process.env.XDG_CONFIG_HOME, process.env.XDG_CACHE_HOME]) fs.mkdirSync(d, { recursive: true });

const outPng = path.join(ROOT, '.cache', 'qa', 'env-check.png');
fs.mkdirSync(path.dirname(outPng), { recursive: true });

let failed = false;
function ok(msg) { console.log(`  OK   ${msg}`); }
function fail(msg) { console.log(`  FAIL ${msg}`); failed = true; }

console.log('== Host ==');
console.log(`  node ${process.version}`);
try {
  console.log(`  go   ${execFileSync(path.join(ROOT, '.tools', 'go', 'bin', 'go'), ['version'], { encoding: 'utf8' }).trim()}`);
} catch {
  console.log('  go   not found under .tools/go/bin');
}

console.log('== Chromium / Playwright ==');
try {
  const { chromium } = createRequire(import.meta.url)(path.join(ROOT, '.tools', 'qa', 'node_modules', 'playwright'));
  const browser = await chromium.launch({ headless: true, args: ['--no-sandbox', '--disable-dev-shm-usage'] });
  const page = await browser.newPage({ viewport: { width: 900, height: 240 } });
  await page.goto('data:text/html,<meta charset="utf-8"><title>en</title><body><h1>DeepWrite 深写 — ok 🚀</h1></body>');
  await page.screenshot({ path: outPng });
  const title = await page.title();
  ok(`launched Chromium ${browser.version()} (${chromium.executablePath()})`);
  ok(`rendered data URL, title=${JSON.stringify(title)}, screenshot=${outPng} (${fs.statSync(outPng).size} bytes)`);
  await browser.close();
} catch (err) {
  fail(`Chromium launch/render failed: ${err.message.split('\n')[0]}`);
  console.log('       try: node scripts/qa/fetch-sysroot-libs.mjs (then re-run this check)');
}
if (fs.existsSync(manifestPath)) ok(`headless shell present: ${path.dirname(manifestPath)}`);
else console.log(`  note headless-shell marker missing (${manifestPath}); default launch may fall back`);

console.log('== Fonts ==');
const fontDirs = ['truetype', 'opentype'].map((d) => path.join(SYSROOT, 'usr', 'share', 'fonts', d)).filter((d) => fs.existsSync(d));
if (fontDirs.length) ok(`font dirs extracted: ${fontDirs.join(', ')}`);
else fail('no fonts under .tools/sysroot/usr/share/fonts (CJK/emoji may render as tofu)');
if (fs.existsSync(fontsConf)) ok(`fontconfig: ${fontsConf}`);
else fail(`missing ${fontsConf}`);

console.log('== PostgreSQL ==');
const dbStatus = spawnSync('bash', [path.join(ROOT, 'scripts', 'dev-db.sh'), 'status'], { encoding: 'utf8' });
const dbText = (dbStatus.stdout || '') + (dbStatus.stderr || '');
if (dbStatus.status === 0) {
  ok(dbText.trim().split('\n').slice(0, 2).join(' | '));
  ok('pgvector extension check: run `scripts/dev-db.sh psql -c "select extversion from pg_extension where extname=\'vector\';"`');
} else {
  console.log('  note PostgreSQL is not running (not fatal for Chromium checks). Start with: scripts/dev-db.sh start');
}

console.log(failed ? '\nENVIRONMENT: PROBLEMS FOUND' : '\nENVIRONMENT: OK');
process.exit(failed ? 1 : 0);
