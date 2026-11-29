/* chat.js —— 会话屏 v5（2026-11-27 D 批）：DeepSeek harness 展示类型对账（chat-ds.md）。
 * v4（C 批）通路底座全保留：chatFaces 桥/增量渲染/贴底跟随/requestId 销账/steer|queue/停止。
 * v5 新词族（映射纯函数拆 chat-nodes.js——上游 locale.ts zh 段+conversation-nodes 逐条对账）：
 *   notice（D1 轮触发行卡：后台任务状态更新/自动化任务/子任务状态更新…+D2 上下文注入行：
 *   form=notice 摘要一行）/turntail（D3 已完成，用时 X/处理失败/已停止/max-tokens+hint）/
 *   todo（D4 更新任务清单 {done}/{total}）/retry（D8）/tool 五态+专名标题+关键参数摘要+
 *   meta 计数（D5/D6/D7）+usage pill（D10）+时钟（D13）。
 *   病根修复：tool/result 结果词形=data.message.content 块（旧读 data.content——「执行中…」卡死）。
 * B 批（用户点名）：chat-refs.js——引用条（图2 词形 chip+打开）+详情弹窗；md.js 代码块头横幅
 * （语言/复制/换行，D11）；思考行对齐「思考」+首行预览（D12）。 */

import { esc, trunc, relAge } from '../core/format.js';
import { chip } from '../render/chips.js';
import { sessBacklinksHtml } from './chat-links.js';
export { sessBacklinksHtml } from './chat-links.js';
import { mountSessionCtx } from './sessionctx.js';
import { mountSessionStages, repaintSessionStages, setStageSources } from './session-stages.js';
import { openProviderDrawer } from './workflow-config.js';
import { t as tr, getLocale } from '../core/i18n.js';
import { FIO_HI, FIO_SUB, FIO_QUESTIONS, MORE_SAMPLES } from '../core/fio-intro.js';
import { sessionLabel, isArchived, sessionMetaHtml } from '../core/session-lifecycle.js';
import {
  mapTranscript, blocksOf, nodeKey, turnTailOf, todoModel, usageTotal, usageDetail, formatClock,
} from './chat-nodes.js';
import { nodeHtml } from './chat-views.js';
import { extractRefs, chunkRefs, mountRefs, classifyMentions, refTarget } from './chat-refs.js';
export { blocksOf, mapTranscript, nodeKey };
/* #68 会话工作台：复用既有 diff/markdown/modal/阶段纯函数（零新增后端面、零翻译层改动）。 */
import { diffLines, renderDiff, diffStats } from '../render/diff.js';
import { renderMarkdown, splitFrontmatter, rawDisclosure } from '../render/md.js';
import { metaHeaderHtml, frontMetaOf } from '../render/meta-header.js';
import { objRoute } from '../render/chips.js';
import { htmlModal, toast } from './modal.js';
import { deriveStageState, renderStageChunks, renderStageDocs } from './session-stages.js';

function faces() {
  return (typeof window !== 'undefined' && window.__CC && window.__CC.chatFaces) || null;
}

/* ---------- 纯函数（chat-nodes.js v5 权威——顶部 import+export 已兼容旧测试锚） ---------- */

/** 增量分派（C-04）：nodeKey(seq+kind) 已渲染的不重出；返回真正的新节点尾片。
 * 全量分片词形（firstPaint=true 或 seq 回退）=整列重画（路由切换/重连兜底）。
 * nodeKey 权威在 chat-nodes.js（chat-views 依赖）——此处 re-export 兼容旧测试锚。 */
export function nextBatch(nodes, paintedKeys, firstPaint) {
  const rows = Array.isArray(nodes) ? nodes : [];
  if (firstPaint) return rows;
  const out = rows.filter((n) => !paintedKeys.has(nodeKey(n)));
  return out;
}

/** 发送模式判别（C-01）：state.running=true → steer（立即注入），否则 queue（排队落投）。
 * 纯函数——判别词形单点，测试锚 = 两分支词形。 */
export function modeForState(st) {
  return !!(st && st.running === true) ? 'steer' : 'queue';
}

/** 会话行分组键（C-06）：today / earlier 两词形（宿主 updatedAt 毫秒）。 */
export function dayGroupOf(updatedAt, nowMs) {
  const t = Number(updatedAt) || 0;
  if (!t) return 'earlier';
  const now = Number(nowMs) || Date.now();
  const startOf = new Date(now); startOf.setHours(0, 0, 0, 0);
  return (now - t) < 24 * 3600 * 1000 && startOf.getTime() <= t ? 'today' : 'earlier';
}

/* ---------- 屏内存态 ---------- */

const CHAT = {
  sessionId: '',       // 当前会话（宿主发 id——零手填）
  readOnly: false,     // 生命周期两态（issue #67 ③）：进行中可聊 / 已归档只读（composer 禁用态）
  timer: 0,            // 轮询定时器（导航离开即清）
  pending: [],         // 待达回声 {text, requestId, at}（C-05 按 requestId 销账）
  lastSeq: 0,          // 已渲染转录尾（增量分派锚）
  painted: new Set(),  // 已渲染节点键（nodeKey 族）
  seenSeq: new Map(),  // 会话 id → 已见尾 seq（未读点 highwater）
  state: null,         // 最近一次 chat-state 词形
  el: null,            // 当前屏根（路由切换换引用）
  ctx: null,           // 当前屏注入上下文（#68 apply/dock 现读用）
  lastNodes: [],       // 最近映射节点（B1 引用抽取源）
  refs: {},            // 引用条模型 {docs, files, chunks}（B2）
  refsChunks: [],      // ContextPack chunks（#37 真实装配包同源，会话切换时懒拉）
  ctxAssembly: null,   // #37 第一段装配包元信息（revision/degraded=false/prefix 复用锚）
  paintRefs: null,     // mountRefs 返回的条重绘 fn（B3 挂载后可用）
  dockTabs: [],        // #68 ②：右/左栏资源 tab 集 [{key,label,ref,html,error}]
  dockActive: '',      // #68 ②：当前激活 tab key
  stageTab: 1,         // #68 ①：中间段三阶段当前 tab
  stageWritebacks: [], // #68 ①：回整账（api.sessionWritebacks 现读）
  editTarget: null,    // #68 ③：文档编辑会话目标（宿主注入；缺席=普通会话）
  view: 'chat',        // #68 ④：chat | apply（apply=diff 确认视图）
  apply: null,         // #68 ④：{model, diffs, activeKey, edits}
  applySeq: 0,         // #68 ④：已处理的「确认修改」用户节点 seq（防轮询重复切视图）
};

const LAST = { route: '', paramKey: '', locale: '' };

/* ========== #68 会话工作台：纯函数层（零 DOM——node 直测） ========== */

const STAGE_LABELS = ['背景装配', '预算执行', '属性回整'];
export const RESOURCE_TAB_KEY = '__resource__';

/** ① 三阶段 tab 模型：完成/进行中/待触发三态，阶段推进即点亮，已完成可回看。
 * 数据源=deriveStageState（#64 闭环纯函数）——缺席一律显式，不编造阶段产物。 */
export function stageTabModel(input) {
  const stages = deriveStageState(input || {});
  return [1, 2, 3].map((n) => {
    const s = stages.find((x) => x && x.n === n) || {};
    return {
      n,
      label: tr(STAGE_LABELS[n - 1]),
      full: String(s.name || ''),
      state: s.done ? 'done' : s.active ? 'active' : 'idle',
      detail: String(s.detail || ''),
      chunks: s.chunks || [],
      artifacts: s.artifacts || [],
    };
  });
}

function stageBodyHtml(tab) {
  if (!tab) return '<div class="small faint">' + esc(tr('本阶段暂无可展开的过程或产物。')) + '</div>';
  const head = '<div class="chat-stage-detail">' + esc(tab.detail || tr('本阶段暂无记录。')) + '</div>';
  if (tab.n === 1) return head + renderStageChunks(tab.chunks);
  return head + renderStageDocs(tab.artifacts);
}

/** ① 中间段 tab 条 + 当前 tab 内容（点击切 tab 由 screen 事件委托接管）。 */
export function stageTabsHtml(tabs, activeN) {
  const list = (Array.isArray(tabs) ? tabs : []).filter(Boolean);
  const active = Number(activeN) || 1;
  const strip = list.map((x) =>
    '<button type="button" class="chat-stage-tab ' + esc(x.state) + (x.n === active ? ' on' : '') +
    '" data-cc-stage-tab="' + x.n + '" data-dockkit-tab aria-selected="' + (x.n === active ? 'true' : 'false') +
    '" title="' + esc(x.full || x.label) + '">' +
    '<span class="chat-stage-no">' + x.n + '</span><span class="chat-stage-label">' + esc(x.label) + '</span>' +
    (x.state === 'done' ? '<span class="chat-stage-mark">✓</span>' : '') + '</button>').join('');
  const current = list.find((x) => x.n === active) || list[0] || null;
  return '<div class="chat-stage-tabs" data-cc-stage-tabs>' + strip + '</div>' +
    '<div class="chat-stage-body" data-cc-stage-body>' + stageBodyHtml(current) + '</div>';
}

/** ② ref → dock tab 键（同源去重：对象三段词 / 文件路径）。 */
export function dockKeyOf(ref) {
  const r = ref && typeof ref === 'object' ? ref : {};
  if (r.type === 'file' || r.path) return 'file:' + String(r.path || '');
  return 'obj:' + [String(r.kind || 'Doc'), String(r.scope || 'global'), String(r.name || '')].join('/');
}

export function dockLabelOf(ref) {
  const r = ref && typeof ref === 'object' ? ref : {};
  return String(r.label || (r.type === 'file' || r.path ? String(r.path || '') :
    [r.kind || 'Doc', r.scope || 'global', r.name || ''].join('/')));
}

/** ② dock tab 条：每 ref 一 tab，单关 × + 一键全部关闭；DOM 锚同 dsh agent 词族。 */
export function dockTabsHtml(tabs, activeKey) {
  const list = (Array.isArray(tabs) ? tabs : []).filter(Boolean);
  const rows = list.map((x) =>
    '<div class="chat-dock-tab' + (x.key === activeKey ? ' on' : '') +
    '" data-cc-dock-tab="' + esc(x.key) + '" data-dockkit-tab data-sidebar-right-tab' +
    ' role="tab" tabindex="0" aria-selected="' + (x.key === activeKey ? 'true' : 'false') + '" title="' + esc(x.label) + '">' +
    '<span class="chat-dock-tab-name">' + esc(trunc(x.label, 28)) + '</span>' +
    '<span class="chat-dock-x" data-cc-dock-close="' + esc(x.key) + '" role="button" aria-label="' + esc(tr('关闭标签')) + '">×</span>' +
    '</div>').join('');
  return '<div class="chat-dock-tabs" data-cc-dock-tabs>' + rows +
    (list.length ? '<button type="button" class="chat-dock-closeall" data-cc-dock-closeall>' + esc(tr('全部关闭')) + '</button>' : '') +
    '</div>';
}

