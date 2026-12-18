#!/usr/bin/env node
// Seed a rich demo account for DeepWrite showcase screenshots / manual review.
//
//   node scripts/seed-demo.mjs                 # API_URL default http://127.0.0.1:8080
//   API_URL=http://127.0.0.1:8080 node scripts/seed-demo.mjs
//
// Uses the public HTTP API only (dev OTP login), so it works against a memory or
// Postgres-backed API in development mode (OTP_DEV_MODE=true; the default). It:
//   * signs in as demo@deepwrite.local (display name 林知远),
//   * creates 4 substantive Chinese documents in the personal space,
//   * creates 2 knowledge bases with 3 ready sources each (notes + uploaded .txt),
//   * runs 2 RAG research conversations (renamed) and 1 AI compose run,
//   * creates a team space 比较文学与数字人文课题组 with two members (陈雨 admin,
//     苏文 member) and one team document,
//   * writes a manifest to .cache/qa/demo-seed.json for scripts/qa/showcase.mjs.
//
// Re-running creates another set of content: the team space and member accounts
// are reused, documents/KBs/conversations are added again. If the API runs with
// a memory store, restarting it wipes the data — re-run this script afterwards.
//
// Notes: the OTP flow is rate limited per email (1/60s, 5/hour). If a login is
// throttled the script waits for Retry-After and retries. Creating the two member
// accounts costs two more OTP emails (per-IP budget 30/hour).
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, '..');
const API_RAW = (process.env.API_URL || 'http://127.0.0.1:8080').replace(/\/+$/, '');
const BASE = API_RAW.endsWith('/api/v1') ? API_RAW : `${API_RAW}/api/v1`;
const OUT_DIR = path.join(ROOT, '.cache', 'qa');
const MANIFEST = process.env.SEED_MANIFEST || path.join(OUT_DIR, 'demo-seed.json');

const DEMO_EMAIL = 'demo@deepwrite.local';
const DEMO_NAME = '林知远';
const TEAM_NAME = '比较文学与数字人文课题组';
const MEMBERS = [
  { email: 'chen.yu@deepwrite.local', name: '陈雨', role: 'admin' },
  { email: 'su.wen@deepwrite.local', name: '苏文', role: 'member' },
];

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
function info(msg) {
  console.log(`[seed] ${msg}`);
}
function ok(msg) {
  console.log(`[seed] ✓ ${msg}`);
}

// ---- minimal cookie-aware API client (Node fetch, no dependencies) -------------------
class Api {
  constructor(base) {
    this.base = base;
    this.cookies = new Map();
  }
  cookieHeader() {
    return [...this.cookies].map(([k, v]) => `${k}=${v}`).join('; ');
  }
  store(res) {
    const lines = typeof res.headers.getSetCookie === 'function' ? res.headers.getSetCookie() : [];
    for (const line of lines) {
      const [pair] = line.split(';');
      const idx = pair.indexOf('=');
      if (idx <= 0) continue;
      const name = pair.slice(0, idx).trim();
      const value = pair.slice(idx + 1).trim();
      if (!value || /max-age=0/i.test(line)) this.cookies.delete(name);
      else this.cookies.set(name, value);
    }
  }
  async raw(method, p, { json, form } = {}) {
    const headers = { Accept: 'application/json' };
    let body;
    if (json !== undefined) {
      headers['Content-Type'] = 'application/json';
      body = JSON.stringify(json);
    } else if (form) {
      body = form; // fetch adds the multipart boundary itself
    }
    if (this.cookies.size) headers.Cookie = this.cookieHeader();
    const res = await fetch(this.base + p, { method, headers, body, signal: AbortSignal.timeout(150000) });
    this.store(res);
    const text = await res.text();
    let parsed = null;
    try {
      parsed = text ? JSON.parse(text) : null;
    } catch {
      parsed = null;
    }
    return { status: res.status, body: parsed, text, headers: res.headers };
  }
  // One transparent refresh attempt when the 15-minute access cookie expires mid-seed.
  async call(method, p, opts = {}) {
    let res = await this.raw(method, p, opts);
    if (res.status === 401 && !p.startsWith('/auth/')) {
      const refreshed = await this.raw('POST', '/auth/refresh');
      if (refreshed.status === 200) res = await this.raw(method, p, opts);
    }
    return res;
  }
}

