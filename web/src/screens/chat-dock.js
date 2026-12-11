/* chat-dock.js —— #68 ② 资源 tab / 引用条 / ContextPack chunks / 右栏装配（R-ENG-7 #84 零语义拆分）。
 * 依赖单向：chat-state.js → chat-stage.js → chat-apply.js → 本文件；不 import chat.js / chat-stream.js。
 * 所有函数体逐字保留 HEAD，仅补 export 关键字。 */

import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { objRoute } from '../render/chips.js';
import { frontMetaOf, metaHeaderHtml } from '../render/meta-header.js';
import { renderMarkdown, splitFrontmatter, rawDisclosure } from '../render/md.js';
import { extractRefs } from './chat-refs.js';
import { humanWord } from '../core/human-words.js';
import { openRefDetail } from './ref-detail.js';
import { htmlModal } from './modal.js';
import { setStageSources, repaintSessionStages, mountSessionStages } from './session-stages.js';
import { mountSessionCtx } from './sessionctx.js';
import { openProviderDrawer } from './workflow-config.js';
import { mountDocEdits } from './chat-apply.js';
import { paintStageTabs } from './chat-stage.js';
import { CHAT } from './chat-state.js';

export const RESOURCE_TAB_KEY = '__resource__';

/** #124 资源计数（docs/files/chunks 真实行——零引用=0，不编造；抽屉 chip 同源）。 */
export const resourceCountOf = (refs) => {
  const r = refs && typeof refs === 'object' ? refs : {};
  return [].concat(
    Array.isArray(r.docs) ? r.docs : [],
    Array.isArray(r.files) ? r.files : [],
    Array.isArray(r.chunks) ? r.chunks : [],
  ).filter(Boolean).length;
};

/** #124 资源玻璃抽屉（#115 htmlModal 口径一致）：常驻栏只留「资源 ×N」chip，
 * 全文/截断路径进抽屉；行点击仍走既有 ref 详情弹窗（node 移入 modal，绑定随节点保真）。 */
export const openResourceDrawer = (el, ctx) => {
  const holder = el && el.querySelector ? el.querySelector('[data-cc-dock-drawer-holder]') : null;
  if (!holder) return;
  const refs = CHAT.refs || {};
  const r = refs && typeof refs === 'object' ? refs : {};
  const rows = [].concat(
    Array.isArray(r.docs) ? r.docs : [],
    Array.isArray(r.files) ? r.files : [],
    Array.isArray(r.chunks) ? r.chunks : [],
  ).filter(Boolean);
  holder.innerHTML = '<div class="chat-drawer-res">' + resourceListHtml(refs, true) + '</div>';
  holder.querySelectorAll('[data-cc-dock-open]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const ref = rows[Number(btn.getAttribute('data-cc-dock-open'))];
      if (ref) void openRefDetail(ctx, ref);
    });
  });
  htmlModal({
    title: tr('资源（{n}）').replace('{n}', String(rows.length)),
    node: holder.firstElementChild, holder, wide: true,
  });
};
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

/** #235 反向找最后一条 user 消息文本（trim + rune 截断 500；无=空串不传 q）。 */
export function lastUserQuery(nodes) {
  const list = Array.isArray(nodes) ? nodes : [];
  for (let i = list.length - 1; i >= 0; i--) {
    const n = list[i];
    if (!n || n.kind !== 'user') continue;
    const text = String(n.text == null ? '' : n.text).trim();
    if (text) return Array.from(text).slice(0, 500).join('');
  }
  return '';
}

/** #235 ContextPack 摘要卡。
 * 有命中=篇数/约 tokens/查询词/tag + 前三条 kind/name/分数/why；空态=后端 emptyHint。 */
