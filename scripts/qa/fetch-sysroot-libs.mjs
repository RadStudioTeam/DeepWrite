#!/usr/bin/env node
// Fetch Debian (bookworm) packages + their dependency closure from deb.debian.org and
// extract them into .tools/sysroot. Used to make Playwright Chromium (and the earlier
// PostgreSQL) runnable inside this rootless sandbox without apt-get.
//
// Usage:
//   node scripts/qa/fetch-sysroot-libs.mjs                # default: Chromium runtime deps + fonts
//   node scripts/qa/fetch-sysroot-libs.mjs --print        # resolve + print package list only
//   node scripts/qa/fetch-sysroot-libs.mjs pkg1 pkg2 ...  # custom root package set
//
// Notes:
//  * Packages already installed on the system (dpkg-query) are skipped; the system
//    loader provides them. Core libc/libstdc++ are therefore never shadowed.
//  * .tools/Packages.gz is the Debian bookworm main amd64 package index. If missing,
//    it is downloaded automatically.
//  * .deb files are cached under .cache/debs/sysroot/.
//  * A fontconfig config pointing at .tools/sysroot/usr/share/fonts is generated at
//    .tools/sysroot/etc/fonts/fonts.conf (use FONTCONFIG_FILE=... when launching Chromium).
import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';
import { Readable } from 'node:stream';
import { pipeline } from 'node:stream/promises';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, '..', '..');
const TOOLS = path.join(ROOT, '.tools');
const SYSROOT = path.join(TOOLS, 'sysroot');
const DEB_CACHE = path.join(ROOT, '.cache', 'debs', 'sysroot');
const PACKAGES_GZ = path.join(TOOLS, 'Packages.gz');
const MIRROR = process.env.DEBIAN_MIRROR || 'https://deb.debian.org/debian';

const CHROMIUM_ROOTS = [
  // Playwright's Debian 12 dependency set for Chromium headless.
  'libasound2', 'libatk-bridge2.0-0', 'libatk1.0-0', 'libatspi2.0-0',
  'libcairo2', 'libcups2', 'libdbus-1-3', 'libdrm2', 'libgbm1',
  'libglib2.0-0', 'libnspr4', 'libnss3', 'libpango-1.0-0',
  'libx11-6', 'libxcb1', 'libxcomposite1', 'libxdamage1', 'libxext6',
  'libxfixes3', 'libxkbcommon0', 'libxrandr2',
  'libfontconfig1', 'libfreetype6', 'libxrender1', 'libxi6', 'libxtst6',
];
const FONT_ROOTS = [
  'fonts-dejavu-core', 'fonts-liberation', 'fonts-unifont',
  'fonts-noto-color-emoji', 'fonts-noto-cjk',
];

const args = process.argv.slice(2);
const printOnly = args.includes('--print');
const customRoots = args.filter((a) => !a.startsWith('--'));
const roots = customRoots.length ? customRoots : [...CHROMIUM_ROOTS, ...FONT_ROOTS];

function installedPackages() {
  try {
    const out = execFileSync('dpkg-query', ['-W', '-f=${Package}\\n'], { encoding: 'utf8' });
    return new Set(out.split('\n').map((s) => s.trim()).filter(Boolean));
  } catch {
    return new Set();
  }
}

function parseStanzas(text) {
  const byName = new Map();
  for (const stanza of text.split(/\n\n+/)) {
    const fields = {};
    let last = null;
    for (const line of stanza.split('\n')) {
      if (!line.trim()) continue;
      if (/^\s/.test(line) && last) {
        fields[last] += ' ' + line.trim();
        continue;
      }
      const idx = line.indexOf(':');
      if (idx <= 0) continue;
      last = line.slice(0, idx);
      fields[last] = line.slice(idx + 1).trim();
    }
    if (fields.Package && !byName.has(fields.Package)) byName.set(fields.Package, fields);
  }
  return byName;
}

function parseDepClauses(value) {
  if (!value) return [];
  return value
    .split(',')
    .map((clause) =>
      clause
        .split('|')
        .map((alt) => alt.trim().replace(/\(.*?\)/g, '').replace(/:.*$/, '').trim())
        .filter(Boolean),
    )
    .filter((alts) => alts.length);
}

async function ensurePackagesIndex() {
  if (fs.existsSync(PACKAGES_GZ)) return;
  console.log(`[sysroot] downloading Packages.gz from ${MIRROR} ...`);
  const res = await fetch(`${MIRROR}/dists/bookworm/main/binary-amd64/Packages.gz`);
  if (!res.ok) throw new Error(`Packages.gz download failed: HTTP ${res.status}`);
  fs.mkdirSync(TOOLS, { recursive: true });
  fs.writeFileSync(PACKAGES_GZ, Buffer.from(await res.arrayBuffer()));
}