async function apiJson(api, method, p, opts = {}) {
  const res = await api.call(method, p, opts);
  if (res.status < 200 || res.status >= 300) {
    const detail = res.body?.error ? `${res.body.error.code}: ${res.body.error.message}` : res.text.slice(0, 240);
    throw new Error(`${method} ${p} → HTTP ${res.status} (${detail})`);
  }
  return res.body?.data ?? res.body;
}

function parseSSE(text) {
  const events = [];
  let ev = 'message';
  let data = [];
  const flush = () => {
    if (!data.length) return;
    let parsed;
    try {
      parsed = JSON.parse(data.join('\n'));
    } catch {
      parsed = null;
    }
    events.push({ event: ev, data: parsed });
    data = [];
  };
  for (const line of text.split(/\r?\n/)) {
    if (line === '') {
      flush();
      ev = 'message';
      continue;
    }
    if (line.startsWith(':')) continue;
    if (line.startsWith('event:')) {
      ev = line.slice(6).trim();
      continue;
    }
    if (line.startsWith('data:')) data.push(line.slice(5).replace(/^ /, ''));
  }
  flush();
  return events;
}

// OTP login with Retry-After handling (1 request / 60s / email).
async function loginApi(api, email, name) {
  for (let attempt = 1; attempt <= 4; attempt++) {
    const res = await api.raw('POST', '/auth/otp/request', { json: { email } });
    if (res.status === 429) {
      const retry = Number(res.headers.get('retry-after') || 60);
      const wait = Math.min(Math.max(retry, 5), 90);
      info(`OTP for ${email} throttled (429); waiting ${wait}s (attempt ${attempt}/4)`);
      await sleep((wait + 2) * 1000);
      continue;
    }
    if (res.status !== 200) throw new Error(`OTP request failed: HTTP ${res.status} ${res.text.slice(0, 200)}`);
    const code = res.body?.data?.dev_code;
    if (!code) {
      throw new Error('OTP request returned no dev_code — the API must run with OTP_DEV_MODE=true (development config)');
    }
    const verify = await api.raw('POST', '/auth/otp/verify', { json: { email, code, name } });
    if (verify.status !== 200) throw new Error(`OTP verify failed: HTTP ${verify.status} ${verify.text.slice(0, 200)}`);
    return verify.body.data;
  }
  throw new Error(`could not sign in ${email}: OTP requests kept being rate limited`);
}

async function ensureAccount(email, name) {
  const api = new Api(BASE);
  const payload = await loginApi(api, email, name);
  return { api, payload };
}

async function waitSourceReady(api, kbId, sourceId, timeoutMs = 45000) {
  const start = Date.now();
  for (;;) {
    const src = await apiJson(api, 'GET', `/knowledge-bases/${kbId}/sources/${sourceId}`);
    if (src.status === 'ready') return src;
    if (src.status === 'failed') throw new Error(`source failed: ${src.error || 'unknown error'}`);
    if (Date.now() - start > timeoutMs) throw new Error(`source not ready after ${timeoutMs}ms (status=${src.status})`);
    await sleep(450);
  }
}

async function addNoteSource(api, kbId, title, content) {
  const src = await apiJson(api, 'POST', `/knowledge-bases/${kbId}/sources/text`, { json: { title, content } });
  const ready = await waitSourceReady(api, kbId, src.id);
  return { id: src.id, title, status: ready.status, chunks: ready.chunk_count };
}

async function addFileSource(api, kbId, filename, content) {
  const form = new FormData();
  form.append('file', new Blob([content], { type: 'text/plain' }), filename);
  const src = await apiJson(api, 'POST', `/knowledge-bases/${kbId}/sources/file`, { form });
  const ready = await waitSourceReady(api, kbId, src.id);
  return { id: src.id, title: filename, status: ready.status, chunks: ready.chunk_count };
}

async function runChat(api, { message, kbIds, title }) {
  const res = await api.call('POST', '/ai/chat', { json: { conversation_id: null, message, kb_ids: kbIds, use_search: false } });
  if (res.status !== 200) {
    const detail = res.body?.error ? `${res.body.error.code}: ${res.body.error.message}` : res.text.slice(0, 200);
    throw new Error(`POST /ai/chat → HTTP ${res.status} (${detail})`);
  }
  const events = parseSSE(res.text);
  const meta = events.find((e) => e.event === 'meta')?.data;
  const done = events.find((e) => e.event === 'done')?.data;
  const err = events.find((e) => e.event === 'error')?.data;
  if (err) throw new Error(`chat error event: ${err.error?.code || '?'} ${err.error?.message || ''}`);
  if (!meta || !done || !meta.conversation_id) throw new Error('chat stream missing meta/done or conversation_id');
  let renamed = false;
  if (title) {
    await apiJson(api, 'PATCH', `/conversations/${meta.conversation_id}`, { json: { title } });
    renamed = true;
  }
  const deltas = events.filter((e) => e.event === 'delta');
  return {
    conversationId: meta.conversation_id,
    runId: done.run_id || meta.run_id,
    citations: (done.citations || meta.citations || []).length,
    chars: deltas.reduce((n, e) => n + String(e.data?.text || '').length, 0),
    tokens: done.usage?.total_tokens || 0,
    renamed,
  };
}