export function ctxSummaryHtml(summary) {
  const s = summary && typeof summary === 'object' ? summary : {};
  const chunks = (Array.isArray(s.chunks) ? s.chunks : []).filter(Boolean);
  const query = (s.query && typeof s.query === 'object') ? s.query : { text: s.query || '', tags: s.tags };
  const q = String(query.text == null ? '' : query.text).trim();
  const tags = (Array.isArray(query.tags) ? query.tags : []).map(String).filter(Boolean);
  if (!chunks.length) {
    const hint = String(s.emptyHint == null ? '' : s.emptyHint).trim() || tr('上下文候选还未读取——先发一句话再试');
    const reason = String(s.emptyReason == null ? '' : s.emptyReason).trim() || 'empty';
    return '<button type="button" class="chat-ctx-card empty" data-cc-ctx-summary-card' +
      ' data-cc-ctx-empty="' + esc(reason) + '" data-cc-dock-drawer title="' + esc(tr('展开资源抽屉')) + '">' +
      '<span class="chat-ctx-head">' + esc(tr('上下文候选')) + '</span>' +
      '<span class="chat-ctx-hint">' + esc(hint) + '</span>' +
      (Number(s.indexCount) > 0 ? '<span class="chat-ctx-meta">' +
        esc(tr('索引 {n} 篇').replace('{n}', String(Number(s.indexCount)))) + '</span>' : '') +
      '</button>';
  }
  const tokens = Number(s.tokens);
  /* #292：tokens=0/缺席都是「未统计」；#9 P1-5：「tokens —」对用户零信息量——未统计就不
   * 出该段（篇数已够用），不再让「约 0 tokens」式噪音占摘要卡版面。 */
  const hasTokens = Number.isFinite(tokens) && tokens > 0;
  const tokTxt = hasTokens
    ? ' · ' + tr('约 {n} tokens').replace('{n}', String(Math.round(tokens)))
    : '';
  const tagText = tags.length ? '（tag: ' + tags.join(', ') + '）' : '';
  const head = tr('上下文候选 {n} 篇').replace('{n}', String(chunks.length)) + tokTxt +
    (q ? ' · ' + tr('查询「{q}」').replace('{q}', q) : '') + tagText;
    const rows = chunks.slice(0, 3).map((c) => {
    const score = Number(c && c.score);
    return '<span class="chat-ctx-row">' +
      '<span class="chat-ctx-kind">' + esc(humanWord(String((c && c.kind) || ''))) + '</span>' +
      '<span class="chat-ctx-name">' + esc(String((c && c.name) || '')) + '</span>' +
      (Number.isFinite(score) ? '<span class="chat-ctx-score">' + score.toFixed(1) + '</span>' : '') +
      '<span class="chat-ctx-why">' + esc(trunc(String((c && c.why) || ''), 40)) + '</span>' +
      '</span>';
  }).join('');
  return '<button type="button" class="chat-ctx-card" data-cc-ctx-summary-card data-cc-dock-drawer' +
    /* #9 P1-5：实现术语（候选检索/索引 TopK/装配包）转译成用户语言上屏；原词形收进
     * title（排障/深查仍可达——不静默抹掉，只是不占用户版面）。 */
    ' title="' + esc(tr('候选检索 · 索引 TopK——非真实装配包')) + '">' +
    '<span class="chat-ctx-head">' + esc(head) + '</span>' +
    '<span class="chat-ctx-list">' + rows + '</span>' +
    '<span class="chat-ctx-meta">' + esc(tr('以上是本轮对话找到的参考内容——回复时引用，不改变你的文档。')) + '</span>' +
    '</button>';
}

/** ② 默认资源 tab：只列当前会话真实引用/chunks（零引用=诚实空态，原因优先用后端 emptyHint）。
 *  #124 full=true=抽屉口径：路径/名称全文可读可点，截断路径行另起一行现全文。 */
export function resourceListHtml(refs, full) {
  const r = refs && typeof refs === 'object' ? refs : {};
  const rows = [].concat(
    (Array.isArray(r.docs) ? r.docs : []).map((x) => ({ ...x, _g: tr('文档') })),
    (Array.isArray(r.files) ? r.files : []).map((x) => ({ ...x, _g: tr('文件') })),
    (Array.isArray(r.chunks) ? r.chunks : []).map((x) => ({ ...x, _g: tr('上下文'), _ctx: true })),
  );
  if (!rows.length) {
    const hint = String((CHAT.ctxSummary && CHAT.ctxSummary.emptyHint) || '').trim();
    return '<div class="chat-dock-empty">' + esc(hint || tr('暂无相关文档或上下文——会话产生引用后会在这里出现。')) + '</div>';
  }
  return rows.slice(0, full ? 200 : 24).map((x, i) => {
    const isFile = x.type === 'file' || x.path;
    const scope = isFile ? '' : String(x.scope || 'global');
    const name = dockLabelOf(x);
    // #235：chunks 行紧凑显示 why/score/tokens（full=true 时 why 全显）。
    const score = Number(x.score);
    const hasScore = x._ctx && x.score != null && x.score !== '' && Number.isFinite(score);
    const tok = Number(x.tokens);
    // #292：0 tok=未统计，不显示假值（同摘要卡口径：>0 才算数）。
    const hasTokens = x._ctx && x.tokens != null && x.tokens !== '' && Number.isFinite(tok) && tok > 0;
    const why = x._ctx ? String(x.why || '').trim() : '';
    const meta = (why ? '<span class="chat-dock-res-why" title="' + esc(why) + '">' +
      esc(full ? why : trunc(why, 28)) + '</span>' : '') +
      (hasScore ? '<span class="chat-dock-res-score">' + score.toFixed(1) + '</span>' : '') +
      (hasTokens ? '<span class="chat-dock-res-tokens">' + String(Math.round(tok)) + ' tok</span>' : '');
    return '<button type="button" class="chat-dock-res" data-cc-dock-open="' + String(i) + '"' +
      ' data-cc-ref-kind="' + esc(x.kind || '') + '" data-cc-ref-scope="' + esc(x.scope || 'global') +
      '" data-cc-ref-name="' + esc(x.name || '') + '" data-cc-ref-path="' + esc(x.path || '') +
      '" title="' + esc(name) + '">' +
      '<span class="chat-dock-res-g">' + esc(x._g) + '</span>' +
      '<span class="chat-dock-res-name' + (full ? ' full' : '') + '">' + esc(full ? name : trunc(name, 48)) + '</span>' +
      (scope ? '<span class="chat-dock-res-scope">' + esc(trunc(scope, 18)) + '</span>' : '') +
      meta +
      (full && isFile && String(x.path || '') ? '<span class="chat-dock-res-path">' + esc(String(x.path)) + '</span>' : '') +
      '</button>';
  }).join('');
}

