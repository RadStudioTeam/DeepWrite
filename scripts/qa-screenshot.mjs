#!/usr/bin/env node
// DeepWrite QA screenshot helper — headless Chromium via Playwright, self-contained
// for this rootless sandbox (uses the Chromium + shared libraries under .tools/.cache).
//
// Usage:
//   node scripts/qa-screenshot.mjs <url> <out.png> [options]
//
// Options:
//   --width <px>             viewport width (default 1440)
//   --height <px>            viewport height (default 1000)
//   --full                   capture the full scrollable page (default: viewport only)
//   --wait <ms>              extra settle delay after load (default 800)
//   --wait-for <selector>    wait for a CSS selector before screenshotting
//   --timeout <ms>           navigation/selector timeout (default 30000)
//   --color-scheme <mode>    light | dark (emulate prefers-color-scheme)
//   --no-network-idle        skip the short network-idle wait after load
//   --fail-on-error          exit 2 if console/page/request/HTTP errors were seen
//   --verbose                print the Chromium executable/version used
//   -h, --help               show this help
//
// Output: page title, final URL, console errors, uncaught page errors, failed
// requests and HTTP >= 400 responses, then the saved PNG path/size.
// Exit codes: 0 ok, 1 navigation/screenshot failure, 2 --fail-on-error tripped,
//             3 environment/Playwright missing.
//
// The script configures LD_LIBRARY_PATH (sysroot), FONTCONFIG_FILE, TMPDIR and
// PLAYWRIGHT_BROWSERS_PATH itself; you can also `source scripts/qa/env.sh` in a shell.
// To install/refresh the environment see scripts/qa/README.md.

import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, '..');
const SYSROOT = path.join(ROOT, '.tools', 'sysroot');
const PLAYWRIGHT_DIR = path.join(ROOT, '.tools', 'qa', 'node_modules', 'playwright');

// ---- environment (must be in place before Playwright launches Chromium) ----------
const sysrootLibdirs = [
  path.join(SYSROOT, 'usr', 'lib', 'x86_64-linux-gnu'),
  path.join(SYSROOT, 'lib', 'x86_64-linux-gnu'),
];
process.env.LD_LIBRARY_PATH = [...sysrootLibdirs, process.env.LD_LIBRARY_PATH || '']
  .filter(Boolean)
  .join(':');
process.env.PLAYWRIGHT_BROWSERS_PATH =
  process.env.PLAYWRIGHT_BROWSERS_PATH || path.join(ROOT, '.cache', 'ms-playwright');
process.env.TMPDIR = path.join(ROOT, '.cache', 'tmp', 'playwright');
process.env.XDG_CONFIG_HOME = path.join(ROOT, '.cache', 'chromium', 'config');
process.env.XDG_CACHE_HOME = path.join(ROOT, '.cache', 'chromium', 'cache');
const fontsConf = path.join(SYSROOT, 'etc', 'fonts', 'fonts.conf');
if (fs.existsSync(fontsConf)) process.env.FONTCONFIG_FILE = fontsConf;
for (const d of [process.env.TMPDIR, process.env.XDG_CONFIG_HOME, process.env.XDG_CACHE_HOME]) {
  fs.mkdirSync(d, { recursive: true });
}

const HELP = `DeepWrite QA screenshot helper (headless Chromium via Playwright)

Usage:
  node scripts/qa-screenshot.mjs <url> <out.png> [options]

Options:
  --width <px>             viewport width (default 1440)
  --height <px>            viewport height (default 1000)
  --full                   capture the full scrollable page (default: viewport only)
  --wait <ms>              extra settle delay after load (default 800)
  --wait-for <selector>    wait for a CSS selector before screenshotting
  --timeout <ms>           navigation/selector timeout (default 30000)
  --color-scheme <mode>    light | dark (emulate prefers-color-scheme)
  --no-network-idle        skip the short network-idle wait after load
  --fail-on-error          exit 2 if console/page/request/HTTP errors were seen
  --verbose                print the Chromium executable/version used
  -h, --help               show this help

Examples:
  node scripts/qa-screenshot.mjs http://127.0.0.1:3000/ .cache/qa/home.png
  node scripts/qa-screenshot.mjs http://127.0.0.1:3000/ .cache/qa/home-full.png --full --wait 1500
  node scripts/qa-screenshot.mjs http://127.0.0.1:3000/login .cache/qa/login.png --wait-for "form"
  node scripts/qa-screenshot.mjs http://127.0.0.1:3000/ .cache/qa/home-dark.png --color-scheme dark

Exit codes: 0 ok, 1 navigation/screenshot failure, 2 --fail-on-error tripped,
            3 environment/Playwright missing.
`;