// ---- content -------------------------------------------------------------------------
const DOC_FEATURED = {
  title: '数字人文视角下的地方志空间叙事研究',
  content: `# 数字人文视角下的地方志空间叙事研究

## 摘要

地方志不仅是记录一地沿革、山川与风俗的资料汇编，也是一种高度程式化的空间书写。本文以清代江南地区三种府县志为样本，结合文本细读与词频—共现分析，讨论方志编纂者如何通过体例安排、条目取舍与修辞策略塑造地方记忆。研究发现，方志中的空间叙事大致在物质空间、社会空间与记忆空间三个层面展开，三者相互支撑，共同构成读者理解地方的认知框架。

## 一、问题提出

长期以来，地方志研究多聚焦于版本源流、史料价值与编纂制度，对其“如何叙述地方”关注不足。事实上，从星野、疆域到津梁、祠祀，方志的每一个门类都隐含着编纂者对空间的分类与评价。若只把方志视为史料的容器，便会错过其中关于地方秩序与集体记忆的丰富信息。

## 二、方法与材料

本文选取《苏州府志》《松江府志》《常州府志》三种文本，先以人工标注识别空间叙事单元，再借助分词与共现网络考察高频空间词的分布。材料处理上，我们保留原有门类结构，同时为每一叙事单元标注空间层面、叙述视角与修辞标记，以便比较不同文本之间的书写差异。

## 三、空间叙事的三个层面

1. **物质空间**：疆域、山川、城池、津梁等条目构成可测量、可通行的地理框架；
2. **社会空间**：学校、坛庙、坊巷与职官等条目，呈现地方社会的秩序想象；
3. **记忆空间**：人物、艺文与杂记中的遗迹与故事，使空间获得情感与历史纵深。

## 四、结论与讨论

三个层面并非彼此隔绝。编纂者常借由物质空间的方位安排，引出社会空间的礼制秩序，再以记忆空间中的人物轶事赋予地点以情感重量。后续研究可将该方法扩展至更多区域与时段，并与地方志数据库的结构化标注工作相互印证。
`,
};
const DOCS = [
  {
    title: '间隔重复与写作反馈对本科生学术写作质量的影响',
    content: `# 间隔重复与写作反馈对本科生学术写作质量的影响

## 摘要

本文报告了一项为期 12 周的混合方法研究。研究招募 128 名本科生，考察间隔重复练习与形成性反馈相结合的教学干预对学术写作质量的影响。结果显示，实验组在论证结构、语言准确性与修改意识三个维度上均优于对照组。

## 研究设计

研究随机分为实验组与对照组。实验组在写作训练中采用短周期、多轮次的间隔重复练习，并接受每周一次的教师形成性反馈与同伴互评；对照组按常规课程安排完成写作任务。评价工具包括写作质量量表、半结构化访谈与文本修改记录分析。

## 主要发现

- 间隔重复练习次数与写作质量后测得分呈正相关；
- 反馈的及时性与具体性，是学生能否将意见转化为修改的关键；
- 可回溯的修改记录有助于学生理解自己的写作进步，并提升修改意愿。

## 教学建议

写作课程宜设置短周期、多轮次的练习与反馈，鼓励同伴互评，并保留完整的修改记录。教师反馈应具体指向文本中的问题与修改策略，而非仅给出总体评价。
`,
  },
  {
    title: '生成式 AI 辅助学术写作的伦理边界与治理路径',
    content: `# 生成式 AI 辅助学术写作的伦理边界与治理路径

## 引言

生成式人工智能正在改变学术写作的形态：从选题梳理、文献综述到语言润色，模型可以介入写作过程的多个环节。然而，效率提升的同时，作者身份、引用真实性与学术诚信也面临新的挑战。

## 三类风险

其一，**署名与贡献的模糊**。当模型生成的内容难以与作者的独立工作区分时，学术贡献的归属便变得含混。其二，**引用的失真**。模型可能生成看似合理却并不存在的文献，或错误归因。其三，**能力的空心化**。过度依赖生成工具，可能削弱研究者组织论证、推敲表达的基本功。

## 治理路径

治理的关键不在于简单禁止，而在于建立可操作的边界：明确标注 AI 辅助的范围与程度；要求作者对全部内容与引用承担最终责任；在课程与期刊层面建立披露规范；并通过可回溯的写作过程记录，让修改与思考的痕迹得以保留。

## 结语

技术应当扩展而非替代研究者的判断力。把 AI 当作写作的“对话者”与“磨刀石”，而非代笔者，或许是更值得坚持的方向。
`,
  },
  {
    title: '文献综述：地方志数字化与空间分析',
    content: `# 文献综述：地方志数字化与空间分析

## 一、地方志数字化的现状

近年来，多家图书馆与研究机构推进地方志的影印、OCR 与全文数据库建设，为大规模文本分析提供了基础。现有数据库多提供书目检索与全文浏览，但在门类结构、空间信息与人物关系的结构化标注方面仍有不足。

## 二、空间分析方法的引入

历史地理学与数字人文研究开始将 GIS、地名解析与文本共现网络引入方志研究。相关成果表明，方志中的空间信息不仅可用于绘制历史地图，也能揭示编纂者的叙述倾向与地方认同。

## 三、研究空白

既有研究对单部方志的个案分析较为充分，跨文本的比较研究相对有限；对“空间如何被叙述”的关注也弱于“空间如何被测量”。本文希望在这两个方向上作出补充。
`,
  },
];