export function dockBodyHtml(tab, refs) {
  if (!tab) {
    return '<div class="chat-dock-empty">' + esc(tr('标签已全部关闭——点对话里的引用可重新打开。')) + '</div>';
  }
  if (tab.key === RESOURCE_TAB_KEY) return resourceListHtml(refs);
  if (tab.error) return '<div class="chat-dock-empty">' + esc(tab.error) +
    '<div style="margin-top:8px"><button type="button" class="btn btn-secondary sm" data-cc-dock-retry>' +
    esc(tr('重试')) + '</button></div></div>';
  if (tab.html) return tab.html;
  return '<div class="chat-dock-empty">' + esc(tr('正文现读中…')) + '</div>';
}
/* #68 ② dock 栏骨架（tab 条/正文两块；DOM 锚同 dsh agent 右栏多 tab 词族）。 */
export function dockRailHtml() {
  /* #124：右栏默认不占常驻版面——只留「资源 ×N」chip；tab/正文常驻 DOM 但 hidden
   * （paintDock 仍可写，点 chip 走玻璃抽屉现读全文）。
   * #239：内置会话零引用时不写「×0」（空态就是没有，不是 0 条）。 */
  const zero = CHAT.builtin === true ? '' : '×0';
  return '<div class="chat-dock-head">' +
    '<button type="button" class="chat-dock-chip" data-cc-dock-drawer title="' + esc(tr('展开资源抽屉')) + '">' +
    esc(tr('资源')) + ' <span class="chat-dock-count" data-cc-dock-count>' + zero + '</span></button></div>' +
    '<div class="chat-ctx-summary" data-cc-ctx-summary></div>' +
    '<div data-cc-dock-tabs hidden></div>' +
    '<div class="chat-dock-body" data-cc-dock-body hidden></div>' +
    '<div data-cc-dock-drawer-holder hidden></div>';
}
/** 引用条重绘（B2）：模型=最近节点抽取 + ContextPack chunks 同源（B4）。 */
export function paintRefs(el) {
  CHAT.refs = { ...extractRefs(CHAT.lastNodes), chunks: CHAT.refsChunks };
  if (CHAT.paintRefs) CHAT.paintRefs(CHAT.refs);
  // issue #64：阶段产物 chip 与引用条同源（转录文档对象）——注入右栏 Agent 流程卡
  setStageSources({ artifacts: CHAT.refs.docs });
  try { repaintSessionStages(el || CHAT.el); } catch { /* 右栏缺席不阻塞主链路 */ }
  // #68 ① 中间阶段 tab 与 ② 资源 tab 与引用同源重绘
  try { paintStageTabs(el || CHAT.el); paintDock(el || CHAT.el); } catch { /* 面缺席不阻塞 */ }
}
/** ContextPack chunks 懒拉（#37：面板/引用条与 ctx37 真实装配包同源）。
 *  #235：q=CHAT.lastNodes 最后一条 user 文本（转录到账后带 q 再拉）；面缺席/异常也写
 *  CHAT.ctxSummary 的可见原因——右栏摘要卡不再静默 ×0。 */
