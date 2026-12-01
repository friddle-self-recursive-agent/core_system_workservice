/* session-stages.js —— Agent 流程页面承载（session.md 权威；2026-11-27 用户裁决「有没有 scheme 来承载我这个三段式的描述……页面上怎么承载」）。
 * 2026-11-29 issue #64 用户裁决：三阶段可视闭环——阶段行可展开（过程+产物+ref chip 化），
 * 阶段产物 chip 点击切右栏文档详情（与 agent 会话查看体验同源），引用点击复用既有 ref 弹窗。
 * 数据流：GET /v1/session-config（描述/背景预算/属性回整开关——PUT 保存，随 --allow-apply
 * 门控）+ GET /v1/session-config/writebacks（第三段回整账）+ chat 侧 ContextPack chunks/
 * 转录文档引用（setStageSources 注入，零新增后端面）。
 * 三段进度=诚实推导；纯函数（归一/推导/渲染各函数）零 DOM 依赖——node 单测。 */

import { esc, trunc, fmtNum } from '../core/format.js';
import { chip, objRoute } from '../render/chips.js';
import { renderMarkdown, splitFrontmatter, rawDisclosure } from '../render/md.js';
import { metaHeaderHtml, frontMetaOf } from '../render/meta-header.js';
import { REF_KINDS } from '../render/refs.js';
import { t as tr } from '../core/i18n.js';

/* ---------- 纯逻辑（node 单测直测） ---------- */

/** GET 载荷 → 视图模型（字段逐项归一缺省——缺席=scheme 缺省，不冒充）。 */
export function normalizeSessionConfig(data) {
  const d = data && typeof data === 'object' ? data : {};
  const c = d.config && typeof d.config === 'object' ? d.config : {};
  const st = c.stages && typeof c.stages === 'object' ? c.stages : {};
  const def = {
    s1: '第一段·背景装配（LLM 描述命令 → tag 分析先查 CtxCache → 三路注入 → builtin RAG → 类似 session → developer_system 定位仓库 → 背景 ≤5k 逐块溯源）',
    s2: '第二段·预更新执行（反复 ask 询问；会话没有命令——只产文档预更新 draft；等待用户 apply）',
    s3: '第三段·属性回整（apply 触发：ref/tag/重要程度/metainfo 默认自动更新）',
  };
  const scope = (Array.isArray(c.metaScope) ? c.metaScope : []).map(String).filter(Boolean);
  return {
    persistent: d.persistent !== false,
    note: String(d.note || ''),
    stages: {
      s1: String(st.s1 || def.s1),
      s2: String(st.s2 || def.s2),
      s3: String(st.s3 || def.s3),
    },
    backgroundMaxChars: Number(c.backgroundMaxChars) || 5000,
    blockAttribution: c.blockAttribution !== false,
    metaAutoUpdate: c.metaAutoUpdate !== false,
    metaScope: scope.length ? scope : ['ref', 'tag', 'importance', 'metainfo'],
    provider: String(c.provider || 'openai-default'),
    model: String(c.model || 'reasoning-tier'),
    updatedAt: String(c.updatedAt || ''),
  };
}

/** 回整账行归一。 */
export function normalizeWritebacks(data) {
  const d = data && typeof data === 'object' ? data : {};
  return (Array.isArray(d.items) ? d.items : []).map((w) => {
    const row = w && typeof w === 'object' ? w : {};
    return {
      at: String(row.at || ''), resource: String(row.resource || ''),
      subject: String(row.subject || ''), sessionId: String(row.sessionId || ''),
      mode: String(row.mode || 'rule-default'),
      importanceDelta: Number(row.importanceDelta) || 0,
      tagsAdded: (Array.isArray(row.tagsAdded) ? row.tagsAdded : []).map(String),
      note: String(row.note || ''),
      // #217 结构化改动账（filesTouched/verdict/lessons——空=诚实缺席）。
      filesTouched: (Array.isArray(row.filesTouched) ? row.filesTouched : []).map(String),
      verdict: String(row.verdict || ''),
      lessons: (Array.isArray(row.lessons) ? row.lessons : []).map(String),
    };
  });
}