function die(code, msg) {
  console.error(`[qa-screenshot] ERROR: ${msg}`);
  process.exit(code);
}

function parseArgs(argv) {
  const opts = {
    width: 1440,
    height: 1000,
    full: false,
    wait: 800,
    waitFor: null,
    timeout: 30000,
    colorScheme: null,
    networkIdle: true,
    failOnError: false,
    verbose: false,
  };
  const positional = [];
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
      case '--width':
        opts.width = Number(next());
        break;
      case '--height':
        opts.height = Number(next());
        break;
      case '--wait':
        opts.wait = Number(next());
        break;
      case '--wait-for':
        opts.waitFor = next();
        break;
      case '--timeout':
        opts.timeout = Number(next());
        break;
      case '--color-scheme': {
        const mode = next();
        if (!['light', 'dark'].includes(mode)) die(1, `--color-scheme must be light or dark (got ${mode})`);
        opts.colorScheme = mode;
        break;
      }
      case '--full':
        opts.full = true;
        break;
      case '--no-network-idle':
        opts.networkIdle = false;
        break;
      case '--fail-on-error':
        opts.failOnError = true;
        break;
      case '--verbose':
        opts.verbose = true;
        break;
      default:
        if (a.startsWith('--')) die(1, `unknown option ${a} (try --help)`);
        positional.push(a);
    }
  }
  if (positional.length < 2) die(1, 'missing <url> and/or <out.png> (try --help)');
  if (positional.length > 2) die(1, `unexpected argument: ${positional[2]}`);
  const [url, out] = positional;
  if (!Number.isFinite(opts.width) || opts.width <= 0) die(1, '--width must be a positive number');
  if (!Number.isFinite(opts.height) || opts.height <= 0) die(1, '--height must be a positive number');
  if (!Number.isFinite(opts.wait) || opts.wait < 0) die(1, '--wait must be >= 0');
  if (!Number.isFinite(opts.timeout) || opts.timeout <= 0) die(1, '--timeout must be > 0');
  return { opts, url, out };
}

const { opts, url, out } = parseArgs(process.argv.slice(2));
const outPath = path.resolve(process.cwd(), out);
fs.mkdirSync(path.dirname(outPath), { recursive: true });

// ---- load Playwright -----------------------------------------------------------------
if (!fs.existsSync(PLAYWRIGHT_DIR)) {
  die(
    3,
    `Playwright is not installed at ${PLAYWRIGHT_DIR}. See scripts/qa/README.md ` +
      `(npm --prefix .tools/qa install playwright, then download browsers).`,
  );
}
const require = createRequire(import.meta.url);
const { chromium } = require(PLAYWRIGHT_DIR);

const args = [
  '--no-sandbox',
  '--disable-dev-shm-usage',
  '--disable-background-networking',
  '--force-color-profile=srgb',
];
const launchOptions = { headless: true, args };

function log(line = '') {
  process.stdout.write(`${line}\n`);
}

async function launch() {
  try {
    return await chromium.launch(launchOptions);
  } catch (firstErr) {
    // Fallback: use the full Chromium binary with the new headless mode.
    try {
      const browser = await chromium.launch({ ...launchOptions, channel: 'chromium' });
      console.error(`[qa-screenshot] WARN: default headless-shell launch failed, used full Chromium instead: ${firstErr.message.split('\n')[0]}`);
      return browser;
    } catch (secondErr) {
      die(
        1,
        `could not launch Chromium.\n  default headless shell: ${firstErr.message.split('\n')[0]}\n  full chromium: ${secondErr.message.split('\n')[0]}\n` +
          `  Try: node scripts/qa/fetch-sysroot-libs.mjs && node scripts/qa/check-env.mjs`,
      );
    }
  }
}