export async function refreshCtxChunks(el) {
  const emptySummary = (hint, reason) => ({
    query: { text: '', tags: [] }, tokens: null, emptyReason: reason, emptyHint: hint,
    indexCount: 0, indexVersion: 0, tagSigSource: 'none', chunks: [], chunkCount: 0,
  });
  const cc = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null;
  if (!cc || !cc.api || typeof cc.api.sessionContext !== 'function') {
    CHAT.refsChunks = [];
    CHAT.ctxAssembly = null;
    CHAT.ctxSummary = emptySummary(tr('上下文读面未接线——无法读取本轮上下文候选'), 'face-absent');
    setStageSources({ chunks: [] });
    paintRefs(el);
    return;
  }
  if (!CHAT.sessionId) {
    CHAT.refsChunks = [];
    CHAT.ctxAssembly = null;
    CHAT.ctxSummary = emptySummary(tr('会话还没有可检索的问句——先发一句话再试'), 'no-query');
    setStageSources({ chunks: [] });
    paintRefs(el);
    return;
  }
  try {
    const q = lastUserQuery(CHAT.lastNodes);
    const r = await cc.api.sessionContext(CHAT.sessionId, q || undefined);
    const ok = !!(r && (r.ok || r.status === 200));
    const d = (ok && r.data && typeof r.data === 'object') ? r.data : {};
    if (!ok) {
      const reason = String((r && r.data && (r.data.error || r.data.message)) || ('HTTP ' + String((r && r.status) || 0)));
      throw new Error(reason);
    }
    const pack = (d.pack && typeof d.pack === 'object') ? d.pack : {};
    const chunks = (Array.isArray(pack.chunks) ? pack.chunks : [])
      .map((c) => ({
        kind: String((c && c.kind) || ''), scope: String((c && c.scope) || 'global'), name: String((c && c.name) || ''),
        title: String((c && c.title) || ''), score: Number((c && c.score) || 0), why: String((c && c.why) || ''),
        tokens: c && c.tokens != null && Number.isFinite(Number(c.tokens)) && Number(c.tokens) > 0 ? Number(c.tokens) : null,
        ref: String((c && c.ref) || ''), hash: String((c && c.hash) || ''), ctx: true,
      }))
      .filter((c) => c.name);
    CHAT.refsChunks = chunks;
    const pq = (pack.query && typeof pack.query === 'object') ? pack.query : {};
    CHAT.ctxSummary = {
      query: {
        text: String(pq.text == null ? '' : pq.text),
        tags: (Array.isArray(pq.tags) ? pq.tags : []).map(String).filter(Boolean),
      },
      tokens: pack.tokens != null && Number.isFinite(Number(pack.tokens)) && Number(pack.tokens) > 0 ? Number(pack.tokens) : null,
      emptyReason: String(pack.emptyReason || ''),
      emptyHint: String(pack.emptyHint || '') || (chunks.length ? '' : tr('上下文候选为空——读面未给出原因')),
      indexCount: Number(pack.indexCount) || 0,
      indexVersion: Number(pack.indexVersion) || 0,
      tagSigSource: String(pack.tagSigSource || 'none'),
      chunks,
      chunkCount: chunks.length,
    };
    // 真装配包才记元信息。
    CHAT.ctxAssembly = pack.degraded === false ? {
      revision: Number(pack.revision) || 0,
      prefixRevision: Number(pack.prefixRevision) || 0,
      degraded: false,
      shardsHit: Array.isArray(pack.shardsHit) ? pack.shardsHit : [],
      deltaSearched: Array.isArray(pack.deltaSearched) ? pack.deltaSearched : [],
      source: (d.assembly && d.assembly.source) || '',
    } : null;
  } catch (e) {
    CHAT.refsChunks = []; // 面异常=诚实空组 + 可见原因
    CHAT.ctxAssembly = null;
    CHAT.ctxSummary = emptySummary(tr('上下文读面读取失败：') + String((e && e.message) || e), 'error');
  }
  // issue #64：第一段展开 chunks 清单与引用条同源（#37 真实装配包现读）
  setStageSources({ chunks: CHAT.refsChunks });
  paintRefs(el);
}
/* 右栏装配（2026-11-27 用户裁决：右边可以看到完整缓存后的上下文——sessionctx 面板 +
 * 三段卡 + Provider 抽屉常驻右栏，不再折叠在 composer 上方）。 */