/** 第一段 ContextPack chunks 归一（chunks 源=data-ctx-panel 同款；缺席=空集不冒充）。 */
export function normalizeStageChunks(chunks) {
  return (Array.isArray(chunks) ? chunks : []).map((c) => {
    const row = c && typeof c === 'object' ? c : {};
    return {
      kind: String(row.kind || ''),
      scope: String(row.scope || 'global'),
      name: String(row.name || ''),
      score: Number(row.score) || 0,
      why: String(row.why || ''),
    };
  }).filter((c) => c.name).slice(0, 12);
}

/** 文档 chip 归一（来源=转录抽取的文档对象引用 / 回整账 resource——去重保序封顶）。 */
export function normalizeStageArtifacts(input) {
  const rows = Array.isArray(input) ? input
    : (input && Array.isArray(input.docs) ? input.docs : []);
  const out = [];
  const seen = new Set();
  for (const r of rows) {
    if (!r || typeof r !== 'object') continue;
    const isFile = r.type === 'file';
    const path = String(r.path || '');
    const kind = String(r.kind || 'Doc');
    const scope = String(r.scope || 'global');
    const name = String(r.name || path || '');
    if (!name) continue;
    const key = (isFile ? 'file/' : 'obj/') + kind + '/' + scope + '/' + name;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push({ type: isFile ? 'file' : 'obj', kind, scope, name, path,
      label: String(r.label || (isFile ? path : key)), score: Number(r.score) || 0 });
    if (out.length >= 8) break;
  }
  return out;
}

/** 回整账行 → 文档 chip（resource 三段词形 Kind/scope/name 可解析；否则 Doc/global/原文，不冒充）。 */
export function writebackArtifacts(writebacks) {
  return (Array.isArray(writebacks) ? writebacks : []).slice(0, 5).map((w) => {
    const res = String((w && w.resource) || '').trim();
    const p = res.split('/');
    if (p.length >= 3) return { type: 'obj', kind: p[0], scope: p[1], name: p.slice(2).join('/'), path: '', label: res, score: 0 };
    if (p.length === 2) return { type: 'obj', kind: 'Doc', scope: p[0], name: p[1], path: '', label: res, score: 0 };
    return { type: 'obj', kind: 'Doc', scope: 'global', name: res, path: '', label: res || tr('属性回整'), score: 0 };
  }).filter((a) => a.name);
}

/** 三段进度诚实推导（纯函数）：ctx 在册=第一段完成；running=第二段进行中；
  * 回整账最近行=第三段已触发（行内 at 即触发时刻）。缺席态显式，不冒充。 */
export function deriveStageState(input) {
  const i = input && typeof input === 'object' ? input : {};
  const ctxReady = !!i.ctxReady;
  const running = i.running === true;
  const wb = (Array.isArray(i.writebacks) && i.writebacks.length) ? i.writebacks[0] : null;
  return [
    { n: 1, name: tr('第一段·背景装配'), done: ctxReady, active: !ctxReady,
      detail: ctxReady ? tr('上下文面已现读（缓存 chunks/分片见右栏）') : tr('等待会话上下文面装配'),
      chunks: normalizeStageChunks(i.chunks) },
    { n: 2, name: tr('第二段·预更新执行'), done: !running && !!wb, active: running,
      detail: running ? tr('会话运行中（反复 ask 询问；产出=文档预更新 draft）') : (wb ? tr('预更新已 apply——进入回整') : tr('等待输入或等待 apply（会话没有命令——只产 draft）')),
      artifacts: normalizeStageArtifacts(i.artifacts) },
    { n: 3, name: tr('第三段·属性回整'), done: !!wb, active: false,
      detail: wb ? (wb.resource + (wb.importanceDelta ? tr(' · importance +') + wb.importanceDelta : '') + (wb.tagsAdded && wb.tagsAdded.length ? tr(' · tag+') + wb.tagsAdded.length : '')) : tr('apply 后自动触发（默认回整：ref/tag/重要程度/metainfo）'),
      artifacts: writebackArtifacts(i.writebacks) },
    { wb },
  ];
}