/** ② 默认资源 tab：只列当前会话真实引用/chunks（零引用=诚实空态）。 */
export function resourceListHtml(refs) {
  const r = refs && typeof refs === 'object' ? refs : {};
  const rows = [].concat(
    (Array.isArray(r.docs) ? r.docs : []).map((x) => ({ ...x, _g: tr('文档') })),
    (Array.isArray(r.files) ? r.files : []).map((x) => ({ ...x, _g: tr('文件') })),
    (Array.isArray(r.chunks) ? r.chunks : []).map((x) => ({ ...x, _g: tr('上下文') })),
  );
  if (!rows.length) {
    return '<div class="chat-dock-empty">' + esc(tr('暂无相关文档或上下文——会话产生引用后会在这里出现。')) + '</div>';
  }
  return rows.slice(0, 24).map((x, i) =>
    '<button type="button" class="chat-dock-res" data-cc-dock-open="' + String(i) + '"' +
    ' data-cc-ref-kind="' + esc(x.kind || '') + '" data-cc-ref-scope="' + esc(x.scope || 'global') +
    '" data-cc-ref-name="' + esc(x.name || '') + '" data-cc-ref-path="' + esc(x.path || '') +
    '" title="' + esc(dockLabelOf(x)) + '">' +
    '<span class="chat-dock-res-g">' + esc(x._g) + '</span>' +
    '<span class="chat-dock-res-name">' + esc(trunc(dockLabelOf(x), 48)) + '</span></button>').join('');
}

export function dockBodyHtml(tab, refs) {
  if (!tab) {
    return '<div class="chat-dock-empty">' + esc(tr('标签已全部关闭——点对话里的引用可重新打开。')) + '</div>';
  }
  if (tab.key === RESOURCE_TAB_KEY) return resourceListHtml(refs);
  if (tab.error) return '<div class="chat-dock-empty">' + esc(tab.error) + '</div>';
  if (tab.html) return tab.html;
  return '<div class="chat-dock-empty">' + esc(tr('正文现读中…')) + '</div>';
}

/** ③ 文档编辑会话目标归一：宿主只给真 ref 才认；缺席=普通会话（零编造）。 */
export function editTargetOf(signal) {
  const s = signal && typeof signal === 'object' ? signal : null;
  if (!s) return null;
  const name = String(s.name || '');
  const path = String(s.path || '');
  if (!name && !path) return null;
  const kind = String(s.kind || '');
  const scope = String(s.scope || 'global');
  const key = name || path.split('/').pop() || '';
  return {
    kind: kind || 'DesignDoc',
    scope,
    name: key,
    repo: String(s.repo || ''),
    path: path || name,
    label: String(s.label || (kind ? kind + '/' + scope + '/' + key : (path || name))),
    content: s.content != null ? String(s.content) : undefined,
  };
}

/** 宿主注入位（多别名兼容）；只接受对象形态，空值一律降级普通会话。 */
export function editTargetFromWindow(w) {
  const host = w && typeof w === 'object' ? w : null;
  if (!host) return null;
  return editTargetOf(host.__CC_CHAT_EDIT_TARGET__ || host.__CC_EDIT_TARGET__ || host.__CC_CHAT_EDIT__);
}

/** ③ 文档本体（中间栏）：frontmatter 不入正文，元数据走公用 header，原文字折叠。 */
export function editDocBodyHtml(content, target) {
  const s = String(content == null ? '' : content);
  if (!s.trim()) {
    return '<div class="chat-edit-empty">' + esc(tr('文档正文暂不可读——恢复后重进本会话即现读。')) + '</div>';
  }
  const t = target || {};
  const meta = frontMetaOf(s, t.kind, t.scope, t.name);
  return '<div class="chat-edit-doc">' +
    metaHeaderHtml(meta, {}) +
    '<div class="chat-md" data-cc-edit-md>' + renderMarkdown(splitFrontmatter(s).body) + '</div>' +
    rawDisclosure(tr('原文'), s) + '</div>';
}

/** ④ scheme 文件判别（路径词形保守判据；非 scheme 不画 scheme 差异块）。 */
export function schemePathOf(path) {
  const p = String(path || '').toLowerCase();
  return /(^|\/)schemes?(\/|$)|scheme\.ya?ml$/.test(p);
}

/** ④ 会话文档修改清单 → 确认视图模型（面缺席=present=false，不冒充空清单）。 */
export function applyModelOf(data, sessionId) {
  const base = normalizeDocEdits(data, sessionId);
  return {
    present: base.present,
    sessionId: base.sessionId,
    count: base.count,
    files: base.items.map((x) => ({ ...x, key: x.repo + '::' + x.path, scheme: schemePathOf(x.path) })),
  };
}

