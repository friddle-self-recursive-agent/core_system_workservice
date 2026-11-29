/* chat-dock.js —— #68 ② 资源 tab / 引用条 / ContextPack chunks / 右栏装配（R-ENG-7 #84 零语义拆分）。
 * 依赖单向：chat-state.js → chat-stage.js → chat-apply.js → 本文件；不 import chat.js / chat-stream.js。
 * 所有函数体逐字保留 HEAD，仅补 export 关键字。 */

import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { objRoute } from '../render/chips.js';
import { frontMetaOf, metaHeaderHtml } from '../render/meta-header.js';
import { renderMarkdown, splitFrontmatter, rawDisclosure } from '../render/md.js';
import { extractRefs } from './chat-refs.js';
import { setStageSources, repaintSessionStages, mountSessionStages } from './session-stages.js';
import { mountSessionCtx } from './sessionctx.js';
import { openProviderDrawer } from './workflow-config.js';
import { mountDocEdits } from './chat-apply.js';
import { paintStageTabs } from './chat-stage.js';
import { CHAT } from './chat-state.js';

export const RESOURCE_TAB_KEY = '__resource__';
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
  return rows.slice(0, 24).map((x, i) => {
    const isFile = x.type === 'file' || x.path;
    const scope = isFile ? '' : String(x.scope || 'global');
    return '<button type="button" class="chat-dock-res" data-cc-dock-open="' + String(i) + '"' +
      ' data-cc-ref-kind="' + esc(x.kind || '') + '" data-cc-ref-scope="' + esc(x.scope || 'global') +
      '" data-cc-ref-name="' + esc(x.name || '') + '" data-cc-ref-path="' + esc(x.path || '') +
      '" title="' + esc(dockLabelOf(x)) + '">' +
      '<span class="chat-dock-res-g">' + esc(x._g) + '</span>' +
      '<span class="chat-dock-res-name">' + esc(trunc(dockLabelOf(x), 48)) + '</span>' +
      (scope ? '<span class="chat-dock-res-scope">' + esc(trunc(scope, 18)) + '</span>' : '') +
      '</button>';
  }).join('');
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
/* #68 ② dock 栏骨架（tab 条/正文两块；DOM 锚同 dsh agent 右栏多 tab 词族）。 */
export function dockRailHtml() {
  return '<div class="chat-dock-head"><span class="chat-dock-title">' + esc(tr('资源')) + '</span></div>' +
    '<div data-cc-dock-tabs></div>' +
    '<div class="chat-dock-body" data-cc-dock-body></div>';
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
/** ContextPack chunks 懒拉（#37：面板/引用条与 ctx37 真实装配包同源；面缺席=空组不冒充）。 */
export async function refreshCtxChunks(el) {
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
export function paintDock(el) {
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