/* ---------- 展开体（纯 HTML——chunks 清单 / 产物 chip） ---------- */

/** 第一段 chunks 清单：kind/scope/name/score 一行，点 name 弹既有 ref 弹窗。 */
export function renderStageChunks(chunks) {
  const rows = normalizeStageChunks(chunks);
  if (!rows.length) return '<div class="small faint">' + esc(tr('无索引候选（上下文尚未装配）。')) + '</div>';
  return rows.map((c) => {
    const head = [c.kind, c.scope].filter(Boolean).join('/');
    return '<div class="mini-row"><div class="mr-main"><div>' +
      '<span class="lk mono" data-cc-stage-ref data-cc-stage-ref-kind="' + esc(c.kind) +
      '" data-cc-stage-ref-scope="' + esc(c.scope) + '" data-cc-stage-ref-name="' + esc(c.name) +
      '" title="' + esc(tr('查看引用')) + '">' + esc(trunc(c.name, 48)) + '</span> ' +
      (head ? '<span class="mono faint small">' + esc(trunc(head, 40)) + '</span> ' : '') +
      chip(String(Math.round(c.score)), c.score >= 60 ? 'ok' : 'mute') + '</div>' +
      (c.why ? '<div class="mr-sub small">' + esc(trunc(c.why, 90)) + '</div>' : '') +
      '</div></div>';
  }).join('');
}

/** 二/三段产物 chip（kind+name 词形；点击切右栏文档详情——不弹窗打断）。 */
export function renderStageDocs(items) {
  const rows = normalizeStageArtifacts(items);
  if (!rows.length) return '<div class="small faint">' + esc(tr('本阶段暂无文档产物。')) + '</div>';
  return '<div class="stage-doc-chips">' + rows.map((r) =>
    '<button type="button" class="chip llm tiny click" data-cc-stage-doc' +
    ' data-cc-doc-kind="' + esc(r.kind) + '" data-cc-doc-scope="' + esc(r.scope) +
    '" data-cc-doc-name="' + esc(r.name) + '" data-cc-doc-path="' + esc(r.path) +
    '" title="' + esc(r.label) + '">' + esc(r.kind) + ' · ' + esc(trunc(r.name, 40)) + '</button>').join('') + '</div>';
}