const browser = await launch();
let exitCode = 0;
try {
  if (opts.verbose) {
    log(`[qa-screenshot] chromium: ${chromium.executablePath()}`);
    log(`[qa-screenshot] browser: ${browser.version()}`);
  }
  const context = await browser.newContext({
    viewport: { width: opts.width, height: opts.height },
    deviceScaleFactor: 1,
    ...(opts.colorScheme ? { colorScheme: opts.colorScheme } : {}),
  });
  const page = await context.newPage();

  const consoleErrors = [];
  const pageErrors = [];
  const failedRequests = [];
  const httpErrors = [];
  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      const loc = msg.location();
      const where = loc && loc.url ? ` (${loc.url}:${loc.lineNumber ?? 0})` : '';
      consoleErrors.push(`${msg.text()}${where}`);
    }
  });
  page.on('pageerror', (err) => pageErrors.push(err.message || String(err)));
  page.on('requestfailed', (req) => {
    const failure = req.failure();
    failedRequests.push(`${req.method()} ${req.url()} — ${failure ? failure.errorText : 'failed'}`);
  });
  page.on('response', (res) => {
    if (res.status() >= 400) httpErrors.push(`${res.status()} ${res.request().method()} ${res.url()}`);
  });

  log(`[qa-screenshot] url: ${url}`);
  let status = null;
  try {
    const response = await page.goto(url, { waitUntil: 'load', timeout: opts.timeout });
    status = response ? response.status() : null;
  } catch (err) {
    log(`[qa-screenshot] navigation FAILED: ${err.message.split('\n')[0]}`);
    log(`[qa-screenshot] title: ${await page.title().catch(() => '')}`);
    for (const [label, list] of [
      ['console errors', consoleErrors],
      ['page errors', pageErrors],
      ['failed requests', failedRequests],
    ]) {
      if (list.length) {
        log(`--- ${label} (${list.length}) ---`);
        for (const item of list) log(`  ${item}`);
      }
    }
    process.exitCode = 1;
    await browser.close();
    // Top-level await + explicit close; avoid running the rest.
    process.exit(1);
  }

  if (opts.networkIdle) {
    // Best-effort: SPAs often fetch data right after `load`. Cap the wait.
    await page.waitForLoadState('networkidle', { timeout: Math.min(3000, opts.timeout) }).catch(() => {});
  }
  if (opts.waitFor) {
    try {
      await page.waitForSelector(opts.waitFor, { timeout: opts.timeout, state: 'visible' });
    } catch (err) {
      log(`[qa-screenshot] wait-for selector FAILED: ${opts.waitFor} (${err.message.split('\n')[0]})`);
      exitCode = 1;
    }
  }
  if (opts.wait > 0) await page.waitForTimeout(opts.wait);

  const title = await page.title().catch(() => '');
  const finalUrl = page.url();
  await page.screenshot({ path: outPath, fullPage: opts.full });
  const size = fs.statSync(outPath).size;

  log(`[qa-screenshot] title: ${JSON.stringify(title)}`);
  if (status !== null) log(`[qa-screenshot] http status: ${status}`);
  if (finalUrl !== url) log(`[qa-screenshot] final url: ${finalUrl}`);
  log(
    `[qa-screenshot] viewport: ${opts.width}x${opts.height}${opts.full ? ' (full page)' : ''}` +
      `${opts.colorScheme ? `, color-scheme=${opts.colorScheme}` : ''}`,
  );
  log(`[qa-screenshot] saved: ${outPath} (${size} bytes)`);

  const sections = [
    ['console errors', consoleErrors],
    ['page errors', pageErrors],
    ['failed requests', failedRequests],
    ['http errors (>=400)', httpErrors],
  ];
  for (const [label, list] of sections) {
    log(`[qa-screenshot] ${label}: ${list.length}`);
    for (const item of list) log(`  - ${item}`);
  }

  const hasErrors =
    consoleErrors.length + pageErrors.length + failedRequests.length + httpErrors.length > 0;
  if (hasErrors && opts.failOnError) {
    log('[qa-screenshot] --fail-on-error: page reported errors, exiting 2');
    exitCode = 2;
  }
  await context.close();
} catch (err) {
  console.error(`[qa-screenshot] ERROR: ${err.stack || err}`);
  exitCode = 1;
} finally {
  await browser.close().catch(() => {});
}
process.exit(exitCode);