export function ensureCtxBar(el, sessionId) {
  const rail = el.querySelector('[data-cc-right]');
  if (!rail) return;
  const ctx = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null;
  if (sessionId) {
    mountSessionCtx(el, ctx, sessionId); // [data-ctx-panel] 现于右栏（sessionctx.js 同一挂载契约）
    void mountDocEdits(el, ctx, sessionId); // 会话文档修改清单（issue #35）
  }
  setStageSources({ chunks: CHAT.refsChunks, artifacts: CHAT.refs.docs });
  const stagesPanel = el.querySelector('[data-stages-panel]');
  if (CHAT.builtin === true) {
    /* #239：内置会话没有 Agent 流程三段/预算——不拉 session-config，槽位清空。 */
    if (stagesPanel) { stagesPanel.innerHTML = ''; stagesPanel.hidden = true; }
    paintStageTabs(el);
  } else {
    if (stagesPanel) stagesPanel.hidden = false;
    void mountSessionStages(el, ctx).then(() => paintStageTabs(el));
  }
  const provBtn = el.querySelector('[data-cc-provider]');
  if (provBtn && !provBtn.dataset.wired) {
    provBtn.dataset.wired = '1';
    provBtn.addEventListener('click', () => {
      const c = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null;
      if (c) openProviderDrawer(el, c, 'openai-default');
    });
  }
}
export function paintDock(el) {
  const count = el && el.querySelector ? el.querySelector('[data-cc-dock-count]') : null;
  if (count) {
    const n = resourceCountOf(CHAT.refs);
    /* #239：内置会话零引用=空态（不显示「×0」）；有引用照常计数。宿主会话恒 ×N。 */
    if (CHAT.builtin === true && n === 0) { count.textContent = ''; count.hidden = true; }
    else { count.hidden = false; count.textContent = '×' + String(n); } // #124 chip 计数同源
  }
  const summary = el && el.querySelector ? el.querySelector('[data-cc-ctx-summary]') : null;
  if (summary) summary.innerHTML = ctxSummaryHtml(CHAT.ctxSummary); // #235 候选摘要卡
  const strip = el && el.querySelector ? el.querySelector('[data-cc-dock-tabs]') : null;
  const body = el && el.querySelector ? el.querySelector('[data-cc-dock-body]') : null;
  if (!strip || !body) return;
  if (CHAT.dockTabs.length && !CHAT.dockTabs.some((x) => x.key === CHAT.dockActive)) {
    CHAT.dockActive = CHAT.dockTabs[0].key;
  }
  strip.innerHTML = dockTabsHtml(CHAT.dockTabs, CHAT.dockActive);
  const active = CHAT.dockTabs.find((x) => x.key === CHAT.dockActive) || null;
  body.innerHTML = dockBodyHtml(active, CHAT.refs);
  // #10 修复：骨架初始 hidden（#124 常驻版面让位给资源 chip），但内容写完后必须翻转
  // hidden——旧实现只写 innerHTML 不解 hidden，点引用后对象 200 也永远「抽屉不出」。
  // 翻转条件：存在真实引用 tab（非资源占位 tab）才展开 tab 条与正文；纯资源 tab 走 chip 抽屉。
  const realTabs = CHAT.dockTabs.filter((x) => x.key !== RESOURCE_TAB_KEY);
  strip.hidden = !realTabs.length;
  body.hidden = !active || active.key === RESOURCE_TAB_KEY;
  // #10 打不开=可见重试出口：错误 tab 正文给「重试」按钮，不再静默无响应。
  const retry = body.querySelector ? body.querySelector('[data-cc-dock-retry]') : null;
  if (retry) retry.addEventListener('click', () => {
    retry.disabled = true;
    const c = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null;
    void loadDockTab(el, c, active);
  });
}

export function ensureDock(el, reset) {
  if (reset) { CHAT.dockTabs = []; CHAT.dockActive = ''; }
  if (!CHAT.dockTabs.length) {
    CHAT.dockTabs = [{ key: RESOURCE_TAB_KEY, label: tr('相关资源'), ref: null, html: '', error: '' }];
    CHAT.dockActive = RESOURCE_TAB_KEY;
  }
  paintDock(el);
}

/** ② 引用 → 新 tab（同 ref 复用旧 tab 并激活；html 可选=直接注入已现读正文）。 */
export function openDockRef(el, ctx, ref, html) {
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

export function dockDocHtml(content, ref) {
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

export async function loadDockTab(el, ctx, tab) {
  const api = (ctx && ctx.api) || null;
  if (!api) { tab.error = tr('对象数据不可用，文档正文无法读取。'); paintDock(el); return; }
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
      if (!hit) { tab.error = tr('未在文档库中找到——来源请见对话原文。'); return; }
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