/** 三段设置卡 + 进度条 + 回整账（纯渲染——输入模型 → HTML）。 */
export function renderStagesCard(cfg, stages, writebacks, persistent, expanded) {
  const open = expanded instanceof Set ? expanded : new Set();
  const stageRow = (s) => {
    const isOpen = open.has(s.n);
    let body = '';
    if (s.n === 1) {
      const src = (s.chunks && s.chunks.length)
        ? esc(tr('来源：本会话 ContextPack（')) + s.chunks.length + esc(tr(' 块，索引候选投影）'))
        : esc(tr('来源：上下文尚未装配（暂无可用候选）'));
      body = '<div class="small faint" style="margin-bottom:6px">' +
        esc(tr('背景预算 ')) + esc(fmtNum(cfg.backgroundMaxChars)) + tr(' 字 · 逐块溯源 ') +
        esc(cfg.blockAttribution ? tr('开') : tr('关')) + ' · ' + src + '</div>' +
        '<h3 class="sec-title" style="margin:0 0 4px">' + esc(tr('装配上下文 chunks')) + '</h3>' +
        renderStageChunks(s.chunks);
    } else if (s.n === 2) {
      body = '<h3 class="sec-title" style="margin:0 0 4px">' + esc(tr('产物文档')) + '</h3>' +
        renderStageDocs(s.artifacts);
    } else {
      body = '<h3 class="sec-title" style="margin:0 0 4px">' + esc(tr('回整结论/文档')) + '</h3>' +
        renderStageDocs(s.artifacts);
    }
    return '<details class="chat-fold stage-fold" data-stage-fold="' + s.n + '"' + (isOpen ? ' open' : '') + '>' +
      '<summary class="stage-sum" data-stage-toggle="' + s.n + '" aria-expanded="' + (isOpen ? 'true' : 'false') + '">' +
      '<span class="ex-chev">▶</span>' +
      (s.done ? chip(tr('完成'), 'ok') : s.active ? chip(tr('进行中'), 'acc') : chip(tr('待触发'), 'mute')) +
      '<b>' + esc(String(s.name || '')) + '</b>' +
      '<span class="stage-detail faint">' + esc(trunc(String(s.detail || ''), 90)) + '</span></summary>' +
      '<div class="ex-body">' + body + '</div></details>';
  };
  const wbRows = (writebacks || []).slice(0, 5).map((w) => '<div class="mini-row"><div class="mr-main"><div>' +
    chip(tr('自动回整'), 'llm tiny') + ' <span class="mono small">' + esc(trunc(w.resource, 48)) + '</span>' +
    (w.importanceDelta ? ' ' + chip('importance +' + w.importanceDelta, 'ok tiny') : '') +
    (w.tagsAdded && w.tagsAdded.length ? w.tagsAdded.map((t) => chip(t, 'mute tiny')).join(' ') : '') +
    (w.verdict ? ' ' + chip('verdict:' + w.verdict, w.verdict === 'done' ? 'ok tiny' : 'warn tiny') : '') +
    '</div><div class="mr-sub small">' + esc(w.at || '') + ' · ' + esc(w.mode) +
    (w.filesTouched && w.filesTouched.length ? ' · files ' + esc(trunc(w.filesTouched.join(', '), 60)) : '') +
    (w.lessons && w.lessons.length ? ' · lessons ' + esc(trunc(w.lessons.join('; '), 60)) : '') +
    (w.note ? ' · ' + esc(trunc(w.note, 60)) : '') + '</div></div></div>').join('');
  const disp = (b) => (b ? tr('开') : tr('关'));
  return '<div class="card-h"><span class="h-title">' + esc(tr('Agent 流程')) + '</span><span class="h-right">' +
    (persistent ? chip(tr('已持久化'), 'ok tiny') : chip(tr('缺省（未持久化）'), 'warn tiny')) + '</span></div>' +
    '<div class="card-b">' +
    (stages || []).filter((s) => s && s.n).map(stageRow).join('') +
    '<div class="small faint" style="margin-top:6px">' + esc(tr('背景预算 ')) + esc(fmtNum(cfg.backgroundMaxChars)) + tr(' 字 · 逐块溯源 ') +
    esc(disp(cfg.blockAttribution)) + tr(' · 属性回整 ') + esc(disp(cfg.metaAutoUpdate)) +
    tr(' · Provider ') + esc(cfg.provider) + ' / ' + esc(cfg.model) + '</div>' +
    (wbRows ? '<h3 class="sec-title" style="margin:10px 0 4px">' + esc(tr('回整账（第三段）')) + '</h3>' + wbRows : '') +
    '<details class="ex-block" style="margin-top:8px"><summary class="ex-sum"><span class="ex-chev">▶</span>' +
    esc(tr('流程控制（描述/预算/开关）')) + '</summary><div class="ex-body">' +
    '<div class="small faint" style="margin:4px 0">' + esc(tr('阶段描述与开关=Agent 流程行为的承载面（scheme runtime.context 同源；此处为数据库承载行——保存即生效）。')) + '</div>' +
    '<textarea class="inp" data-stage-desc="s1" rows="2" style="width:100%">' + esc(cfg.stages.s1) + '</textarea>' +
    '<textarea class="inp" data-stage-desc="s2" rows="2" style="width:100%;margin-top:4px">' + esc(cfg.stages.s2) + '</textarea>' +
    '<textarea class="inp" data-stage-desc="s3" rows="2" style="width:100%;margin-top:4px">' + esc(cfg.stages.s3) + '</textarea>' +
    '<div style="display:grid;grid-template-columns:1fr 1fr;gap:6px;margin-top:6px">' +
    '<label class="small">' + esc(tr('背景预算（字）')) + ' <input class="inp" data-stage-num="backgroundMaxChars" type="number" min="500" step="500" value="' + cfg.backgroundMaxChars + '"></label>' +
    '<label class="small">' + esc(tr('回整属性域')) + ' <input class="inp" data-stage-in="metaScope" value="' + esc(cfg.metaScope.join(',')) + '"></label>' +
    '<label class="small">' + esc(tr('会话 Provider')) + ' <input class="inp" data-stage-in="provider" value="' + esc(cfg.provider) + '"></label>' +
    '<label class="small">' + esc(tr('会话模型')) + ' <input class="inp" data-stage-in="model" value="' + esc(cfg.model) + '"></label>' +
    '</div>' +
    '<div style="display:flex;gap:10px;margin-top:6px" class="small">' +
    '<label><input type="checkbox" data-stage-chk="blockAttribution"' + (cfg.blockAttribution ? ' checked' : '') + '> ' + esc(tr('背景逐块溯源')) + '</label>' +
    '<label><input type="checkbox" data-stage-chk="metaAutoUpdate"' + (cfg.metaAutoUpdate ? ' checked' : '') + '> ' + esc(tr('第三段属性自动回整')) + '</label>' +
    '</div>' +
    '<div style="margin-top:8px;display:flex;gap:8px;align-items:center">' +
    '<button class="btn btn-secondary sm" data-stage-save>' + esc(tr('保存流程控制')) + '</button>' +
    '<span class="small faint" data-stage-msg></span></div>' +
    '</div></details>' +
    '</div>';
}