/** ④ YAML 标量字段抽取（只认 `缩进 key: 值` 且值非容器/注释；人工可改的就是这些真字段）。 */
export function schemeFieldsOf(content, cap = 40) {
  const out = [];
  String(content == null ? '' : content).split('\n').forEach((line) => {
    if (out.length >= (Number(cap) || 40)) return;
    if (/^\s*(#|-|>|\|)/.test(line)) return;
    const m = /^(\s*)([A-Za-z_][\w.-]*)\s*:\s*([^#\n]*?)(\s*)$/.exec(line);
    if (!m) return;
    const value = m[3].trim();
    if (!value || /^[\[{]/.test(value)) return;
    out.push({ key: m[2], value, indent: m[1].length });
  });
  return out;
}

/** ④ 人工改值 → 新正文（逐行替换同名字段标量；键不存在=原样，零编造字段）。 */
export function applySchemeValues(content, edits) {
  const e = edits && typeof edits === 'object' ? edits : {};
  return String(content == null ? '' : content).split('\n').map((line) => {
    const m = /^(\s*)([A-Za-z_][\w.-]*)\s*:\s*([^#\n]*?)(\s*)$/.exec(line);
    if (!m || !Object.prototype.hasOwnProperty.call(e, m[2])) return line;
    const v = String(e[m[2]] == null ? '' : e[m[2]]).replace(/[\r\n]+/g, ' ').trim();
    return m[1] + m[2] + ': ' + v;
  }).join('\n');
}

/** ④ scheme 差异块（复用 diff.renderDiff 红绿词形；可展开手调）。 */
export function schemeDiffHtml(diff) {
  const d = diff || {};
  const lines = Array.isArray(d.schemeLines) ? d.schemeLines : [];
  const st = diffStats(lines);
  return '<details class="chat-scheme" open><summary class="chat-scheme-sum">' +
    '<span class="ex-chev">▶</span>' + esc(tr('scheme 变更')) + ' ' +
    chip('+' + st.add + ' / -' + st.del, 'llm') +
    '<button type="button" class="btn btn-ghost sm" data-cc-scheme-expand>' + esc(tr('展开手调')) + '</button></summary>' +
    '<div class="chat-scheme-body">' + renderDiff(lines) + '</div></details>';
}

/** ④ 确认视图：文件列表 + 当前文件 diff + scheme 差异 + 确认/返回；右侧 expand 由 dock 接管。 */
export function applyViewHtml(model, diffs, activeKey) {
  const m = model || { present: false, files: [] };
  const files = (Array.isArray(m.files) ? m.files : []).filter(Boolean);
  const key = activeKey || (files[0] && files[0].key) || '';
  const chosen = files.find((f) => f.key === key) || files[0] || null;
  const d = chosen ? ((diffs || {})[chosen.key] || null) : null;
  const rows = files.length ? files.map((f) => {
    const st = f.status === 'applied' ? chip(tr('已生效'), 'ok')
      : f.status === 'review' ? chip(tr('草稿待审'), 'warn') : chip(tr('仅留痕'), 'mute');
    return '<button type="button" class="chat-apply-file' + (chosen && f.key === chosen.key ? ' on' : '') +
      '" data-cc-apply-file="' + esc(f.key) + '"><span class="chat-apply-file-n">' + esc(trunc(f.path, 42)) + '</span>' +
      '<span class="chat-apply-file-s">' + st + (f.scheme ? chip('scheme', 'llm') : '') + '</span></button>';
  }).join('') : '<div class="small faint">' + esc(tr('本次会话没有文档修改记录——确认视图无文件可显示。')) + '</div>';
  const body = d
    ? (d.error ? '<div class="small faint">' + esc(d.error) + '</div>' : renderDiff(d.lines))
    : '<div class="small faint">' + esc(tr('这份文件没有可对比的草稿正文（未命中草稿面或读失败——不冒充差异）。')) + '</div>';
  const scheme = chosen && chosen.scheme && d && !d.error ? schemeDiffHtml(d) : '';
  return '<div class="chat-apply" data-cc-apply-view>' +
    '<div class="chat-apply-head"><span class="h-title">' + esc(tr('确认修改')) + '</span>' +
    '<span class="chat-apply-acts">' +
    '<button type="button" class="btn btn-primary sm" data-cc-apply-ok>' + esc(tr('确认')) + '</button>' +
    '<button type="button" class="btn btn-secondary sm" data-cc-apply-back>' + esc(tr('返回')) + '</button>' +
    '</span></div>' +
    '<div class="chat-apply-cols"><div class="chat-apply-files" data-cc-apply-files>' + rows + '</div>' +
    '<div class="chat-apply-main" data-cc-apply-main>' +
    (chosen ? '<div class="chat-apply-path mono">' + esc(chosen.path) +
      '<button type="button" class="btn btn-ghost sm" data-cc-apply-expand>' + esc(tr('在右侧展开完整文档')) + '</button></div>' : '') +
    body + scheme + '</div></div></div>';
}

/* ---------- 渲染（nodeHtml v5 权威=chat-views.js——import 已在文件头） ---------- */

/** 待达回声 → 渲染节点（无 seq——气泡恒显示，入账即摘）。 */
function pendingNodes() {
  return CHAT.pending.map((p) => ({ kind: 'user', seq: Number.MAX_SAFE_INTEGER, text: p.text, pending: true, requestId: p.requestId }));
}

/** 活体行（C-03）：running + currentTool → 「正在调用 X…（已 N 秒）」；queueDepth chip。 */
export function liveRowHtml(st) {
  if (!st || st.running !== true) return '';
  const tool = String(st.currentTool || '');
  let dur = '';
  if (tool && Number(st.currentToolSince) > 0) {
    const s = Math.max(0, Math.round((Date.now() - Number(st.currentToolSince)) / 1000));
    dur = '（' + esc(tr('已 {n} 秒').replace('{n}', String(s))) + '）';
  }
  const qd = Number(st.queueDepth) || 0;
  const sd = Number(st.steerDepth) || 0;
  const queue = qd ? ' <span class="chip acc tiny">' + esc(tr('排队 {n}').replace('{n}', String(qd))) + '</span>' : '';
  const steer = sd ? ' <span class="chip llm tiny">' + esc(tr('追加 {n}').replace('{n}', String(sd))) + '</span>' : '';
  const body = tool
    ? tr('正在调用') + ' <span class="chat-live-tool">' + esc(tool) + '</span>… ' + dur
    : tr('深度求索中…');
  return '<div class="chat-live"><span class="lamp pulse-ok"></span><span>' + body + '</span>' + queue + steer + '</div>';
}

/** 空态（issue #61）：居中品牌问候 + Fio 三问 chips（自我认知/价值主张/上手路径，
 *  data-cc-sample——点击填 composer 真实可发，由 agent 现答）；旧功能示例移入「更多示例」折叠不丢。 */
export function emptyStateHtml() {
  const q = (s) => '<button class="chat-sample" data-cc-sample>' + esc(tr(s)) + '</button>';
  return '<div class="chat-empty">' +
    '<div class="chat-empty-hi">' + esc(tr(FIO_HI)) + '</div>' +
    '<div class="chat-empty-sub">' + esc(tr(FIO_SUB)) + '</div>' +
    '<div class="chat-samples">' + FIO_QUESTIONS.map(q).join('') + '</div>' +
    '<details class="chat-more"><summary>' + esc(tr('更多示例')) + '</summary>' +
    '<div class="chat-samples">' + MORE_SAMPLES.map(q).join('') + '</div></details>' +
    '</div>';
}

function stateChipsHtml(st) {
  if (!st) return '';
  const running = st.running === true;
  const chips = [running ? chip(tr('运行中'), 'acc') : chip(tr('空闲'), 'mute')];
  const qd = Number(st.queueDepth) || 0;
  if (qd) chips.push(chip(tr('排队 {n}').replace('{n}', String(qd)), 'llm'));
  return chips.join(' ');
}

/** 会话行（C-06：未读点 + 相对时间 + today/earlier 分组；issue #67 ①③：LLM 名、uuid 不裸示、归档只读行）。 */
export function sessionRowHtml(s, cur, highwater) {
  const id = String(s.sessionId || '');
  const seen = Number(highwater instanceof Map ? highwater.get(id) : 0) || 0;
  const archived = isArchived(s);
  const unread = !s.blank && !archived && Number(s.updatedAt) > seen && id !== cur;
  const live = s.running === true;
  const dot = live ? ' live' : (unread ? ' unread' : '');
  const label = sessionLabel(s); // LLM 整理名；裸 uuid 已降级为「会话」兜底，绝不当面
  return '<div class="chat-sess' + (id === cur ? ' active' : '') + '" data-sess-pick="' + esc(id) + '"' +
    (archived ? ' data-archived="1"' : '') + ' role="link">' +
    '<span class="chat-dot' + dot + '"></span>' +
    '<div class="chat-sess-main">' +
    '<div class="chat-sess-id">' + esc(trunc(label, 26)) + '</div>' +
    '</div>' +
    '<div class="chat-sess-side">' +
    (archived ? chip(tr('已归档'), 'mute')
      : (live ? chip(tr('运行中'), 'ok') : (s.blank ? chip(tr('空白'), 'mute') : ''))) +
    (s.updatedAt ? '<span class="chat-sess-time">' + esc(relAge(Number(s.updatedAt)) || '') + '</span>' : '') +
    '</div></div>';
}

/** 会话清单（issue #67 ②：rootAgent 清单保留；历史默认收起进 details 两段式：列表行→只读详情）。
 * 进行中仍 today/earlier 分组；归档行汇总为折叠「历史会话（N）」，默认不展开。 */
export function sessionsHtml(items, cur, seenSeq) {
  const rows = (Array.isArray(items) ? items : []).filter((s) => s && s.sessionId);
  if (!rows.length) return '<div class="chat-sess-day">' + esc(tr('会话清单为空——点「新会话」由宿主建档。')) + '</div>';
  const active = rows.filter((s) => !isArchived(s));
  const archived = rows.filter(isArchived);
  const out = [];
  const today = active.filter((s) => dayGroupOf(s.updatedAt) === 'today');
  const earlier = active.filter((s) => dayGroupOf(s.updatedAt) !== 'today');
  if (today.length) {
    out.push('<div class="chat-sess-day">' + esc(tr('今天')) + '</div>');
    out.push(today.map((s) => sessionRowHtml(s, cur, seenSeq)).join(''));
  }
  if (earlier.length) {
    out.push('<div class="chat-sess-day">' + esc(tr('更早')) + '</div>');
    out.push(earlier.map((s) => sessionRowHtml(s, cur, seenSeq)).join(''));
  }
  if (archived.length) {
    out.push('<details class="chat-history"><summary>' +
      esc(tr('历史会话（{n}）').replace('{n}', String(archived.length))) + '</summary>' +
      archived.map((s) => sessionRowHtml(s, cur, seenSeq)).join('') + '</details>');
  }
  return out.join('');
}

/* ---------- 屏骨架 ---------- */

function composerHtmlInner(can, running) {
  const mode = running ? 'steer' : 'queue';
  return '<div class="chat-comp">' +
    '<textarea class="chat-text" data-cc-text rows="1" placeholder="' +
    esc(tr('提交需求／找文档／更新文档……')) + '"></textarea>' +
    '<button class="chat-send" data-cc-send data-mode="' + mode + '"' + (can ? '' : ' disabled') +
    ' title="' + esc(running ? tr('停止') : tr('发送')) + '">' +
    '<span class="chat-send-ico">' + (running ? '■' : '↑') + '</span></button>' +
    '</div>' +
    '<div class="cc-comp-tools"><label class="btn btn-ghost sm cc-img-btn" title="' + esc(tr('附加图片（≤8MB）')) + '">🖼 ' + esc(tr('图片')) +
    '<input type="file" accept="image/png,image/jpeg,image/gif,image/webp,image/svg+xml" data-cc-img hidden></label>' +
    '<span class="cc-img-previews" data-cc-img-previews></span></div>' +
    '<div class="chat-foot">' +
    esc(tr('Enter 发送 · Shift+Enter 换行')) +
    '</div>';
}

/* #68 ② dock 栏骨架（tab 条/正文两块；DOM 锚同 dsh agent 右栏多 tab 词族）。 */
function dockRailHtml() {
  return '<div class="chat-dock-head"><span class="chat-dock-title">' + esc(tr('资源')) + '</span>' +
    '<span class="chat-dock-head-note">' + esc(tr('点引用可开新标签')) + '</span></div>' +
    '<div data-cc-dock-tabs></div>' +
    '<div class="chat-dock-body" data-cc-dock-body></div>';
}

function screenShell(can, readOnly, editTarget) {
  const edit = !!editTarget;
  return '<div class="chat-screen">' +
    '<div class="chat-top">' +
    '<div class="chat-top-title"><h1 class="chat-h1">' + esc(tr('会话')) + '</h1>' +
    '<div class="dh-sub">' + esc(tr('和 Fio 对话：你说的每一句都有真实记录')) + '</div>' +
    '<div class="chat-meta" data-cc-meta></div></div>' +
    '<div class="chat-top-actions">' +
    '<button class="btn btn-chip sm" data-cc-side-toggle title="' + esc(tr('会话清单开合（具体会话深链默认收起）')) + '">' + esc(tr('会话列表')) + '</button>' +
    '<button class="btn btn-chip sm" data-cc-provider title="' + esc(tr('配置 OpenAIProvider（api-key 引用 / base 地址 / 模型分级）')) + '">Provider</button>' +
    '<span data-cc-state></span>' +
    '<button class="btn btn-chip sm" data-cc-new>' + esc(tr('新会话')) + '</button>' +
    '</div></div>' +
    (can ? '' : '<div class="card"><div class="card-b"><div class="small faint">' +
      esc(tr('对话功能尚未就绪——暂时无法显示转录或发送消息。')) + '</div></div></div>') +
    '<div data-sess-backlinks-slot class="chat-backlinks"></div>' +
    '<div class="chat-main' + (edit ? ' w4chat-edit' : '') + '" data-cc-main>' +
    '<aside class="chat-side">' +
    '<div class="chat-side-head">' + esc(tr('会话')) +
    '<span class="chat-side-new"></span></div>' +
    '<div class="chat-sess-list" data-cc-sessions><div class="chat-sess-day">' + esc(tr('会话现读中…')) + '</div></div>' +
    '</aside>' +
    '<div class="chat-stream-wrap" data-cc-streamwrap>' +
    '<div class="chat-stage-slot" data-cc-stage-slot>' +
    '<div class="chat-stage-tabs"><div class="small faint">' + esc(tr('Agent 流程现读中…')) + '</div></div></div>' +
    '<div class="chat-stream-area">' +
    '<div class="chat-stream" data-cc-tr><div class="chat-sess-day">' + esc(tr('转录现读中…')) + '</div></div>' +
    '<button class="chat-jump" data-cc-jump hidden>↓ <span data-cc-jump-n></span></button>' +
    '</div>' +
    /* #63: 引用条+composer+note 与转录列同轴，沉底于 stream-wrap 列内；#64/#67: 归档只读。 */
    '<div class="chat-dock">' +
    '<div class="chat-refs-slot" data-cc-refs></div>' +
    (readOnly ? '<div class="chat-archived" data-cc-archived>' +
      esc(tr('已归档（只读）——转录与产物可查，不可续聊')) + '</div>' : '') +
    composerHtmlInner(can && !readOnly, false) +
    '<div class="chat-note" data-cc-note></div>' +
    '</div></div>' +
    /* ③ 文档编辑三栏中列（默认隐藏；有真编辑目标才显示）。 */
    '<section class="chat-docbody" data-cc-docbody hidden>' +
    '<div class="chat-docbody-head"><span class="h-title">' + esc(tr('文档正文')) + '</span>' +
    '<span class="mono small faint" data-cc-docbody-name>' + esc(editTarget ? editTarget.label : '') + '</span></div>' +
    '<div class="chat-docbody-box" data-cc-docbody-box><div class="small faint">' + esc(tr('文档现读中…')) + '</div></div>' +
    '</section>' +
    /* ② 资源 tab 组：普通会话在右栏；编辑会话由样式移到最左（文档|会话并排）。 */
    '<aside class="chat-right chat-dockrail" data-cc-right data-sidebar-right-tab data-dockkit-tab>' +
    dockRailHtml() + '<div data-provider-drawer></div></aside>' +
    /* ④ 确认视图：文档列+会话列由 .w4chat-view-apply 收起，本列接管中间。 */
    '<section class="w4chat-apply-slot" data-cc-apply-slot hidden></section>' +
    '</div></div>';
}

/* ---------- 数据面 ---------- */

function streamEl(el) { return el.querySelector('[data-cc-tr]'); }

/** 引用条重绘（B2）：模型=最近节点抽取 + ContextPack chunks 同源（B4）。 */
function paintRefs(el) {
  CHAT.refs = { ...extractRefs(CHAT.lastNodes), chunks: CHAT.refsChunks };
  if (CHAT.paintRefs) CHAT.paintRefs(CHAT.refs);
  // issue #64：阶段产物 chip 与引用条同源（转录文档对象）——注入右栏 Agent 流程卡
  setStageSources({ artifacts: CHAT.refs.docs });
  try { repaintSessionStages(el || CHAT.el); } catch { /* 右栏缺席不阻塞主链路 */ }
  // #68 ① 中间阶段 tab 与 ② 资源 tab 与引用同源重绘
  try { paintStageTabs(el || CHAT.el); paintDock(el || CHAT.el); } catch { /* 面缺席不阻塞 */ }
}

/** ContextPack chunks 懒拉（#37：面板/引用条与 ctx37 真实装配包同源；面缺席=空组不冒充）。 */
async function refreshCtxChunks(el) {
  const cc = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null;
  if (!cc || !cc.api || typeof cc.api.sessionContext !== 'function' || !CHAT.sessionId) {
    CHAT.refsChunks = [];
    CHAT.ctxAssembly = null;
    setStageSources({ chunks: [] });
    paintRefs(el);
    return;
  }
  try {
    const r = await cc.api.sessionContext(CHAT.sessionId);
    const d = (r && (r.ok || r.status === 200) && r.data && typeof r.data === 'object') ? r.data : {};
    const pack = (d.pack && typeof d.pack === 'object') ? d.pack : {};
    CHAT.refsChunks = (Array.isArray(pack.chunks) ? pack.chunks : [])
      .map((c) => ({
        kind: String((c && c.kind) || ''), scope: String((c && c.scope) || 'global'), name: String((c && c.name) || ''),
        score: Number((c && c.score) || 0), why: String((c && c.why) || ''),
        ref: String((c && c.ref) || ''), hash: String((c && c.hash) || ''),
      }))
      .filter((c) => c.name);
    // 真装配包才记元信息（degraded 降级包不冒充第一段交付）。
    CHAT.ctxAssembly = pack.degraded === false ? {
      revision: Number(pack.revision) || 0,
      prefixRevision: Number(pack.prefixRevision) || 0,
      degraded: false,
      shardsHit: Array.isArray(pack.shardsHit) ? pack.shardsHit : [],
      deltaSearched: Array.isArray(pack.deltaSearched) ? pack.deltaSearched : [],
      source: (d.assembly && d.assembly.source) || '',
    } : null;
  } catch {
    CHAT.refsChunks = []; // 面缺席=诚实空组
    CHAT.ctxAssembly = null;
  }
  // issue #64：第一段展开 chunks 清单与引用条同源（#37 真实装配包现读）
  setStageSources({ chunks: CHAT.refsChunks });
  paintRefs(el);
}

/** 贴底判别（C-04 滚动锚）：距底 <48px=贴底。 */
function nearBottom(box) {
  return box.scrollHeight - box.scrollTop - box.clientHeight < 48;
}

function followBottom(box) { box.scrollTop = box.scrollHeight; }

/** 增量渲染（C-04）：只 append seq>lastSeq 新节点 + 滚动锚（贴底才跟随）。
 * 返回 {appended, jumpVisible}——测试锚与浮标词形共用。 */
export function applyIncremental(el, nodes) {
  const box = streamEl(el);
  if (!box) return { appended: 0, jumpVisible: false };
  // 列容器（居中 800px 列——活体行/浮标同列）
  let col = box.querySelector('[data-cc-col]');
  if (!col) {
    box.innerHTML = '<div class="chat-col" data-cc-col></div>';
    col = box.querySelector('[data-cc-col]');
  }
  const wasBottom = nearBottom(box);
  const fresh = nextBatch(nodes, CHAT.painted, CHAT.lastSeq === 0);
  if (CHAT.lastSeq === 0 && !CHAT.painted.size) {
    col.innerHTML = ''; // 首绘清骨架
  }
  for (const n of fresh) {
    CHAT.painted.add(nodeKey(n));
    if (Number(n.seq) && Number(n.seq) !== Number.MAX_SAFE_INTEGER && Number(n.seq) > CHAT.lastSeq) CHAT.lastSeq = Number(n.seq);
    col.insertAdjacentHTML('beforeend', nodeHtml(n, null));
  }
  classifyMentions(col); // B3 联动：内联 code 路径词形 → 可点提及 chip
  paintRefs(el); // B2 引用条随转录刷新
  // 待达回声区（无 seq——按 requestId 键渲染在尾）
  const pendBox = box.querySelector('[data-cc-pend]');
  const pendHtml = pendingNodes().map((n) => nodeHtml(n, null)).join('');
  if (pendHtml) {
    if (!pendBox) {
      col.insertAdjacentHTML('beforeend', '<div data-cc-pend>' + pendHtml + '</div>');
    } else {
      pendBox.innerHTML = pendHtml;
    }
  } else if (pendBox) {
    pendBox.remove();
  }
  // 空态（零节点且零回声）
  const empty = box.querySelector('[data-cc-empty]');
  const isEmpty = !nodes.length && !CHAT.pending.length;
  if (isEmpty && !empty) col.insertAdjacentHTML('afterbegin', emptyStateHtml());
  else if (!isEmpty && empty) empty.remove();
  // 滚动锚：贴底跟随；上翻=浮标计数
  const jump = el.querySelector('[data-cc-jump]');
  if (wasBottom) {
    followBottom(box);
    if (jump) { jump.hidden = true; }
    return { appended: fresh.length, jumpVisible: false };
  }
  if (jump && fresh.length) {
    jump.hidden = false;
    const n = jump.querySelector('[data-cc-jump-n]');
    const prev = Number(n && n.textContent) || 0;
    if (n) n.textContent = String(prev + fresh.length);
  }
  return { appended: fresh.length, jumpVisible: !!(jump && !jump.hidden) };
}

/** 详情元数据 + 生命周期两态注水（issue #67 ①③）：uuid 仅在此处现（带复制锚）；
 * 当前会话若在册且终态 → composer 切只读禁用态。清单读失败=保持现状，不冒充归档。 */
function applySessionLife(el, items) {
  const list = Array.isArray(items) ? items : [];
  const cur = list.find((s) => String(s && s.sessionId) === CHAT.sessionId) || null;
  const meta = el.querySelector('[data-cc-meta]');
  if (meta) meta.innerHTML = sessionMetaHtml(cur);
  setReadOnly(el, isArchived(cur));
}

/** setReadOnly：只读态 composer 禁用 + 「已归档」注记；进行中恢复发送。Meta+复制锚在详情顶栏。 */
function setReadOnly(el, on) {
  CHAT.readOnly = !!on;
  const ta = el.querySelector('[data-cc-text]');
  const btn = el.querySelector('[data-cc-send]');
  const note = el.querySelector('[data-cc-note]');
  const banner = el.querySelector('[data-cc-archived]');
  if (ta) {
    ta.readOnly = !!on;
    ta.placeholder = on ? tr('已归档会话不可发消息') : tr('提交需求／找文档／更新文档……');
  }
  if (btn) {
    btn.disabled = !!on;
    btn.title = on ? tr('已归档（只读）') : (btn.dataset.mode === 'steer' ? tr('停止') : tr('发送'));
  }
  if (banner) banner.hidden = !on;
  paintState(el);
  if (note && on && !note.textContent) note.textContent = tr('已归档（只读）——转录与产物可查，不可续聊');
  if (note && !on && note.textContent === tr('已归档（只读）——转录与产物可查，不可续聊')) note.textContent = '';
}

async function refreshSessions(el, f) {
  const box = el.querySelector('[data-cc-sessions]');
  if (!box) return;
  const r = await f.sessions();
  if (r.status === 200) {
    const items = r.data && r.data.items;
    box.innerHTML = sessionsHtml(items, CHAT.sessionId, CHAT.seenSeq);
    applySessionLife(el, items);
  } else {
    box.innerHTML = '<div class="chat-sess-day">' + esc(tr('会话清单暂不可读（') + String(r.status) + tr('）——不冒充空。')) + '</div>';
  }
  box.querySelectorAll('[data-sess-pick]').forEach((row) => {
    row.addEventListener('click', () => {
      pickSession(el, f, String(row.getAttribute('data-sess-pick') || ''), row.getAttribute('data-archived') === '1');
    });
  });
}

function pickSession(el, f, id, archived) {
  if (!id || id === CHAT.sessionId) return;
  CHAT.sessionId = id;
  CHAT.readOnly = archived === true; // 先按点击行词形切态；refreshSessions 清单到账后权威复核
  CHAT.lastSeq = 0;
  CHAT.painted = new Set();
  CHAT.lastNodes = [];
  CHAT.refsChunks = [];
  CHAT.state = null;
  // #68：换会话=资源 tab 与确认视图归零（不把上一场的引用带进新会话）
  CHAT.dockTabs = []; CHAT.dockActive = ''; CHAT.stageTab = 1; CHAT.stageWritebacks = [];
  CHAT.apply = null; CHAT.applySeq = 0; setChatView(el, 'chat');
  setReadOnly(el, CHAT.readOnly);
  ensureDock(el, true);
  refreshSessions(el, f);
  refreshTranscript(el, f);
  ensureCtxBar(el, id);
  refreshCtxChunks(el); // B4 chunks 同源懒拉
  void refreshStageTabs(el, (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null);
}

/** 状态面（顶条 chips + 活体行 + composer 词形随态换 C-01/C-03）。 */
function paintState(el) {
  const slot = el.querySelector('[data-cc-state]');
  if (slot) slot.innerHTML = stateChipsHtml(CHAT.state);
  const live = el.querySelector('[data-cc-live]');
  const st = CHAT.state;
  if (st && st.running === true) {
    const html = liveRowHtml(st);
    if (live) { live.innerHTML = html; }
    else {
      const box = streamEl(el);
      if (box) {
        const col = box.querySelector('[data-cc-col]');
        (col || box).insertAdjacentHTML('afterbegin', '<div data-cc-live>' + html + '</div>');
      }
    }
  } else if (live) {
    live.remove();
  }
  // composer 按钮随态换（发送↔停止——焦点保真：只动按钮；placeholder 恒一，注入机制静默）
  const btn = el.querySelector('[data-cc-send]');
  const running = !!(st && st.running === true);
  if (btn && running !== (btn.dataset.mode === 'steer')) {
    btn.dataset.mode = running ? 'steer' : 'queue';
    btn.title = running ? tr('停止') : tr('发送');
    const ico = btn.querySelector('.chat-send-ico');
    if (ico) ico.textContent = running ? '■' : '↑';
    btn.classList.toggle('stop', running);
  }
  // issue #67 ③：只读态覆盖发送按钮（禁用 + 已归档注记），进行中保持原词形。
  if (btn && CHAT.readOnly) { btn.disabled = true; btn.title = tr('已归档（只读）'); }
}

async function refreshState(el, f) {
  if (!CHAT.sessionId) { CHAT.state = null; paintState(el); return; }
  const r = await f.state(CHAT.sessionId);
  if (r.status !== 200 || !r.data || typeof r.data !== 'object') { return; }
  CHAT.state = r.data;
  // 归档态双源：清单终态行（applySessionLife）之外，state 面显式终态亦切只读
  // （只置真不置假——清单已在册的归档态不被 state 面缺失覆盖）。
  if (isArchived(r.data)) setReadOnly(el, true);
  try {
    window.__CC_CHAT_STATE__ = CHAT.state; // session-stages 三段进度消费面
    repaintSessionStages(el);
    paintStageTabs(el); // #68 ①：running 变化即点亮/熄灭阶段 tab
    if (CHAT.sessionId) void mountDocEdits(el, null, CHAT.sessionId); // 新留痕随转录刷新现读
  } catch { /* 右栏缺席不阻塞主链路 */ }
  paintState(el);
}

async function refreshTranscript(el, f) {
  const box = streamEl(el);
  if (!box) return;
  if (!CHAT.sessionId) {
    box.innerHTML = '<div class="chat-col" data-cc-col>' + emptyStateHtml() + '</div>';
    return;
  }
  const r = await f.transcript(CHAT.sessionId, 80);
  if (r.status !== 200) {
    box.innerHTML = '<div class="chat-col" data-cc-col><div class="chat-empty"><div class="chat-empty-sub">' +
      esc(tr('转录暂不可读（') + String(r.status) + (r.data && r.data.error ? ' · ' + String(r.data.error) : '') + tr('）——不冒充空。')) +
      '</div></div></div>';
    CHAT.lastSeq = 0; CHAT.painted = new Set();
    return;
  }
  const events = (r.data && Array.isArray(r.data.events)) ? r.data.events : [];
  // C-05 销账：requestId 主匹配 + 同文兜底（重发同文不错销）
  if (CHAT.pending.length) {
    const byReq = new Set(events.map((e) => String((e && e.data && e.data.requestId) || '')));
    const texts = new Set(events.filter((e) => e && e.type === 'user/message').map((e) => String(((e.data && e.data.content) || []).filter((b) => b && b.type === 'text').map((b) => b.text).join('\n'))));
    CHAT.pending = CHAT.pending.filter((p) => !(p.requestId && byReq.has(p.requestId)) && !texts.has(p.text));
  }
  const nodes = mapTranscript(events);
  CHAT.lastNodes = nodes; // B1 引用抽取源随转录更新
  // #68 ④：真记录里出现「确认修改」才切确认视图（按 seq 销账，轮询不重入）
  if (detectApplyIntent(nodes)) void openApplyView(el, CHAT.ctx, null);
  // 未读 highwater：清单侧已见尾 seq（当前会话实时更新）
  const lastEvSeq = events.reduce((m, e) => Math.max(m, Number(e && e.seq) || 0), 0);
  if (lastEvSeq) CHAT.seenSeq.set(CHAT.sessionId, Math.max(CHAT.seenSeq.get(CHAT.sessionId) || 0, lastEvSeq));
  applyIncremental(el, nodes);
  refreshState(el, f);
}

/* ---------- 会话文档修改清单（issue #35；纯函数零 DOM 直测） ---------- */

/** GET /v1/sessions/{sessionId}/doc-edits 载荷 → 视图模型（面缺席=present=false，不冒充空清单）。 */
export function normalizeDocEdits(data, sessionId) {
  const d = data && typeof data === 'object' ? data : {};
  const rows = Array.isArray(d.items) ? d.items : [];
  return {
    present: Array.isArray(d.items),
    sessionId: String(d.sessionId || sessionId || ''),
    count: Number(d.count) || 0,
    items: rows.slice(0, 20).map((r) => {
      const x = r && typeof r === 'object' ? r : {};
      const draft = x.draft && typeof x.draft === 'object' ? x.draft : null;
      return {
        ts: String(x.ts || ''), eventId: String(x.eventId || ''),
        repo: String(x.repo || ''), path: String(x.path || ''),
        action: String(x.action || ''),
        delta: String(Number(x.oldLines) || 0) + '→' + String(Number(x.newLines) || 0),
        status: String(x.status || 'untracked'),
        summary: String(x.summary || ''),
        draftPresent: !!(draft && draft.present),
        appliedAt: String(x.appliedAt || ''),
      };
    }),
  };
}

/** 清单卡渲染（用户视角：改了哪些文件 + 行数变化 + 何时 + 审批/生效状态）。 */
export function docEditsHtml(m) {
  const model = m && typeof m === 'object' ? m : { present: false, items: [] };
  const head = '<div class="card-h"><span class="h-title">' + esc(tr('文档修改')) + '</span>' +
    '<span class="h-right">' + (model.present ? chip(String(model.count || 0), 'mute') : chip(tr('面缺席'), 'warn')) + '</span></div>';
  const review = model.present ? model.items.filter((x) => x.status === 'review').length : 0;
  const banner = review
    ? '<div class="small esc" style="margin-bottom:6px">' + esc(tr('工作树有改动未回填：') + review + tr(' 份草稿待审——批准并 Apply 后才生效。')) + '</div>'
    : '';
  const body = !model.present
    ? '<div class="small faint">' + esc(tr('文档修改暂不可读（恢复后重进即现读）。')) + '</div>'
    : !model.items.length
      ? '<div class="small faint">' + esc(tr('无文档修改记录。')) + '</div>'
      : model.items.map((it) => {
        const go = it.repo ? '#/designdoc/' + encodeURIComponent(it.repo) + '/' + it.path.split('/').map(encodeURIComponent).join('/') : '';
        const name = go
          ? '<span class="lk mono" data-go="' + esc(go) + '">' + esc(trunc(it.path, 56)) + '</span>'
          : '<b class="mono">' + esc(trunc(it.path, 56)) + '</b>';
        const st = it.status === 'applied' ? chip(tr('已生效'), 'ok')
          : it.status === 'review' ? chip(tr('草稿待审'), 'warn')
            : chip(tr('仅留痕'), 'mute');
        const when = it.ts ? esc(relAge(it.ts) || it.ts.slice(0, 19).replace('T', ' ')) : '';
        const note = esc(tr('行数 ') + it.delta + (it.summary ? ' · ' + trunc(it.summary, 72) : ''));
        return '<div class="mini-row"' + (go ? ' data-go="' + esc(go) + '"' : '') + '><div class="mr-main"><div>' +
          name + ' ' + st + '</div><div class="mr-sub small">' + when + (when ? ' · ' : '') + note + '</div></div></div>';
      }).join('');
  return head + '<div class="card-b">' + banner + body + '</div>';
}

/** 会话详情页右栏「文档修改」卡（数据面=GET /v1/sessions/{id}/doc-edits；读失败显式降级）。 */
export async function mountDocEdits(el, ctx, sessionId) {
  const box = el && el.querySelector ? el.querySelector('[data-doc-edits-panel]') : null;
  if (!box || !sessionId) return;
  box.hidden = false;
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const api = typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__ ? window.__CC_CONSOLE_CTX__.api : (ctx && ctx.api);
  if (!api || typeof api.request !== 'function') {
    box.innerHTML = '<div class="card" data-doc-edits-card>' + docEditsHtml({ present: false, count: 0, items: [] }) + '</div>';
    return;
  }
  let r;
  try { r = await api.request('v1/sessions/' + encodeURIComponent(sessionId) + '/doc-edits'); }
  catch { r = { ok: false, status: 0 }; }
  if ((typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
  if (!r || !r.ok) {
    box.innerHTML = '<div class="card" data-doc-edits-card>' + docEditsHtml({ present: false, count: 0, items: [] }) + '</div>';
    return;
  }
  box.innerHTML = '<div class="card" data-doc-edits-card>' + docEditsHtml(normalizeDocEdits(r.data, sessionId)) + '</div>';
}

/* 右栏装配（2026-11-27 用户裁决：右边可以看到完整缓存后的上下文——sessionctx 面板 +
 * 三段卡 + Provider 抽屉常驻右栏，不再折叠在 composer 上方）。 */
function ensureCtxBar(el, sessionId) {
  const rail = el.querySelector('[data-cc-right]');
  if (!rail) return;
  const ctx = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null;
  if (sessionId) {
    mountSessionCtx(el, ctx, sessionId); // [data-ctx-panel] 现于右栏（sessionctx.js 同一挂载契约）
    void mountDocEdits(el, ctx, sessionId); // 会话文档修改清单（issue #35）
  }
  setStageSources({ chunks: CHAT.refsChunks, artifacts: CHAT.refs.docs });
  mountSessionStages(el, ctx);
  const provBtn = el.querySelector('[data-cc-provider]');
  if (provBtn && !provBtn.dataset.wired) {
    provBtn.dataset.wired = '1';
    provBtn.addEventListener('click', () => {
      const c = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null;
      if (c) openProviderDrawer(el, c, 'openai-default');
    });
  }
}

/* ========== #68 挂载与交互（浏览器侧；事件委托常驻，innerHTML 重绘不丢接线） ========== */

/** ④ 用户明确说「确认修改」→ 切确认视图（按 seq 销账，轮询不重复触发）。 */
export function detectApplyIntent(nodes) {
  for (const n of (Array.isArray(nodes) ? nodes : [])) {
    if (!n || n.kind !== 'user' || typeof n.text !== 'string') continue;
    const words = ['确认修改', tr('确认修改')];
    if (!words.some((w) => n.text.includes(w))) continue;
    const seq = Number(n.seq) || 0;
    if (seq > CHAT.applySeq) { CHAT.applySeq = seq; return true; }
  }
  return false;
}

function paintStageTabs(el) {
  const slot = el && el.querySelector ? el.querySelector('[data-cc-stage-slot]') : null;
  if (!slot) return;
  slot.innerHTML = stageTabsHtml(stageTabModel({
    ctxReady: CHAT.ctxAssembly != null || CHAT.refsChunks.length > 0,
    running: !!(CHAT.state && CHAT.state.running === true),
    writebacks: CHAT.stageWritebacks,
    chunks: CHAT.refsChunks,
    artifacts: CHAT.refs.docs,
  }), CHAT.stageTab);
}

/** ① 回整账现读（缺席=空账；不把读失败当空）。 */
async function refreshStageTabs(el, ctx) {
  const api = (ctx && ctx.api) || null;
  if (api && typeof api.sessionWritebacks === 'function') {
    try {
      const r = await api.sessionWritebacks(5);
      if (r && r.ok && r.data && Array.isArray(r.data.items)) CHAT.stageWritebacks = r.data.items;
    } catch { /* 读失败保留上一拍，不冒充空账 */ }
  }
  paintStageTabs(el);
}

function paintDock(el) {
  const strip = el && el.querySelector ? el.querySelector('[data-cc-dock-tabs]') : null;
  const body = el && el.querySelector ? el.querySelector('[data-cc-dock-body]') : null;
  if (!strip || !body) return;
  if (CHAT.dockTabs.length && !CHAT.dockTabs.some((x) => x.key === CHAT.dockActive)) {
    CHAT.dockActive = CHAT.dockTabs[0].key;
  }
  strip.innerHTML = dockTabsHtml(CHAT.dockTabs, CHAT.dockActive);
  const active = CHAT.dockTabs.find((x) => x.key === CHAT.dockActive) || null;
  body.innerHTML = dockBodyHtml(active, CHAT.refs);
}

function ensureDock(el, reset) {
  if (reset) { CHAT.dockTabs = []; CHAT.dockActive = ''; }
  if (!CHAT.dockTabs.length) {
    CHAT.dockTabs = [{ key: RESOURCE_TAB_KEY, label: tr('相关资源'), ref: null, html: '', error: '' }];
    CHAT.dockActive = RESOURCE_TAB_KEY;
  }
  paintDock(el);
}

/** ② 引用 → 新 tab（同 ref 复用旧 tab 并激活；html 可选=直接注入已现读正文）。 */
function openDockRef(el, ctx, ref, html) {
  const key = dockKeyOf(ref);
  if (!key || key === 'file:' || key.endsWith('Doc/global/')) return;
  let tab = CHAT.dockTabs.find((x) => x.key === key);
  if (!tab) {
    tab = { key, label: dockLabelOf(ref), ref: { ...ref }, html: html || '', error: '' };
    CHAT.dockTabs.push(tab);
  } else if (html) tab.html = html;
  CHAT.dockActive = key;
  paintDock(el);
  if (!tab.html && !tab.error) void loadDockTab(el, ctx, tab);
}

function dockDocHtml(content, ref) {
  const s = String(content == null ? '' : content);
  if (!s.trim()) return '<div class="chat-dock-empty">' + esc(tr('本文档暂无正文。')) + '</div>';
  const r = ref || {};
  const meta = frontMetaOf(s, r.kind, r.scope, r.name);
  const go = r.type === 'file' || !r.name ? '' : objRoute(r.kind || 'Doc', r.scope || 'global', r.name);
  return '<div class="chat-dock-doc">' +
    (go ? '<div class="stage-doc-head"><button type="button" class="chip mute tiny click" data-go="' + esc(go) + '">' +
      esc(tr('在对象工作台打开')) + '</button></div>' : '') +
    metaHeaderHtml(meta, {}) +
    '<div class="chat-md" data-cc-dock-md>' + renderMarkdown(splitFrontmatter(s).body) + '</div>' +
    rawDisclosure(tr('原文'), s) + '</div>';
}

async function loadDockTab(el, ctx, tab) {
  const api = (ctx && ctx.api) || null;
  if (!api) { tab.error = tr('对象读取面未注入——文档正文不可读（不冒充）。'); paintDock(el); return; }
  if (tab.loading) return;
  tab.loading = true;
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  try {
    const r = tab.ref;
    let response = null;
    if (r.type === 'file' || r.path) {
      const tree = typeof api.designDocs === 'function' ? await api.designDocs() : null;
      const docs = tree && Array.isArray(tree.data && tree.data.docs) ? tree.data.docs
        : (tree && Array.isArray(tree.docs) ? tree.docs : []);
      const p = String(r.path || '');
      const hit = docs.find((d) => d && d.path === p) ||
        docs.find((d) => d && d.path && (d.path.endsWith('/' + p) || p.endsWith('/' + d.path)));
      if (!hit) { tab.error = tr('未在文档库命中——来源见对话原文（不冒充命中）。'); return; }
      response = await api.designDoc(hit.repo, hit.path);
    } else {
      response = await api.object(r.kind || 'Doc', r.scope || 'global', r.name);
    }
    if ((typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    const ok = response && (response.ok || response.status === 200);
    const content = ok && response.data && response.data.content != null ? String(response.data.content) : '';
    tab.html = ok ? dockDocHtml(content, r) : tr('文档直读失败（') + String((response && (response.error || response.status)) || tr('网络')) + tr('）');
    if (!ok) tab.error = tab.html;
  } catch (e) {
    tab.error = tr('文档现读失败（') + String((e && e.message) || e) + tr('）');
  } finally {
    tab.loading = false;
    paintDock(el);
  }
}

/** ③ 编辑会话文档正文现读（宿主直接给正文优先；否则对象面/设计仓现读）。 */
async function loadEditDoc(el, ctx, target) {
  const box = el && el.querySelector ? el.querySelector('[data-cc-docbody-box]') : null;
  if (!box || !target) return;
  const name = el.querySelector('[data-cc-docbody-name]');
  if (name) name.textContent = target.label;
  if (target.content) { box.innerHTML = editDocBodyHtml(target.content, target); return; }
  const api = (ctx && ctx.api) || null;
  if (!api) { box.innerHTML = editDocBodyHtml('', target); return; }
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  try {
    const r = target.repo ? await api.designDoc(target.repo, target.path)
      : await api.object(target.kind, target.scope, target.name);
    if ((typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    const ok = r && (r.ok || r.status === 200);
    box.innerHTML = editDocBodyHtml(ok && r.data && r.data.content != null ? String(r.data.content) : '', target);
  } catch {
    box.innerHTML = editDocBodyHtml('', target);
  }
}

/* ---------- ④ 确认视图数据面 ---------- */

function setChatView(el, view) {
  CHAT.view = view === 'apply' ? 'apply' : 'chat';
  const main = el && el.querySelector ? el.querySelector('[data-cc-main]') : null;
  const slot = el && el.querySelector ? el.querySelector('[data-cc-apply-slot]') : null;
  if (main) main.classList.toggle('w4chat-view-apply', CHAT.view === 'apply');
  if (slot) slot.hidden = CHAT.view !== 'apply';
}

async function fileDiffOf(api, f) {
  const out = { old: '', next: '', lines: [], schemeLines: [], head: null, error: '' };
  if (!api || typeof api.designDoc !== 'function' || typeof api.draft !== 'function') {
    out.error = tr('文档读取面未注入——差异不可读（不冒充）。');
    return out;
  }
  try {
    const [head, draft] = await Promise.all([
      api.designDoc(f.repo, f.path),
      api.draft('DesignDoc', f.path, f.repo),
    ]);
    if (!head || (!head.ok && head.status !== 200)) {
      out.error = tr('HEAD 正文暂不可读（') + String((head && (head.error || head.status)) || tr('网络')) + tr('）——不冒充无差异。');
      return out;
    }
    if (!draft || (!draft.ok && draft.status !== 200)) {
      out.error = tr('草稿面暂不可读（') + String((draft && (draft.error || draft.status)) || tr('网络')) + tr('）——不冒充无差异。');
      return out;
    }
    out.head = head.data || null;
    out.old = head.data && head.data.content != null ? String(head.data.content) : '';
    out.next = draft.data && draft.data.content != null ? String(draft.data.content) : '';
    out.lines = diffLines(out.old, out.next);
    out.schemeLines = f.scheme ? diffLines(out.old, out.next) : [];
    return out;
  } catch (e) {
    out.error = tr('差异现读失败（') + String((e && e.message) || e) + tr('）');
    return out;
  }
}

function paintApply(el) {
  const slot = el && el.querySelector ? el.querySelector('[data-cc-apply-slot]') : null;
  const a = CHAT.apply;
  if (!slot || !a) return;
  const diffs = {};
  Object.keys(a.diffs || {}).forEach((k) => {
    const d = a.diffs[k];
    const next = { ...d };
    if (d.schemeLines) {
      next.schemeLines = diffLines(d.old, applySchemeValues(d.next, (a.edits || {})[k] || {}));
    }
    diffs[k] = next;
  });
  slot.innerHTML = applyViewHtml(a.model, diffs, a.activeKey);
}

async function openApplyView(el, ctx, payload) {
  setChatView(el, 'apply');
  const slot = el && el.querySelector ? el.querySelector('[data-cc-apply-slot]') : null;
  if (!slot) return;
  slot.innerHTML = '<div class="small faint">' + esc(tr('修改清单现读中…')) + '</div>';
  const api = (ctx && ctx.api) || null;
  let data = payload || null;
  if (!data && api && CHAT.sessionId) {
    try {
      const r = await api.request('v1/sessions/' + encodeURIComponent(CHAT.sessionId) + '/doc-edits');
      if (r && r.ok) data = r.data;
    } catch { /* 读失败=面缺席词形，不冒充空清单 */ }
  }
  const model = applyModelOf(data, CHAT.sessionId);
  CHAT.apply = { model, diffs: {}, activeKey: model.files[0] ? model.files[0].key : '', edits: {} };
  paintApply(el);
  const wanted = model.files.filter((f) => f.draftPresent && f.repo && f.path);
  await Promise.all(wanted.map(async (f) => {
    const d = await fileDiffOf(api, f);
    if (!CHAT.apply || el !== CHAT.el) return;
    CHAT.apply.diffs[f.key] = d;
    paintApply(el);
  }));
}

function openSchemeModal(el) {
  const a = CHAT.apply;
  if (!a) return;
  const f = a.model.files.find((x) => x.key === a.activeKey) || a.model.files[0];
  const d = f && a.diffs[f.key];
  if (!f || !d || d.error) return;
  const edits = a.edits[f.key] || (a.edits[f.key] = {});
  const fields = schemeFieldsOf(d.next).map((x) => ({ ...x, value: edits[x.key] != null ? edits[x.key] : x.value }));
  const node = document.createElement('div');
  node.className = 'chat-scheme-form';
  node.innerHTML = (fields.length ? fields.map((x) =>
    '<label class="chat-scheme-field"><span>' + esc(x.key) + '</span>' +
    '<input class="inp" data-cc-scheme-field="' + esc(x.key) + '" value="' + esc(x.value) + '"></label>').join('')
    : '<div class="small faint">' + esc(tr('正文没有可手调的标量字段。')) + '</div>') +
    '<div class="chat-scheme-acts"><button type="button" class="btn btn-primary sm" data-cc-scheme-save>' +
    esc(tr('保存并重算差异')) + '</button></div>';
  const holder = document.createElement('div');
  htmlModal({ title: tr('手调 scheme 值'), wide: true, node, holder });
  const save = node.querySelector('[data-cc-scheme-save]');
  if (save) save.addEventListener('click', () => {
    node.querySelectorAll('[data-cc-scheme-field]').forEach((inp) => {
      edits[inp.getAttribute('data-cc-scheme-field') || ''] = inp.value;
    });
    paintApply(el);
    const modal = node.closest('.chat-modal');
    const x = modal && modal.querySelector('[data-cc-modal-x]');
    if (x) x.click();
  });
}

async function confirmApply(el, ctx) {
  const a = CHAT.apply;
  const api = (ctx && ctx.api) || null;
  if (!a || !api || typeof api.request !== 'function') {
    toast(esc(tr('写入面未注入——确认无法保存。')), 'error');
    return;
  }
  const files = a.model.files.filter((f) => {
    const d = a.diffs[f.key];
    return d && !d.error && d.next;
  });
  if (!files.length) { toast(esc(tr('没有可确认的草稿正文——未发起保存。')), 'error'); return; }
  const failed = [];
  let ok = 0;
  for (const f of files) {
    const d = a.diffs[f.key];
    try {
      const r = await api.request('v1/design-docs/apply', {
        method: 'POST',
        body: {
          repo: f.repo, path: f.path,
          baseSha: d.head && d.head.sha != null ? String(d.head.sha) : '',
          content: applySchemeValues(d.next, (a.edits || {})[f.key] || {}),
          fieldManager: 'console:chat', reasonRef: 'chat:' + CHAT.sessionId,
        },
      });
      if (r && r.ok) ok += 1;
      else failed.push(f.path + ':' + String((r && (r.error || r.status)) || tr('网络')));
    } catch (e) { failed.push(f.path + ':' + String((e && e.message) || e)); }
  }
  if (failed.length) toast(esc(tr('部分文件保存失败：')) + esc(trunc(failed.join('; '), 180)), 'error');
  else toast(esc(tr('已确认 ')) + ok + esc(tr(' 份文件修改')), 'accent');
  CHAT.apply = null;
  setChatView(el, 'chat');
  const f2 = faces();
  if (f2) refreshTranscript(el, f2);
  if (CHAT.editTarget) void loadEditDoc(el, ctx, CHAT.editTarget);
}

/** ②/③/④ 统一事件委托（capture——先于 chat-refs / session-stages 的弹窗接管）。 */
const WORK_WIRED = new WeakSet();
function wireWorkspace(el, ctx) {
  if (!el || WORK_WIRED.has(el)) return;
  WORK_WIRED.add(el);
  el.addEventListener('click', (ev) => {
    const hit = ev.target && ev.target.closest ? ev.target.closest(
      '[data-cc-stage-tab], [data-cc-dock-closeall], [data-cc-dock-close], [data-cc-dock-tab],' +
      ' [data-cc-dock-open], [data-cc-ref-g], [data-cc-stage-doc], [data-cc-stage-ref], [data-cc-doc-ref],' +
      ' [data-cc-mention], [data-cc-apply-file], [data-cc-apply-back], [data-cc-apply-ok],' +
      ' [data-cc-apply-expand], [data-cc-scheme-expand]') : null;
    if (!hit || !el.contains(hit)) return;
    const take = () => { ev.preventDefault(); ev.stopImmediatePropagation(); };
    const attr = (k) => String(hit.getAttribute(k) || '');
    if (hit.hasAttribute('data-cc-stage-tab')) {
      CHAT.stageTab = Number(attr('data-cc-stage-tab')) || 1; paintStageTabs(el); take(); return;
    }
    if (hit.hasAttribute('data-cc-dock-closeall')) {
      CHAT.dockTabs = []; CHAT.dockActive = ''; paintDock(el); take(); return;
    }
    if (hit.hasAttribute('data-cc-dock-close')) {
      const key = attr('data-cc-dock-close');
      CHAT.dockTabs = CHAT.dockTabs.filter((x) => x.key !== key);
      if (CHAT.dockActive === key) CHAT.dockActive = CHAT.dockTabs.length ? CHAT.dockTabs[0].key : '';
      paintDock(el); take(); return;
    }
    if (hit.hasAttribute('data-cc-dock-tab')) {
      CHAT.dockActive = attr('data-cc-dock-tab'); paintDock(el); take(); return;
    }
    if (hit.hasAttribute('data-cc-dock-open')) {
      const rows = [].concat(
        (Array.isArray(CHAT.refs.docs) ? CHAT.refs.docs : []),
        (Array.isArray(CHAT.refs.files) ? CHAT.refs.files : []),
        (Array.isArray(CHAT.refs.chunks) ? CHAT.refs.chunks : []),
      );
      const ref = rows[Number(attr('data-cc-dock-open'))];
      if (ref) openDockRef(el, ctx, ref);
      take(); return;
    }
    if (hit.hasAttribute('data-cc-ref-g')) {
      const ref = refTarget(CHAT.refs, attr('data-cc-ref-g'), attr('data-cc-ref-i'));
      if (ref) openDockRef(el, ctx, ref);
      take(); return;
    }
    if (hit.hasAttribute('data-cc-stage-doc')) {
      openDockRef(el, ctx, { type: 'obj', kind: attr('data-cc-doc-kind') || 'Doc',
        scope: attr('data-cc-doc-scope') || 'global', name: attr('data-cc-doc-name'),
        label: attr('title') || attr('data-cc-doc-name') });
      take(); return;
    }
    if (hit.hasAttribute('data-cc-doc-ref')) {
      const file = attr('data-cc-doc-ref') === 'file';
      openDockRef(el, ctx, file
        ? { type: 'file', path: attr('data-cc-doc-path'), label: attr('data-cc-doc-path') }
        : { type: 'obj', kind: attr('data-cc-doc-kind') || 'Doc', scope: attr('data-cc-doc-scope') || 'global',
          name: attr('data-cc-doc-name'), label: attr('data-cc-doc-name') });
      take(); return;
    }
    if (hit.hasAttribute('data-cc-mention')) {
      const p = attr('data-cc-mention');
      openDockRef(el, ctx, { type: 'file', path: p, label: p });
      take(); return;
    }
    if (hit.hasAttribute('data-cc-apply-file')) {
      if (CHAT.apply) { CHAT.apply.activeKey = attr('data-cc-apply-file'); paintApply(el); }
      take(); return;
    }
    if (hit.hasAttribute('data-cc-apply-back')) { setChatView(el, 'chat'); take(); return; }
    if (hit.hasAttribute('data-cc-apply-ok')) { void confirmApply(el, ctx); take(); return; }
    if (hit.hasAttribute('data-cc-apply-expand')) {
      const a = CHAT.apply;
      const f = a && (a.model.files.find((x) => x.key === a.activeKey) || a.model.files[0]);
      const d = f && a.diffs[f.key];
      if (f && d && !d.error) {
        openDockRef(el, ctx, { type: 'file', repo: f.repo, path: f.path, label: f.path }, dockDocHtml(d.next, { type: 'file', path: f.path }));
      }
      take(); return;
    }
    if (hit.hasAttribute('data-cc-scheme-expand')) { openSchemeModal(el); take(); return; }
  }, true);
  el.addEventListener('cc:apply-confirm', (ev) => {
    void openApplyView(el, ctx, ev && ev.detail && typeof ev.detail === 'object' ? ev.detail : null);
  });
}

/* ---------- 发送与停止（C-01/C-02/C-05） ---------- */

async function doSend(el, f, textOverride) {
  // issue #67 ③：已归档会话只读——发送通路硬闸（即便 composer 被强行启用也不落投）。
  if (CHAT.readOnly) {
    const n = el.querySelector('[data-cc-note]');
    if (n) n.textContent = tr('已归档会话不可续聊（只读）');
    return;
  }
  const ta = el.querySelector('[data-cc-text]');
  const text = String(textOverride != null ? textOverride : (ta ? ta.value : '')).trim();
  if (!text) return;
  if (!CHAT.sessionId) {
    const cr = await f.create();
    if (cr.status === 200 && cr.data && cr.data.sessionId) {
      CHAT.sessionId = String(cr.data.sessionId);
      refreshSessions(el, f);
      ensureCtxBar(el, CHAT.sessionId);
      refreshCtxChunks(el);
    } else {
      const note = el.querySelector('[data-cc-note]');
      if (note) note.textContent = tr('新会话失败（') + String(cr.status) + tr('）');
      return;
    }
  }
  if (ta && textOverride == null) ta.value = '';
  autoGrow(ta);
  const mode = modeForState(CHAT.state); // C-01：running→steer，否则 queue
  const requestId = 'cc-' + Date.now().toString(36) + '-' + Math.random().toString(36).slice(2, 8);
  CHAT.pending.push({ text, requestId, at: Date.now() });
  applyIncremental(el, []);
  let r;
  try {
    r = await (mode === 'steer' && typeof f.send === 'function'
      ? f.send(CHAT.sessionId, text, 'steer')
      : f.send(CHAT.sessionId, text));
  } catch (e) {
    r = { status: 0, data: { error: String((e && e.message) || e) } };
  }
  if (!(r && r.status === 200)) {
    failPending(requestId, String(r && r.status) + (r && r.data && r.data.error ? ' · ' + String(r.data.error) : ''));
    applyIncremental(el, []);
  }
  setTimeout(() => refreshTranscript(el, f), 900);
  setTimeout(() => refreshTranscript(el, f), 3000);
}

/** 失败标注（C-05 行内重试）：按 requestId 销账→标记 error。 */
function failPending(requestId, errText) {
  const p = CHAT.pending.find((x) => x.requestId === requestId);
  if (p) CHAT.pending = CHAT.pending.filter((x) => x !== p);
  CHAT.failed = CHAT.failed || [];
  CHAT.failed.push({ text: p ? p.text : '', requestId, error: errText || '0' });
}

/** 重试绑定（事件委托——失败行 data-cc-retry）。 */
function bindRetry(el, f) {
  el.addEventListener('click', (ev) => {
    const btn = ev.target.closest('[data-cc-retry]');
    if (!btn) return;
    const requestId = String(btn.getAttribute('data-cc-retry') || '');
    const p = (CHAT.failed || []).find((x) => x.requestId === requestId);
    if (!p) return;
    CHAT.failed = (CHAT.failed || []).filter((x) => x !== p);
    doSend(el, f, p.text);
  });
}

/** 图片附加（2026-11-27）：选中/粘贴 → f.uploadImage → 把 ![image](url) 追加到 composer。
 * 不拦 doSend —— 图片作为 markdown 文本随原发送流程走（agent prompt 契约不变）。 */
function bindImageUpload(el, f) {
  if (!f || typeof f.uploadImage !== 'function') return;
  const input = el.querySelector('[data-cc-img]');
  const previews = el.querySelector('[data-cc-img-previews]');
  const ta = el.querySelector('[data-cc-text]');
  if (!input || !ta) return;
  const note = (msg) => { const n = el.querySelector('[data-cc-note]'); if (n) n.textContent = msg; };
  const uploadOne = async (file) => {
    if (!file || !String(file.type || '').startsWith('image/')) return;
    if (file.size > (8 << 20)) { note(tr('图片超过 8MB 上限')); return; }
    note(tr('图片上传中…'));
    try {
      const url = await f.uploadImage(file);
      const tag = '![image](' + url + ')';
      ta.value = ta.value.trimEnd() + (ta.value.trimEnd() ? '\n' : '') + tag;
      autoGrow(ta);
      note(tr('图片已附加（随消息发送）'));
      if (previews) {
        const img = document.createElement('img');
        img.src = url; img.alt = 'preview';
        img.style.cssText = 'width:44px;height:44px;object-fit:cover;border-radius:6px;margin-left:6px';
        previews.appendChild(img);
      }
    } catch (e) { note(tr('图片上传失败（') + String((e && e.message) || e) + tr('）')); }
  };
  input.addEventListener('change', () => {
    Array.from(input.files || []).forEach(uploadOne);
    input.value = '';
  });
  ta.addEventListener('paste', (ev) => {
    const items = Array.from((ev.clipboardData && ev.clipboardData.items) || []);
    const hit = items.find((it) => String(it.type || '').startsWith('image/'));
    if (!hit) return;
    const file = hit.getAsFile();
    if (file) { ev.preventDefault(); uploadOne(file); }
  });
  if (previews) previews.addEventListener('click', (ev) => {
    const img = ev.target.closest('img');
    if (!img) return;
    const src = img.getAttribute('src') || '';
    ta.value = ta.value.split('\n').filter((ln) => ln.trim() !== '![image](' + src + ')').join('\n');
    autoGrow(ta);
    img.remove();
  });
}

async function doStop(el, f) {
  if (CHAT.readOnly) return; // issue #67 ③：归档只读，停止亦无意义
  const note = el.querySelector('[data-cc-note]');
  if (!CHAT.sessionId) return;
  if (typeof f.stop !== 'function') {
    if (note) note.textContent = tr('停止通路未注入（chatfaces.js.stop 缺席）——显式缺席，不冒充。');
    return;
  }
  let r;
  try {
    r = await f.stop(CHAT.sessionId);
  } catch (e) {
    r = { status: 0, data: { error: String((e && e.message) || e) } };
  }
  if (r && r.status === 200) {
    if (note) note.textContent = tr('已请求停止——会话回到空闲后，对话记录中会显示已停止。');
  } else {
    if (note) note.textContent = tr('停止失败（') + String(r && r.status) + (r && r.data && r.data.error ? ' · ' + String(r.data.error) : '') + tr('）');
  }
  setTimeout(() => refreshState(el, f), 800);
}

/** textarea 自增长（1-8 行——C-08）。 */
function autoGrow(ta) {
  if (!ta) return;
  ta.style.height = 'auto';
  const lh = 24; // 与 chat.css line-height 1.55×15px≈23.3 取整
  const max = lh * 8 + 8;
  ta.style.height = Math.min(ta.scrollHeight, max) + 'px';
}

/* ---------- 屏主体 ---------- */

/** 默认左栏开合（R-UX-10 深链口径 2026-11-28 用户裁决：#/session/:id 具体会话=清单默认
 * 不展示——上下文是这场对话不是浏览；#/chat/:agent 入口=清单保留）。纯函数 node 直测。 */
export function defaultSideOpen(id) {
  return !(id != null && id !== '');
}

function paintSideToggle(el, open) {
  const aside = el.querySelector('.chat-side');
  if (aside) aside.hidden = !open;
  const btn = el.querySelector('[data-cc-side-toggle]');
  if (btn) {
    btn.classList.toggle('acc', open);
    btn.setAttribute('aria-pressed', open ? 'true' : 'false');
  }
}

/** 会话屏 v4：三段式全高对话面（左玻璃抽屉清单+右转录列+底部 composer）。 */
function dialogScreen(el, ctx, sideOpen) {
  const f = faces();
  const can = !!(f && typeof f.send === 'function');
  CHAT.el = el;
  CHAT.ctx = ctx;
  // ③ 编辑会话目标只认宿主给的真 ref（多入口别名兼容）；缺席=普通 Agent 会话。
  CHAT.editTarget = editTargetFromWindow(typeof window !== 'undefined' ? window : null);
  el.innerHTML = screenShell(can, CHAT.readOnly, CHAT.editTarget);
  el.classList.add('route-chat');
  CHAT.dockTabs = []; CHAT.dockActive = ''; CHAT.stageTab = 1; CHAT.stageWritebacks = [];
  CHAT.apply = null; CHAT.applySeq = 0; setChatView(el, 'chat');
  wireWorkspace(el, ctx);
  ensureDock(el, true);
  paintStageTabs(el);
  if (CHAT.editTarget) void loadEditDoc(el, ctx, CHAT.editTarget);
  paintSideToggle(el, sideOpen !== false);
  el.querySelector('[data-cc-side-toggle]').addEventListener('click', () => {
    const aside = el.querySelector('.chat-side');
    paintSideToggle(el, !(aside && !aside.hidden));
  });
  // R-UX-10 二次收紧（2026-11-28）：对话修改主通路预填——他屏（wf/obj）「对话修改」按钮置
  // __CC_CHAT_PREFILL__ 后跳转本屏，composer 预填一次即清（人审后发送——不自动发）。
  try {
    const pre = String((typeof window !== 'undefined' && window.__CC_CHAT_PREFILL__) || '');
    if (pre) {
      const ta = el.querySelector('[data-cc-text]');
      if (ta && !ta.value) { ta.value = pre; ta.dispatchEvent(new Event('input', { bubbles: true })); ta.focus(); }
      delete window.__CC_CHAT_PREFILL__;
    }
  } catch { /* 预填失败不阻断会话屏 */ }
  // V-10：回链块随会话切换重绘（快照在 WS 到账后也比初渲染丰富——订阅重绘兜底）
  const paintLinks = () => {
    const slot = el.querySelector('[data-sess-backlinks-slot]');
    if (slot) slot.innerHTML = sessBacklinksHtml(ctx.store, CHAT.sessionId);
    slot && slot.querySelectorAll('[data-go]').forEach((n) => {
      n.addEventListener('click', () => ctx.go(n.getAttribute('data-go')));
    });
  };
  paintLinks();
  const unsubLinks = ctx.store.subscribe(() => { paintLinks(); refreshSessionsSoon(el, f); });
  el.addEventListener('disconnected', () => {
    try { unsubLinks(); } catch { /* no-op */ }
    CHAT.el = null;
  }, { once: true });

  const newBtn = el.querySelector('[data-cc-new]');
  if (newBtn) newBtn.addEventListener('click', async () => {
    newBtn.disabled = true;
    const r = await f.create();
    newBtn.disabled = false;
    if (r.status === 200 && r.data && r.data.sessionId) {
      CHAT.sessionId = String(r.data.sessionId);
      CHAT.lastSeq = 0; CHAT.painted = new Set();
      CHAT.lastNodes = []; CHAT.refsChunks = [];
      CHAT.dockTabs = []; CHAT.dockActive = ''; CHAT.apply = null;
      ensureDock(el, true); setChatView(el, 'chat');
      refreshSessions(el, f);
      refreshTranscript(el, f);
      ensureCtxBar(el, CHAT.sessionId);
      refreshCtxChunks(el);
      void refreshStageTabs(el, ctx);
    } else {
      const note = el.querySelector('[data-cc-note]');
      if (note) note.textContent = tr('新会话失败（') + String(r.status) + tr('）');
    }
  });

  const sendBtn = el.querySelector('[data-cc-send]');
  const textTa = el.querySelector('[data-cc-text]');
  if (sendBtn && textTa) {
    sendBtn.addEventListener('click', () => {
      if (sendBtn.dataset.mode === 'steer' && CHAT.state && CHAT.state.running === true) {
        // 运行中=同位「停止」（C-02；插话走 Enter——同位双词形不互斥）
        doStop(el, f);
      } else {
        doSend(el, f);
      }
    });
    textTa.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' && !ev.shiftKey) { ev.preventDefault(); doSend(el, f); }
    });
    textTa.addEventListener('input', () => autoGrow(textTa));
  }
  // 示例 chips（C-10：点击填 composer 真实可发——不放假对话）
  el.addEventListener('click', (ev) => {
    const s = ev.target.closest('[data-cc-sample]');
    if (!s) return;
    const ta = el.querySelector('[data-cc-text]');
    if (ta) { ta.value = s.textContent.trim(); autoGrow(ta); ta.focus(); }
  });
  // issue #67 ①：详情元数据 uuid 复制锚（剪贴板缺席=静默，不冒充成功）
  el.addEventListener('click', (ev) => {
    const cp = ev.target.closest('[data-cc-copy-id]');
    if (!cp) return;
    const box = cp.closest('[data-cc-meta-id]');
    const id = String((box && box.getAttribute('data-cc-meta-id')) || '');
    if (id && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      navigator.clipboard.writeText(id).then(() => {
        cp.textContent = tr('已复制');
        setTimeout(() => { cp.textContent = tr('复制'); }, 1000);
      }).catch(() => { /* 剪贴板缺席=静默 */ });
    }
  });
  // 浮标（C-04）：点击回底并清计数
  const jump = el.querySelector('[data-cc-jump]');
  if (jump) jump.addEventListener('click', () => {
    const box = streamEl(el);
    if (box) followBottom(box);
    jump.hidden = true;
    const n = jump.querySelector('[data-cc-jump-n]');
    if (n) n.textContent = '';
  });

  bindRetry(el, f);
  bindImageUpload(el, f);
  // B 批：引用条+详情弹窗挂载（ctxc=console 全局 ctx 的 api 面；go 优先路由 ctx）
  const cc = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null;
  if (cc && cc.api) {
    CHAT.paintRefs = mountRefs(el, { api: cc.api, go: (x) => ctx.go(x) });
  }
  // D11 代码块头横幅：复制（成功闪词 1s）+自动换行切换（类名驱动——零 data:* 面）
  el.addEventListener('click', (ev) => {
    const copy = ev.target.closest('.md-code-copy');
    if (copy) {
      const block = copy.closest('.md-code-block');
      const code = block ? block.querySelector('pre code') : null;
      const text = code ? String(code.textContent || '') : '';
      if (text && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
        navigator.clipboard.writeText(text).then(() => {
          copy.textContent = tr('复制成功');
          copy.classList.add('ok');
          setTimeout(() => { copy.textContent = tr('复制'); copy.classList.remove('ok'); }, 1000);
        }).catch(() => { /* 剪贴板缺席=静默（不冒充成功） */ });
      }
      return;
    }
    const wrap = ev.target.closest('.md-code-wrap');
    if (wrap) {
      const block = wrap.closest('.md-code-block');
      if (block) {
        const on = block.classList.toggle('wrap');
        wrap.textContent = on ? tr('自动换行') : tr('取消自动换行');
      }
    }
  });
  ensureCtxBar(el, CHAT.sessionId);
  refreshCtxChunks(el);
  void refreshStageTabs(el, ctx);
  refreshSessions(el, f);
  refreshTranscript(el, f);
  if (CHAT.timer) clearInterval(CHAT.timer);
  CHAT.timer = setInterval(() => {
    const root = CHAT.el && CHAT.el.isConnected ? CHAT.el : document.querySelector('.route-chat');
    if (!root || !root.isConnected) { clearInterval(CHAT.timer); CHAT.timer = 0; return; }
    const f2 = faces();
    if (!f2) return;
    refreshTranscript(root, f2);
    refreshSessionsSoon(root, f2);
  }, 3500);
}

/* 会话清单节流刷新（轮询侧 1/4 拍刷一次——行侧不每拍全量重绘）。 */
let sessTick = 0;
function refreshSessionsSoon(el, f) {
  sessTick++;
  if (sessTick % 4 !== 1) return;
  refreshSessions(el, f);
}

/** #/chat/:agent 与 #/session/:id —— 自有对话界面。 */
export function render(el, ctx) {
  const id = ctx.params && ctx.params.id;
  const agent = ctx.params && ctx.params.agent;
  const paramKey = (id != null && id !== '') ? 'session/' + String(id) : 'chat/' + String(agent || '');
  const fresh = LAST.route !== String(ctx.route || '') || LAST.paramKey !== paramKey || LAST.locale !== getLocale();
  LAST.route = String(ctx.route || ''); LAST.paramKey = paramKey; LAST.locale = getLocale();
  if (fresh) {
    if (id != null && id !== '') CHAT.sessionId = String(id); // #/session/:id 直开
    else CHAT.sessionId = '';
    CHAT.readOnly = false; // 先按进行中渲染；清单到账后 applySessionLife 权威复核归档态
    CHAT.pending = [];
    CHAT.failed = [];
    CHAT.lastSeq = 0;
    CHAT.painted = new Set();
    CHAT.lastNodes = [];
    CHAT.refsChunks = [];
    CHAT.paintRefs = null;
    CHAT.ctx = ctx;
    CHAT.dockTabs = []; CHAT.dockActive = ''; CHAT.stageTab = 1; CHAT.stageWritebacks = [];
    CHAT.apply = null; CHAT.applySeq = 0; CHAT.view = 'chat';
    dialogScreen(el, ctx, defaultSideOpen(id));
    if (id == null && agent) {
      // #/chat/<agent>：清单到账后选最新一条（宿主档案；blank 优先复用）——零手填
      const f = faces();
      if (f) setTimeout(async () => {
        if (CHAT.sessionId) return;
        const r = await f.sessions();
        const items = (r.status === 200 && r.data && Array.isArray(r.data.items)) ? r.data.items : [];
        const pick = items.filter((s) => s && s.sessionId)
          .sort((a, b) => (Number(b.updatedAt) || 0) - (Number(a.updatedAt) || 0))[0];
        if (pick && !CHAT.sessionId && CHAT.el === el) {
          pickSession(el, f, String(pick.sessionId));
        }
      }, 700);
    }
    return;
  }
  const f = faces();
  if (f) refreshTranscript(el, f);
}