const KB_DEFS = [
  {
    name: '地方志与空间叙事研究',
    description: '收录地方志文本、空间叙事理论与田野笔记，用于数字人文视角下的方志研究。',
    sources: [
      {
        kind: 'note',
        title: '空间叙事理论要点',
        content:
          '空间叙事关注文本如何通过空间的组织与再现来推动意义生成。在方志文本中，空间叙事可分为三个层面：一是物质空间，如疆域、山川、城池与津梁；二是社会空间，如学校、坛庙、坊巷与职官；三是记忆空间，如人物、艺文与杂记中的遗迹与故事。三个层面相互交织，共同构成读者理解地方的认知框架。',
      },
      {
        kind: 'note',
        title: '田野笔记：方志编纂与地方记忆',
        content:
          '在苏州、松江、常州三地的地方志阅读中，可以观察到编纂者对同一处遗迹的记载详略差异明显。这种差异并非简单的史料多寡，而与编纂者的身份、地方士绅的参与以及当时的政治语境密切相关。地方志因此既是地理记录，也是地方记忆的竞赛场。',
      },
      {
        kind: 'file',
        title: '地方志研究文献摘录.txt',
        content:
          '文献摘录：明清地方志的体例大多区分疆域、山川、学校、坛庙、人物、艺文等门类。空间书写并非客观记录，而是经由分类与修辞加以形塑。研究者应关注条目之间的相互关系，而非孤立地统计词频。\n\n另：地方志的数字化工作已形成若干大型数据库，但在文本结构标注与空间信息抽取方面仍有较大空间。\n',
      },
    ],
  },
  {
    name: '学术写作与反馈研究',
    description: '聚焦间隔重复、形成性反馈与同伴互评对本科生学术写作质量的影响。',
    sources: [
      {
        kind: 'note',
        title: '实验设计与样本说明',
        content:
          '研究招募 128 名本科生，随机分为实验组与对照组，干预周期为 12 周。实验组在写作训练中采用间隔重复练习，并接受每周一次的教师形成性反馈与同伴互评；对照组按常规课程安排完成写作任务。',
      },
      {
        kind: 'file',
        title: '写作反馈实验数据摘要.txt',
        content:
          '数据摘要：实验组写作质量量表后测均分显著高于对照组；间隔重复练习次数与反馈及时性呈正相关。访谈显示，学生认为可回溯的修改记录有助于理解自己的写作进步。\n',
      },
      {
        kind: 'note',
        title: '主要结论与教学建议',
        content:
          '主要结论：间隔重复与写作反馈相结合能显著提升本科生的学术写作质量。教学建议：在写作课程中设置短周期、多轮次的练习与反馈，鼓励同伴互评，并保留可回溯的修改记录；教师反馈应具体指向文本中的问题与修改策略。',
      },
    ],
  },
];