/* ---------- 挂载（右栏注水 + 保存/展开/文档查看接线） ---------- */

const STAGES = {
  model: null, writebacks: [], persistent: false,
  chunks: [], artifacts: [], expanded: new Set(),
  el: null, ctx: null, docRef: null,
};

/** setStageSources chat 侧 ContextPack chunks / 转录文档引用注入（零新增后端面）。 */
export function setStageSources(sources) {
  if (!sources || typeof sources !== 'object') return;
  if ('chunks' in sources) STAGES.chunks = normalizeStageChunks(sources.chunks);
  if ('artifacts' in sources) STAGES.artifacts = normalizeStageArtifacts(sources.artifacts);
}

function stageState() {
  const ctxCard = typeof document !== 'undefined' ? document.querySelector('[data-ctx-card]') : null;
  const running = !!(typeof window !== 'undefined' && window.__CC_CHAT_STATE__ && window.__CC_CHAT_STATE__.running === true);
  return deriveStageState({
    ctxReady: !!ctxCard, running, writebacks: STAGES.writebacks,
    chunks: STAGES.chunks, artifacts: STAGES.artifacts,
  });
}

function paint(box) {
  if (!STAGES.model) return;
  box.innerHTML = '<div class="card" data-stages-card>' +
    renderStagesCard(STAGES.model, stageState(), STAGES.writebacks, STAGES.persistent, STAGES.expanded) + '</div>';
  const save = box.querySelector('[data-stage-save]');
  if (save) save.addEventListener('click', async () => {
    const q = (sel) => box.querySelector(sel);
    const payload = {
      stages: {
        s1: q('[data-stage-desc="s1"]').value,
        s2: q('[data-stage-desc="s2"]').value,
        s3: q('[data-stage-desc="s3"]').value,
      },
      backgroundMaxChars: Number(q('[data-stage-num="backgroundMaxChars"]').value) || 5000,
      blockAttribution: q('[data-stage-chk="blockAttribution"]').checked,
      metaAutoUpdate: q('[data-stage-chk="metaAutoUpdate"]').checked,
      metaScope: q('[data-stage-in="metaScope"]').value.split(/[\s,，、]+/).map((x) => x.trim()).filter(Boolean),
      provider: q('[data-stage-in="provider"]').value.trim() || 'openai-default',
      model: q('[data-stage-in="model"]').value.trim() || 'reasoning-tier',
    };
    const msg = q('[data-stage-msg]');
    if (msg) msg.textContent = tr('保存中…');
    const api = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__ && window.__CC_CONSOLE_CTX__.api) || STAGES.ctx && STAGES.ctx.api;
    const r = api && api.saveSessionConfig ? await api.saveSessionConfig(payload) : { ok: false, error: 'api' };
    if (msg) msg.textContent = r.ok ? tr('已保存（') + ((r.data && r.data.updatedAt) || '') + tr('）') : tr('保存失败：') + String(r.error || r.status);
    refresh(box);
  });
}

