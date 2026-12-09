/* session-stages.js —— Agent 流程页面承载（session.md 权威；2026-11-27 用户裁决「有没有 scheme 来承载我这个三段式的描述……页面上怎么承载」）。
 * 2026-11-29 issue #64 用户裁决：三阶段可视闭环——阶段行可展开（过程+产物+ref chip 化），
 * 阶段产物 chip 点击切右栏文档详情（与 agent 会话查看体验同源），引用点击复用既有 ref 弹窗。
 * 数据流：GET /v1/session-config（描述/背景预算/元数据回写开关——PUT 保存，随 --allow-apply
 * 门控）+ GET /v1/session-config/writebacks（第三段回整账）+ chat 侧 ContextPack chunks/
 * 转录文档引用（setStageSources 注入，零新增后端面）。
 * 三段进度=诚实推导；纯函数（归一/推导/渲染各函数）零 DOM 依赖——node 单测。 */

import { esc, trunc, fmtNum } from '../core/format.js';
import { chip, objRoute } from '../render/chips.js';
import { renderMarkdown, splitFrontmatter, rawDisclosure } from '../render/md.js';
import { metaHeaderHtml, frontMetaOf } from '../render/meta-header.js';
import { REF_KINDS } from '../render/refs.js';
import { t as tr } from '../core/i18n.js';
import { CHAT } from './chat-state.js';

/* ---------- 纯逻辑（node 单测直测） ---------- */

/** #137 三段 scheme 基线（与 internal/repository.DefaultSessionScheme 同词形同边界：
 * S1/S3 composer=off、S2=on；S1 可改文档、S3 只读）。前端零硬编码，运行时以 GET
 * /v1/session-config 的 scheme 覆盖本基线。 */
export const DEFAULT_STAGE_SCHEME = [
  {
    id: 's1', label: '背景装配', sessionId: '', composer: 'off', canEditDoc: true,
    llm: { provider: 'openai-default', modelTier: 'high', systemPrompt: '你是背景装配器：先用系统检索面查上下文，再产出结构化 ContextPack；禁编造来源。', ruleRefs: ['rule/rule_ctx.md'], fewShot: [] },
    outputs: ['ContextPack'], adapters: ['ctx37-pack', 'rag'], structure: ['来源', '命中', 'score', '摘要'],
    special: '禁插入对话；允许修改上下文文档（草稿→Apply 闸，不绕过闸写）', scope: '',
  },
  {
    id: 's2', label: '任务执行', sessionId: '', composer: 'on', canEditDoc: true,
    llm: { provider: 'openai-default', modelTier: 'high', systemPrompt: '你是任务执行会话：读→答→盘→问→PLAN→确认→draft+中文小结→可改→apply；会话不直接执行命令。', ruleRefs: ['rule/rule_ux.md'], fewShot: [] },
    outputs: ['DocDraft'], adapters: ['doc-draft', 'apply'], structure: ['问题', 'PLAN', 'draft', 'apply'], special: '', scope: '',
  },
  {
    id: 's3', label: '整理复盘', sessionId: '', composer: 'off', canEditDoc: false,
    llm: { provider: 'openai-default', modelTier: 'standard', systemPrompt: '你是整理复盘器：只读 apply 前后差异，产出 DocDiff 与元数据回写账；不插对话。', ruleRefs: ['concepts/session.md'], fewShot: [] },
    outputs: ['DocDiff', 'SessionWriteback'], adapters: ['doc-diff', 'writeback'], structure: ['改前', '改后', '触发 apply 锚'], special: '默认自动 session；不插对话', scope: '',
  },
];

const csv = (v) => String(v == null ? '' : v).split(/[\s,，、]+/).map((x) => x.trim()).filter(Boolean);

/** 单段 scheme 归一（缺项回退基线；拦截非法值只在后端，前端诚实显示提交值）。 */
export function normalizeStageScheme(raw, idx) {
  const base = DEFAULT_STAGE_SCHEME[idx] || DEFAULT_STAGE_SCHEME[0];
  const r = raw && typeof raw === 'object' ? raw : {};
  const llm = r.llm && typeof r.llm === 'object' ? r.llm : {};
  const id = String(r.id || base.id);
  return {
    id,
    label: String(r.label || base.label),
    sessionId: String(r.sessionId || ''),
    composer: String(r.composer || base.composer) === 'on' ? 'on' : 'off',
    canEditDoc: r.canEditDoc != null ? r.canEditDoc === true : base.canEditDoc,
    llm: {
      provider: String(llm.provider || base.llm.provider),
      modelTier: String(llm.modelTier || base.llm.modelTier),
      systemPrompt: String(llm.systemPrompt != null ? llm.systemPrompt : base.llm.systemPrompt),
      ruleRefs: Array.isArray(llm.ruleRefs) ? llm.ruleRefs.map(String) : csv(llm.ruleRefs || base.llm.ruleRefs),
      fewShot: Array.isArray(llm.fewShot) ? llm.fewShot.map(String) : csv(llm.fewShot || base.llm.fewShot),
    },
    outputs: Array.isArray(r.outputs) ? r.outputs.map(String) : csv(r.outputs || base.outputs),
    adapters: Array.isArray(r.adapters) ? r.adapters.map(String) : csv(r.adapters || base.adapters),
    structure: Array.isArray(r.structure) ? r.structure.map(String) : csv(r.structure || base.structure),
    special: String(r.special != null ? r.special : base.special),
    scope: String(r.scope || ''),
  };
}