const TEAM_DOC = {
  title: '课题组第 3 次工作坊纪要',
  content: `# 课题组第 3 次工作坊纪要

## 时间与主题

本周工作坊围绕“地方志中的空间叙事”与“写作反馈实验的阶段性结果”展开，重点讨论两项研究在方法上的互补性。

## 讨论要点

- 地方志研究可借助写作反馈实验中的“可回溯修改记录”思路，建立文本版本的对照阅读方法；
- 写作反馈实验的访谈材料提示，学生对具体、及时的反馈更为敏感，建议在后续教学中增加同伴互评的轮次；
- 两项研究都涉及“过程性证据”的整理，可共同设计一套研究日志模板。

## 下一步安排

下周三前完成研究日志模板初稿；两周内整理地方志样本的第二次标注结果，并在组内交叉复核。
`,
};

// ---- main ----------------------------------------------------------------------------
async function main() {
  fs.mkdirSync(OUT_DIR, { recursive: true });
  info(`API: ${BASE}`);
  const demo = new Api(BASE);
  const login = await loginApi(demo, DEMO_EMAIL, DEMO_NAME);
  const personalSpace = login.spaces.find((s) => s.kind === 'personal') || login.spaces.find((s) => s.id === login.active_space_id);
  if (!personalSpace) throw new Error('login payload did not include a personal space');
  ok(`signed in as ${DEMO_EMAIL} (${login.user.name || DEMO_NAME}); personal space "${personalSpace.name}"`);

  // A display name set later (e.g. by a previous seed) should match the showcase.
  if (login.user.name !== DEMO_NAME) {
    await apiJson(demo, 'PATCH', '/auth/me', { json: { name: DEMO_NAME } });
    ok(`set display name → ${DEMO_NAME}`);
  }

  // ---- team space, members, one team document --------------------------------------
  let team = login.spaces.find((s) => s.kind === 'team' && s.name === TEAM_NAME);
  if (!team) {
    team = await apiJson(demo, 'POST', '/spaces', { json: { name: TEAM_NAME } });
    ok(`created team space "${team.name}"`);
  } else {
    info(`team space "${TEAM_NAME}" already exists — reusing it`);
  }
  const teamId = team.id;

  // Team-scoped work happens while the team space is active.
  await apiJson(demo, 'POST', '/auth/switch-space', { json: { space_id: teamId } });
  const addedMembers = [];
  for (const member of MEMBERS) {
    try {
      await ensureAccount(member.email, member.name);
      await apiJson(demo, 'POST', `/spaces/${teamId}/members`, { json: { email: member.email, role: member.role } });
      addedMembers.push(`${member.name} <${member.email}> ${member.role}`);
    } catch (err) {
      if (/already|exists|conflict|member/i.test(err.message)) {
        info(`member ${member.email} already present (${err.message.split('(')[0].trim()})`);
        addedMembers.push(`${member.name} <${member.email}> ${member.role}`);
      } else {
        throw new Error(`adding member ${member.email}: ${err.message}`);
      }
    }
  }
  ok(`team members: ${addedMembers.join('; ') || 'none added'}`);
  const teamDoc = await apiJson(demo, 'POST', '/documents', { json: { title: TEAM_DOC.title, content_md: TEAM_DOC.content } });
  ok(`created team document "${teamDoc.title}"`);
  // Back to the personal space for all personal showcase content.
  await apiJson(demo, 'POST', '/auth/switch-space', { json: { space_id: personalSpace.id } });

  // ---- documents (personal space) ---------------------------------------------------
  const createdDocs = [];
  for (const d of DOCS) {
    const doc = await apiJson(demo, 'POST', '/documents', { json: { title: d.title, content_md: d.content } });
    createdDocs.push({ id: doc.id, title: doc.title });
  }
  const featuredDoc = await apiJson(demo, 'POST', '/documents', { json: { title: DOC_FEATURED.title, content_md: DOC_FEATURED.content } });
  // One content update so the featured document has a second version in its history.
  await apiJson(demo, 'PATCH', `/documents/${featuredDoc.id}`, {
    json: { content_md: `${DOC_FEATURED.content}\n\n> 修订说明：补充了“方法与材料”一节对标注流程的描述，并统一了术语。\n` },
  });
  createdDocs.unshift({ id: featuredDoc.id, title: featuredDoc.title });
  ok(`created ${createdDocs.length} documents: ${createdDocs.map((d) => d.title).join(' / ')}`);

  // ---- knowledge bases --------------------------------------------------------------
  const createdKbs = [];
  for (const def of KB_DEFS) {
    const kb = await apiJson(demo, 'POST', '/knowledge-bases', { json: { name: def.name, description: def.description } });
    const sources = [];
    for (const s of def.sources) {
      const src =
        s.kind === 'file'
          ? await addFileSource(demo, kb.id, s.title, s.content)
          : await addNoteSource(demo, kb.id, s.title, s.content);
      sources.push(src);
      info(`  source ready: ${src.title} (${src.chunks} chunk(s))`);
    }
    createdKbs.push({ id: kb.id, name: kb.name, sourceCount: sources.length });
    const kbDetail = await apiJson(demo, 'GET', `/knowledge-bases/${kb.id}`);
    ok(`created knowledge base "${kb.name}" (${kbDetail.source_count} sources, ${kbDetail.chunk_count} chunks)`);
  }

  // ---- conversations / runs / usage ---------------------------------------------------
  const conversations = [];
  const chat1 = await runChat(demo, {
    message: '间隔重复与写作反馈如何共同影响本科生的学术写作质量？请结合知识库说明主要结论。',
    kbIds: [createdKbs[1].id],
    title: '写作反馈实验的主要发现',
  });
  conversations.push({ id: chat1.conversationId, title: '写作反馈实验的主要发现', citations: chat1.citations });
  ok(`research conversation 1: ${chat1.citations} citation(s), ${chat1.tokens} tokens, renamed`);
  const chat2 = await runChat(demo, {
    message: '地方志文本中的空间叙事可以从哪些层面分析？请结合知识库中的笔记与文献摘录说明。',
    kbIds: [createdKbs[0].id],
    title: '方志空间叙事的分析框架',
  });
  conversations.push({ id: chat2.conversationId, title: '方志空间叙事的分析框架', citations: chat2.citations });
  ok(`research conversation 2: ${chat2.citations} citation(s), ${chat2.tokens} tokens, renamed`);

  // One AI compose run for the run list / usage chart (the draft is not inserted).
  const composeRes = await demo.call('POST', '/ai/compose', {
    json: {
      action: 'continue',
      instruction: '请围绕空间叙事的三个层面继续展开讨论。',
      context_before: '三个层面并非彼此隔绝。编纂者常借由物质空间的方位安排，引出社会空间的礼制秩序，再以记忆空间中的人物轶事赋予地点以情感重量。',
      document_id: featuredDoc.id,
      kb_ids: [createdKbs[0].id],
      use_search: false,
      max_tokens: 600,
    },
  });
  let composeSummary = 'failed';
  if (composeRes.status === 200) {
    const events = parseSSE(composeRes.text);
    const done = events.find((e) => e.event === 'done')?.data;
    composeSummary = `${done?.usage?.total_tokens || '?'} tokens, ${(done?.citations || []).length} citation(s)`;
    ok(`AI compose run recorded (${composeSummary})`);
  } else {
    info(`AI compose run failed (HTTP ${composeRes.status}) — continuing`);
  }

  const usage = await apiJson(demo, 'GET', '/usage/summary');
  info(`usage: ${usage.plan?.used_tokens ?? '?'} / ${usage.plan?.monthly_tokens ?? '?'} tokens used this month`);

  const manifest = {
    seededAt: new Date().toISOString(),
    api: API_RAW,
    user: { email: DEMO_EMAIL, name: DEMO_NAME },
    personalSpace: { id: personalSpace.id, name: personalSpace.name },
    teamSpace: { id: teamId, name: TEAM_NAME, members: MEMBERS.map((m) => ({ email: m.email, name: m.name, role: m.role })) },
    documents: { featured: { id: featuredDoc.id, title: featuredDoc.title }, all: createdDocs },
    teamDocument: { id: teamDoc.id, title: teamDoc.title },
    knowledgeBases: createdKbs,
    conversations,
    compose: composeSummary,
  };
  fs.writeFileSync(MANIFEST, JSON.stringify(manifest, null, 2) + '\n');
  ok(`wrote manifest ${path.relative(process.cwd(), MANIFEST)}`);
  console.log(
    JSON.stringify(
      {
        demoEmail: DEMO_EMAIL,
        documents: createdDocs.length,
        knowledgeBases: createdKbs.length,
        conversations: conversations.length,
        teamSpace: TEAM_NAME,
        manifest: path.relative(process.cwd(), MANIFEST),
      },
      null,
      2,
    ),
  );
  info('next: run `node scripts/qa/showcase.mjs` for the README screenshots (within 15 minutes, or re-login as needed)');
}

main().catch((err) => {
  console.error(`[seed] ERROR: ${err.stack || err}`);
  process.exit(1);
});