async function refresh(box) {
  const api = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__ && window.__CC_CONSOLE_CTX__.api)
    || (STAGES.ctx && STAGES.ctx.api) || null;
  if (!api || !api.sessionConfig) return;
  const [c, w] = await Promise.all([api.sessionConfig(), api.sessionWritebacks ? api.sessionWritebacks(5) : Promise.resolve({ ok: false })]);
  if (!c.ok) return;
  STAGES.model = normalizeSessionConfig(c.data);
  STAGES.persistent = STAGES.model.persistent;
  STAGES.writebacks = w && w.ok ? normalizeWritebacks(w.data) : STAGES.writebacks;
  paint(box);
}

/* ---------- 右栏文档详情（切卡位 + 返回钮；复用既有 markdown/meta/ref 交互） ---------- */

/** 文档内 ref 链接化：`[[Kind/scope/name]]`/裸三段词形→既有 ref 弹窗 chip；
  * code 内路径→文件 ref chip（与 classifyMentions 同词形，不新造交互）。浏览器侧 DOM pass。 */
export function linkifyDocRefs(root) {
  if (!root || typeof root.querySelectorAll !== 'function' || typeof document === 'undefined') return root;
  const re = new RegExp('\\[?\\[?(' + REF_KINDS + ')\\/([A-Za-z0-9_.\\/-]+?)\\/([A-Za-z0-9_.\\-\\u4e00-\\u9fff]+)\\]?\\]?', 'g');
  const walker = document.createTreeWalker(root, 0x4 /* SHOW_TEXT */);
  const nodes = [];
  let n;
  while ((n = walker.nextNode())) nodes.push(n);
  for (const node of nodes) {
    const text = String(node.nodeValue || '');
    if (!text.includes('/')) continue;
    re.lastIndex = 0;
    let m, last = 0, frag = null;
    while ((m = re.exec(text)) !== null) {
      if (!frag) frag = document.createDocumentFragment();
      frag.appendChild(document.createTextNode(text.slice(last, m.index)));
      const span = document.createElement('span');
      span.className = 'ref-chip click';
      span.setAttribute('data-cc-doc-ref', 'obj');
      span.setAttribute('data-cc-doc-kind', m[1]);
      span.setAttribute('data-cc-doc-scope', m[2]);
      span.setAttribute('data-cc-doc-name', m[3]);
      span.setAttribute('title', tr('查看引用'));
      span.textContent = m[0];
      frag.appendChild(span);
      last = m.index + m[0].length;
    }
    if (frag) { frag.appendChild(document.createTextNode(text.slice(last))); node.parentNode.replaceChild(frag, node); }
  }
  root.querySelectorAll('code:not(.md-code)').forEach((code) => {
    const p = String(code.textContent || '').trim();
    if (p && p.length <= 160 && /[A-Za-z]/.test(p) &&
        (p.includes('/') || /\.(md|markdown|yaml|yml|json|ts|js|mjs|go|py|sh|toml|css)$/i.test(p))) {
      code.classList.add('md-mention');
      code.setAttribute('data-cc-doc-ref', 'file');
      code.setAttribute('data-cc-doc-path', p);
    }
  });
  return root;
}