async function downloadDeb(fields) {
  const base = path.basename(fields.Filename);
  const dest = path.join(DEB_CACHE, base);
  const expected = fields.Size ? Number(fields.Size) : 0;
  if (fs.existsSync(dest) && fs.statSync(dest).size > 0) {
    // Reuse only complete downloads (previous runs may have been interrupted).
    if (!expected || fs.statSync(dest).size === expected) return dest;
    fs.rmSync(dest, { force: true });
  }
  fs.mkdirSync(DEB_CACHE, { recursive: true });
  const url = `${MIRROR}/${fields.Filename}`;
  const res = await fetch(url);
  if (!res.ok || !res.body) throw new Error(`download failed ${url}: HTTP ${res.status}`);
  const tmp = `${dest}.part`;
  await pipeline(Readable.fromWeb(res.body), fs.createWriteStream(tmp));
  if (expected && fs.statSync(tmp).size !== expected) {
    const got = fs.statSync(tmp).size;
    fs.rmSync(tmp, { force: true });
    throw new Error(`size mismatch for ${base}: got ${got}, expected ${expected}`);
  }
  fs.renameSync(tmp, dest);
  return dest;
}

async function main() {
  await ensurePackagesIndex();
  const text = zlib.gunzipSync(fs.readFileSync(PACKAGES_GZ)).toString('utf8');
  const byName = parseStanzas(text);
  const installed = installedPackages();

  // Virtual package -> provider (first provider listed in the index).
  const providers = new Map();
  for (const f of byName.values()) {
    for (const p of (f.Provides || '').split(',')) {
      const name = p.trim().replace(/\(.*?\)/g, '').replace(/:.*$/, '').trim();
      if (name && !providers.has(name)) providers.set(name, f.Package);
    }
  }

  // BFS over Depends; skip packages already present on the system.
  const selected = new Map();
  const queue = [...roots];
  const seen = new Set();
  const unresolved = [];
  while (queue.length) {
    let name = queue.shift();
    if (seen.has(name)) continue;
    seen.add(name);
    if (installed.has(name)) continue;
    let fields = byName.get(name);
    if (!fields) {
      const prov = providers.get(name);
      if (prov && !installed.has(prov)) {
        name = prov;
        fields = byName.get(name);
        if (selected.has(name) || installed.has(name)) continue;
      }
    }
    if (!fields) {
      unresolved.push(name);
      continue;
    }
    if (selected.has(name)) continue;
    selected.set(name, fields);
    for (const alts of parseDepClauses(fields.Depends)) {
      const pick = alts.find((a) => installed.has(a) || byName.has(a) || providers.has(a));
      if (!pick) {
        unresolved.push(alts.join(' | '));
        continue;
      }
      if (installed.has(pick)) continue;
      queue.push(byName.has(pick) ? pick : providers.get(pick) || pick);
    }
  }

  const pkgs = [...selected.values()].sort((a, b) => a.Package.localeCompare(b.Package));
  console.log(`[sysroot] ${pkgs.length} packages to fetch/extract (${roots.length} roots); ${installed.size} system packages skipped`);
  if (unresolved.length) console.log(`[sysroot] unresolved/virtual deps (ignored): ${[...new Set(unresolved)].join(', ')}`);
  if (printOnly) {
    for (const f of pkgs) console.log(`  ${f.Package} ${f.Version} (${f.Size || '?'} bytes)`);
    return;
  }

  fs.mkdirSync(SYSROOT, { recursive: true });
  let done = 0;
  let failed = 0;
  const concurrency = 6;
  let next = 0;
  async function worker() {
    while (next < pkgs.length) {
      const f = pkgs[next++];
      try {
        const deb = await downloadDeb(f);
        execFileSync('dpkg-deb', ['-x', deb, SYSROOT], { stdio: 'pipe' });
        done++;
        if (done % 10 === 0 || done === pkgs.length) console.log(`[sysroot] extracted ${done}/${pkgs.length}`);
      } catch (err) {
        failed++;
        console.error(`[sysroot] FAILED ${f.Package}: ${err.message}`);
      }
    }
  }
  await Promise.all(Array.from({ length: concurrency }, () => worker()));

  // Fontconfig reads /etc/fonts/fonts.conf by default; point FONTCONFIG_FILE at this
  // one so the fonts extracted above are discoverable without root.
  const fontsConf = path.join(SYSROOT, 'etc', 'fonts', 'fonts.conf');
  fs.mkdirSync(path.dirname(fontsConf), { recursive: true });
  fs.writeFileSync(
    fontsConf,
    `<?xml version="1.0"?>\n<!DOCTYPE fontconfig SYSTEM "urn:fontconfig:fonts.dtd">\n` +
      `<fontconfig>\n` +
      `  <dir>${path.join(SYSROOT, 'usr', 'share', 'fonts')}</dir>\n` +
      `  <dir>${path.join(SYSROOT, 'usr', 'local', 'share', 'fonts')}</dir>\n` +
      `  <cachedir>${path.join(ROOT, '.cache', 'fontconfig')}</cachedir>\n` +
      `</fontconfig>\n`,
  );
  console.log(`[sysroot] wrote ${fontsConf}`);
  if (failed) {
    console.error(`[sysroot] ${failed} package(s) failed`);
    process.exitCode = 1;
  }
}

main().catch((err) => {
  console.error(`[sysroot] fatal: ${err.stack || err}`);
  process.exit(1);
});