/** 三段 scheme 归一（缺失段按 s1/s2/s3 基线补齐——GET 载荷半缺也保持可编辑）。 */
export function normalizeStageSchemeList(raw) {
  const list = Array.isArray(raw) ? raw : [];
  const byId = {};
  for (const x of list) if (x && x.id) byId[String(x.id)] = x;
  return DEFAULT_STAGE_SCHEME.map((b, i) => normalizeStageScheme(byId[b.id] || list[i] || b, i));
}

/** 段标签数组（chat-stage tab 用；顺序恒 s1/s2/s3）。 */
export function stageLabelsOf(scheme) {
  return normalizeStageSchemeList(scheme).map((s) => s.label);
}

/** 单段 composer 可见性（off=禁插对话；缺席回退基线）。 */
export function stageComposerOf(scheme, n) {
  const st = normalizeStageSchemeList(scheme)[Number(n) - 1];
  return !!(st && st.composer === 'on');
}

/** GET 载荷 → 视图模型（字段逐项归一缺省——缺席=scheme 缺省，不冒充）。 */
export function normalizeSessionConfig(data) {
  const d = data && typeof data === 'object' ? data : {};
  const c = d.config && typeof d.config === 'object' ? d.config : {};
  const st = c.stages && typeof c.stages === 'object' ? c.stages : {};
  const def = {
    s1: '第一段·背景装配（LLM 描述命令 → tag 分析先查 CtxCache → 三路注入 → builtin RAG → 类似 session → developer_system 定位仓库 → 背景 ≤5k 逐块溯源）',
    s2: '第二段·任务执行（反复 ask 询问；会话没有命令——只产文档预更新 draft；等待用户 apply）',
    s3: '第三段·整理复盘（apply 触发：DocDiff 改前→改后 + ref/tag/重要程度/metainfo 回整）',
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
    scheme: normalizeStageSchemeList(c.sessionScheme || c.scheme || d.sessionScheme || d.scheme),
    scopeScheme: (c.scopeScheme && typeof c.scopeScheme === 'object') ? c.scopeScheme : {},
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
    return { type: 'obj', kind: 'Doc', scope: 'global', name: res, path: '', label: res || tr('整理复盘'), score: 0 };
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
    { n: 2, name: tr('第二段·任务执行'), done: !running && !!wb, active: running,
      detail: running ? tr('会话运行中（反复 ask 询问；产出=文档预更新 draft）') : (wb ? tr('预更新已 apply——进入整理复盘') : tr('等待输入或等待 apply（会话没有命令——只产 draft）')),
      artifacts: normalizeStageArtifacts(i.artifacts) },
    { n: 3, name: tr('第三段·整理复盘'), done: !!wb, active: false,
      detail: wb ? (wb.resource + (wb.importanceDelta ? tr(' · importance +') + wb.importanceDelta : '') + (wb.tagsAdded && wb.tagsAdded.length ? tr(' · tag+') + wb.tagsAdded.length : '')) : tr('apply 后自动触发（DocDiff 改前→改后 + 元数据回写）'),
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

/** S1 结构化上下文文档终态：基础命令 / Index / TagCtxShard 三块逐行可点（#137 验收 2）。
 * 数据源=ContextPack chunks（kind/scope/name/score/why）；缺席=诚实空态，不编造。 */
export function renderContextDoc(chunks) {
  const rows = normalizeStageChunks(chunks);
  const groupOf = (c) => {
    const k = String(c.kind || '').toLowerCase();
    const why = String(c.why || '');
    if (k.includes('tool') || k.includes('command') || why.includes('命令')) return '基础命令';
    if (k.includes('tag') || k.includes('ctxshard') || k.includes('shard')) return 'TagCtxShard';
    return 'Index';
  };
  const groups = { '基础命令': [], Index: [], TagCtxShard: [] };
  for (const c of rows) groups[groupOf(c)].push(c);
  const block = (name, list) => '<div class="ctxdoc-block"><div class="ctxdoc-h mono small">' + esc(name) + '</div>' +
    (list.length ? list.map((c) => '<div class="mini-row"><div class="mr-main"><div>' +
      '<span class="lk mono" data-cc-stage-ref data-cc-stage-ref-kind="' + esc(c.kind) +
      '" data-cc-stage-ref-scope="' + esc(c.scope) + '" data-cc-stage-ref-name="' + esc(c.name) +
      '">' + esc(trunc(c.name, 48)) + '</span> ' +
      '<span class="mono faint small">' + esc([c.kind, c.scope].filter(Boolean).join('/')) + '</span> ' +
      chip(String(Math.round(c.score)), c.score >= 60 ? 'ok' : 'mute') +
      (c.why ? ' <span class="small faint">' + esc(trunc(c.why, 72)) + '</span>' : '') +
      '</div></div></div>').join('')
      : '<div class="small faint">' + esc(tr('（本块暂无候选）')) + '</div>') + '</div>';
  return '<div class="ctxdoc" data-ctxdoc>' +
    '<div class="ctxdoc-h"><b>' + esc(tr('结构化上下文文档')) + '</b>' +
    '<span class="small faint">' + esc(tr('ContextPack · 逐块可点（来源/命中/score/摘要）')) + '</span></div>' +
    block('基础命令', groups['基础命令']) + block('Index', groups.Index) + block('TagCtxShard', groups.TagCtxShard) +
    '</div>';
}

/** S3 整理复盘：DocDiff 改前→改后（数据源=回整账 importanceDelta/tagsAdded；缺席诚实空态）。 */
export function renderDocDiff(artifacts, writebacks) {
  const rows = (Array.isArray(writebacks) ? writebacks : []).map((w) => {
    if (!w || typeof w !== 'object') return null;
    const changes = [];
    if (w.importanceDelta) changes.push({ field: 'importance', before: '', after: (w.importanceDelta > 0 ? '+' : '') + w.importanceDelta + tr('（现势增量）') });
    if (w.tagsAdded && w.tagsAdded.length) changes.push({ field: 'tags', before: '', after: w.tagsAdded.join(', ') });
    if (w.verdict) changes.push({ field: 'verdict', before: '', after: w.verdict });
    if (!changes.length) return null;
    return { resource: String(w.resource || ''), at: String(w.at || ''), changes };
  }).filter(Boolean).slice(0, 8);
  if (!rows.length) {
    return '<div class="small faint" style="margin-top:6px">' + esc(tr('暂无 DocDiff——apply 后自动生成「改前→改后」复盘账（缺席不编造）。')) + '</div>';
  }
  return '<h3 class="sec-title" style="margin:8px 0 4px">' + esc(tr('DocDiff（改前与改后）')) + '</h3>' +
    rows.map((r) => '<div class="mini-row"><div class="mr-main"><div class="mono small">' + esc(trunc(r.resource, 60)) + '</div>' +
      r.changes.map((c) => '<div class="mr-sub small">' + esc(c.field) + '：' +
        (c.before ? esc(c.before) + ' → ' : '') + '<b>' + esc(c.after) + '</b></div>').join('') +
      '<div class="mr-sub small faint">' + esc(r.at) + '</div></div></div>').join('');
}

/** #137 单段 scheme 编辑面（表现/参数全部可见可编辑：composer/canEditDoc/LLM/结构/特殊要求）。
 * 纯 HTML，无 DOM 依赖；保存由 mount 侧统一收集 PUT /v1/session-config。 */
export function stageSchemeEditorHtml(st, n) {
  const x = normalizeStageScheme(st, Number(n) - 1);
  const one = (v) => String(v || '');
  const csvText = (arr) => (Array.isArray(arr) ? arr.join(', ') : '');
  return '<div class="stage-scheme" data-stage-scheme="' + n + '">' +
    '<div class="stage-scheme-h"><b>' + esc(tr('段 scheme')) + '</b>' +
    '<span class="small faint">' + esc(tr('表现/参数由 scheme 声明，保存即生效（零硬编码）')) + '</span></div>' +
    '<div class="stage-scheme-grid">' +
    '<label class="small">' + esc(tr('标签')) + '<input class="inp" data-stage-scheme-label="' + n + '" value="' + esc(one(x.label)) + '"></label>' +
    '<label class="small">' + esc(tr('独立会话 id')) + '<input class="inp mono" data-stage-scheme-session="' + n + '" value="' + esc(one(x.sessionId)) + '" placeholder="' + esc(tr('空=同会话（宿主未派生独立段会话）')) + '"></label>' +
    '<label class="small">' + esc(tr('composer')) + '<select class="inp" data-stage-scheme-composer="' + n + '">' +
    '<option value="off"' + (x.composer === 'off' ? ' selected' : '') + '>off（禁插对话）</option>' +
    '<option value="on"' + (x.composer === 'on' ? ' selected' : '') + '>on（可插对话）</option></select></label>' +
    '<label class="small stage-scheme-chk"><input type="checkbox" data-stage-scheme-editdoc="' + n + '"' + (x.canEditDoc ? ' checked' : '') + '> ' + esc(tr('允许改文档（草稿→Apply）')) + '</label>' +
    '<label class="small">' + esc(tr('LLM Provider')) + '<input class="inp" data-stage-scheme-provider="' + n + '" value="' + esc(x.llm.provider) + '"></label>' +
    '<label class="small">' + esc(tr('Model tier')) + '<select class="inp" data-stage-scheme-tier="' + n + '">' +
    ['low', 'standard', 'high'].map((t) => '<option value="' + t + '"' + (x.llm.modelTier === t ? ' selected' : '') + '>' + t + '</option>').join('') +
    '</select></label>' +
    '<label class="small stage-scheme-wide">' + esc(tr('系统提示词')) + '<textarea class="inp" rows="2" data-stage-scheme-prompt="' + n + '">' + esc(x.llm.systemPrompt) + '</textarea></label>' +
    '<label class="small">' + esc(tr('规则引用（逗号分隔）')) + '<input class="inp" data-stage-scheme-rules="' + n + '" value="' + esc(csvText(x.llm.ruleRefs)) + '"></label>' +
    '<label class="small">' + esc(tr('结构字段（逗号分隔）')) + '<input class="inp" data-stage-scheme-structure="' + n + '" value="' + esc(csvText(x.structure)) + '"></label>' +
    '<label class="small">' + esc(tr('adapters（逗号分隔）')) + '<input class="inp" data-stage-scheme-adapters="' + n + '" value="' + esc(csvText(x.adapters)) + '"></label>' +
    '<label class="small">' + esc(tr('产物（逗号分隔）')) + '<input class="inp" data-stage-scheme-outputs="' + n + '" value="' + esc(csvText(x.outputs)) + '"></label>' +
    '<label class="small stage-scheme-wide">' + esc(tr('特殊要求')) + '<textarea class="inp" rows="2" data-stage-scheme-special="' + n + '">' + esc(x.special) + '</textarea></label>' +
    '</div></div>';
}

/** 三段设置卡 + 进度条 + 复盘账（纯渲染——输入模型 → HTML）。 */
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
      body = '<h3 class="sec-title" style="margin:0 0 4px">' + esc(tr('复盘结论/文档')) + '</h3>' +
        renderStageDocs(s.artifacts) + renderDocDiff(s.artifacts, writebacks);
    }
    const scheme = normalizeStageSchemeList(cfg.scheme)[s.n - 1];
    body += stageSchemeEditorHtml(scheme, s.n);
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
    chip('Scheme', 'mute tiny') + ' ' +
    (persistent ? chip(tr('已持久化'), 'ok tiny') : chip(tr('缺省（未持久化）'), 'warn tiny')) + '</span></div>' +
    '<div class="card-b">' +
    (stages || []).filter((s) => s && s.n).map(stageRow).join('') +
    '<div class="small faint" style="margin-top:6px">' + esc(tr('背景预算 ')) + esc(fmtNum(cfg.backgroundMaxChars)) + tr(' 字 · 逐块溯源 ') +
    esc(disp(cfg.blockAttribution)) + tr(' · 元数据回写 ') + esc(disp(cfg.metaAutoUpdate)) +
    tr(' · Provider ') + esc(cfg.provider) + ' / ' + esc(cfg.model) + '</div>' +
    (wbRows ? '<h3 class="sec-title" style="margin:10px 0 4px">' + esc(tr('复盘账（第三段）')) + '</h3>' + wbRows : '') +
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
    '<label class="small" style="display:block;margin-top:6px">' + esc(tr('scope 覆盖（JSON；如 business-scope 的 sessionScheme 增量）')) +
    '<textarea class="inp mono" data-stage-scope-scheme rows="2" style="width:100%" placeholder=\'{"business-scope":[{"id":"s2","label":"业务任务执行","composer":"on","canEditDoc":true}]}\'>' +
    esc(JSON.stringify(cfg.scopeScheme || {}, null, 2)) + '</textarea></label>' +
    '<div style="display:flex;gap:10px;margin-top:6px" class="small">' +
    '<label><input type="checkbox" data-stage-chk="blockAttribution"' + (cfg.blockAttribution ? ' checked' : '') + '> ' + esc(tr('背景逐块溯源')) + '</label>' +
    '<label><input type="checkbox" data-stage-chk="metaAutoUpdate"' + (cfg.metaAutoUpdate ? ' checked' : '') + '> ' + esc(tr('第三段属性自动回整')) + '</label>' +
    '</div>' +
    '<div style="margin-top:8px;display:flex;gap:8px;align-items:center">' +
    '<button class="btn btn-secondary sm" data-stage-save>' + esc(tr('Apply 保存并生效')) + '</button>' +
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

/** 从编辑面收集三段 scheme（表单 → PUT 载荷；无表单=保留当前模型，不伪造）。 */
export function collectStageScheme(box) {
  const q = (sel) => (box && box.querySelector ? box.querySelector(sel) : null);
  const val = (sel) => { const el = q(sel); return el ? String(el.value || '') : ''; };
  const csv = (v) => String(v || '').split(/[\s,，、]+/).map((x) => x.trim()).filter(Boolean);
  const out = [];
  for (const n of [1, 2, 3]) {
    const label = val('[data-stage-scheme-label="' + n + '"]');
    if (!label) return null; // 表单未渲染=不动 scheme
    const edit = q('[data-stage-scheme-editdoc="' + n + '"]');
    out.push({
      id: 's' + n,
      label,
      sessionId: val('[data-stage-scheme-session="' + n + '"]').trim(),
      composer: val('[data-stage-scheme-composer="' + n + '"]') === 'on' ? 'on' : 'off',
      canEditDoc: !!(edit && edit.checked),
      llm: {
        provider: val('[data-stage-scheme-provider="' + n + '"]').trim() || 'openai-default',
        modelTier: val('[data-stage-scheme-tier="' + n + '"]').trim() || 'standard',
        systemPrompt: val('[data-stage-scheme-prompt="' + n + '"]'),
        ruleRefs: csv(val('[data-stage-scheme-rules="' + n + '"]')),
        fewShot: [],
      },
      outputs: csv(val('[data-stage-scheme-outputs="' + n + '"]')),
      adapters: csv(val('[data-stage-scheme-adapters="' + n + '"]')),
      structure: csv(val('[data-stage-scheme-structure="' + n + '"]')),
      special: val('[data-stage-scheme-special="' + n + '"]'),
      scope: '',
    });
  }
  return out;
}

/** scheme 生效于前端表现：同步段标签 + composer 显隐（S1/S3 off、S2 on；零硬编码）。 */
export function applyStageScheme(chats, scheme) {
  const c = chats && typeof chats === 'object' ? chats : CHAT;
  c.stageScheme = normalizeStageSchemeList(scheme);
  c.stageLabels = c.stageScheme.map((x) => x.label);
  return c.stageScheme;
}

function paint(box) {
  /* #239：内置会话没有 Agent 流程三段/预算/写回——右栏整卡退场（宿主会话零变化）。 */
  if (CHAT.builtin === true) { box.innerHTML = ''; box.hidden = true; return; }
  box.hidden = false;
  if (!STAGES.model) return;
  applyStageScheme(CHAT, STAGES.model.scheme);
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
    const scheme = collectStageScheme(box);
    if (scheme) payload.scheme = scheme;
    const scopeBox = q('[data-stage-scope-scheme]');
    if (scopeBox && scopeBox.value.trim()) {
      try { payload.scopeScheme = JSON.parse(scopeBox.value); } catch {
        const m = q('[data-stage-msg]'); if (m) m.textContent = tr('scope 覆盖 JSON 不可解析——未保存。'); return;
      }
    } else {
      payload.scopeScheme = {};
    }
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
  /* #239：内置会话不拉 dsh 会话配置、不渲染 Agent 流程卡（也不能从缓存复活）。 */
  if (CHAT.builtin === true) { box.innerHTML = ''; box.hidden = true; return; }
  wireStages(box, el);
  await refresh(box);
}

/** repaintSessionStages 轻量重绘（chat refreshState 每拍调用——不重新拉数，只重推进度）。 */
export function repaintSessionStages(el) {
  STAGES.el = el || STAGES.el;
  const box = el && el.querySelector ? el.querySelector('[data-stages-panel]') : null;
  if (!box) return;
  if (CHAT.builtin === true) { box.innerHTML = ''; box.hidden = true; return; }
  if (!STAGES.model) return;
  wireStages(box, el);
  paint(box);
}