/** 打开右栏文档详情：切卡位（阶段/上下文隐藏）→ api.object 现读 → markdown+rv/资源链接。 */
async function openDocView(el, ref) {
  const rail = el && el.querySelector ? el.querySelector('[data-cc-right]') : null;
  const panel = rail && rail.querySelector('[data-doc-panel]');
  if (!panel || !ref || !ref.name) return;
  STAGES.docRef = ref;
  const stagesPanel = rail.querySelector('[data-stages-panel]');
  const ctxPanel = rail.querySelector('[data-ctx-panel]');
  panel.hidden = false;
  if (stagesPanel) stagesPanel.hidden = true;
  if (ctxPanel) ctxPanel.hidden = true;
  const body = () => panel.querySelector('[data-stage-doc-body]');
  const title = String(ref.label || ref.name);
  panel.innerHTML = '<div class="card" data-doc-card>' +
    '<div class="card-h"><span class="h-title"><button type="button" class="btn btn-ghost sm" data-stage-doc-back>‹ ' +
    esc(tr('返回 Agent 流程')) + '</button> ' + esc(tr('文档详情')) + '</span></div>' +
    '<div class="card-b"><div class="small faint mono">' + esc(trunc(title, 72)) + ' · ' + esc(tr('现读中…')) + '</div>' +
    '<div data-stage-doc-body></div></div></div>';
  const api = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__ && window.__CC_CONSOLE_CTX__.api)
    || (STAGES.ctx && STAGES.ctx.api) || null;
  if (!api || typeof api.object !== 'function') {
    if (body()) body().innerHTML = '<div class="small faint">' + esc(tr('对象数据不可用，文档详情无法读取。')) + '</div>';
    return;
  }
  try {
    const r = await api.object(ref.kind || 'Doc', ref.scope || 'global', ref.name);
    if (STAGES.docRef !== ref || !panel.isConnected) return; // 已返回/换文档=丢弃过期注水
    const host = body();
    if (!host) return;
    if (!r || (!r.ok && r.status !== 200)) {
      host.innerHTML = '<div class="small faint">' + esc(tr('文档直读失败（') + String((r && (r.error || r.status)) || tr('网络')) + tr('）')) + '</div>';
      return;
    }
    const d = (r.data && typeof r.data === 'object') ? r.data : {};
    const content = d.content != null ? String(d.content) : '';
    if (!content.trim()) {
      host.innerHTML = '<div class="small faint">' + esc(tr('本文档暂无正文。')) + '</div>';
      return;
    }
    const meta = frontMetaOf(content, ref.kind || d.kind, ref.scope || d.scope, ref.name);
    const route = objRoute(ref.kind || 'Doc', ref.scope || 'global', ref.name);
    host.innerHTML = '<div class="stage-doc-head" style="margin-bottom:6px">' +
      chip(tr('文档详情'), 'llm tiny') + ' <button type="button" class="chip mute tiny click" data-go="' + esc(route) + '">' +
      esc(tr('在对象工作台打开')) + '</button></div>' +
      '<div data-meta-slot>' + metaHeaderHtml(meta, { rv: d.rv != null ? Number(d.rv) : null }) + '</div>' +
      '<div class="chat-md" data-stage-doc-md>' + renderMarkdown(splitFrontmatter(content).body) + '</div>' +
      rawDisclosure(tr('原文'), content);
    linkifyDocRefs(host.querySelector('[data-stage-doc-md]'));
  } catch (e) {
    if (body()) body().innerHTML = '<div class="small faint">' + esc(tr('现读失败（') + String((e && e.message) || e) + tr('）')) + '</div>';
  }
}

/** 关闭文档详情：回阶段视图（阶段展开态保留）。 */
function closeDocView(el) {
  const rail = el && el.querySelector ? el.querySelector('[data-cc-right]') : null;
  const panel = rail && rail.querySelector('[data-doc-panel]');
  if (!panel) return;
  STAGES.docRef = null;
  panel.hidden = true;
  panel.innerHTML = '';
  const stagesPanel = rail.querySelector('[data-stages-panel]');
  const ctxPanel = rail.querySelector('[data-ctx-panel]');
  if (stagesPanel) stagesPanel.hidden = false;
  if (ctxPanel) ctxPanel.hidden = false;
}

/** ref 点击统一走既有弹窗（chat-refs.js 的 cc:open-ref 监听；未接管=降级路由深链）。 */
function openRef(box, el, attrs) {
  const kind = attrs.kind || 'Doc';
  const scope = attrs.scope || 'global';
  const name = attrs.name || '';
  if (!name) return;
  const label = [kind, scope, name].join('/');
  const target = attrs.type === 'file'
    ? { type: 'file', path: attrs.path || name, label: attrs.path || name }
    : { type: 'obj', kind, scope, name, label };
  let handled = true;
  if (typeof CustomEvent !== 'undefined') {
    handled = el.dispatchEvent(new CustomEvent('cc:open-ref', { detail: target, bubbles: true, cancelable: true }));
  }
  if (handled && STAGES.ctx && STAGES.ctx.go) STAGES.ctx.go(objRoute(kind, scope, name));
}

/** 阶段行/产物 chip 事件委托（常驻容器，innerHTML 重绘不丢接线）——
  * 点击委托挂屏根（文档详情卡是 stages box 的兄弟节点，返回钮须同源接管）。 */
const WIRED = new WeakSet();
function wireStages(box, el) {
  const root = el && el.addEventListener ? el : box;
  if (!box.dataset.stagesWired) {
    box.dataset.stagesWired = '1';
    box.addEventListener('toggle', (ev) => {
      const d = ev.target;
      if (!d || typeof d.matches !== 'function' || !d.matches('[data-stage-fold]')) return;
      const n = Number(d.getAttribute('data-stage-fold'));
      if (d.open) STAGES.expanded.add(n); else STAGES.expanded.delete(n);
      const sum = d.querySelector('[data-stage-toggle]');
      if (sum) sum.setAttribute('aria-expanded', d.open ? 'true' : 'false');
    }, true);
  }
  if (WIRED.has(root)) return;
  WIRED.add(root);
  root.addEventListener('click', (ev) => {
    const hit = ev.target && ev.target.closest ? ev.target.closest(
      '[data-cc-stage-doc], [data-cc-stage-ref], [data-cc-doc-ref], [data-stage-doc-back]') : null;
    if (!hit || !root.contains(hit)) return;
    if (hit.hasAttribute('data-stage-doc-back')) { closeDocView(el); return; }
    if (hit.hasAttribute('data-cc-stage-doc')) {
      ev.preventDefault();
      openDocView(el, {
        type: 'obj', kind: hit.getAttribute('data-cc-doc-kind') || 'Doc',
        scope: hit.getAttribute('data-cc-doc-scope') || 'global',
        name: hit.getAttribute('data-cc-doc-name') || '', label: hit.getAttribute('title') || '',
      });
      return;
    }
    if (hit.hasAttribute('data-cc-stage-ref')) {
      ev.preventDefault();
      openRef(box, el, {
        kind: hit.getAttribute('data-cc-stage-ref-kind'), scope: hit.getAttribute('data-cc-stage-ref-scope'),
        name: hit.getAttribute('data-cc-stage-ref-name'),
      });
      return;
    }
    if (hit.hasAttribute('data-cc-doc-ref')) {
      ev.preventDefault();
      const isFile = hit.getAttribute('data-cc-doc-ref') === 'file';
      openRef(box, el, isFile
        ? { type: 'file', path: hit.getAttribute('data-cc-doc-path') }
        : { kind: hit.getAttribute('data-cc-doc-kind'), scope: hit.getAttribute('data-cc-doc-scope'), name: hit.getAttribute('data-cc-doc-name') });
    }
  });
}

/** mountSessionStages 右栏 Agent 流程卡挂载（chat.js 调用；轮询重绘由 chat refreshState 附带触发）。 */
export async function mountSessionStages(el, ctx) {
  STAGES.el = el || STAGES.el;
  STAGES.ctx = ctx || STAGES.ctx;
  const box = el && el.querySelector ? el.querySelector('[data-stages-panel]') : null;
  if (!box) return;
  wireStages(box, el);
  await refresh(box);
}

/** repaintSessionStages 轻量重绘（chat refreshState 每拍调用——不重新拉数，只重推进度）。 */
export function repaintSessionStages(el) {
  STAGES.el = el || STAGES.el;
  const box = el && el.querySelector ? el.querySelector('[data-stages-panel]') : null;
  if (!box || !STAGES.model) return;
  wireStages(box, el);
  paint(box);
}
