/* object-report-view.js —— issue #394 产物消费面通用报告视图（console 同构 adapter registry）。
 *
 * 设计词形（issue #394 裁决评论「3. 前端同构」）：
 *   - console 建与后端同词形的 registry（ES module map：adapterId → 组件），按
 *     GET /v1/render/adapters 能力矩阵分发；ObjectReportView 只认 capability 不认 kind；
 *   - 截图 gallery / verdict 趋势 diff（diff=prev）为首批两个 builtin 视图；
 *   - 无适配器 = 回退宿主视图（editor raw 面兜底），不冒充空报告。
 *
 * 纯函数零业务状态；动态文本经 esc 消毒；asset 只认 file:// 词形并改写到受控
 * /v1/assets/ 服务路径（白名单根由服务端把关，前端不猜根）。
 */

import { esc } from '../core/format.js';
import { renderMarkdown } from './md.js';
import { t as tr } from '../core/i18n.js';

/** 同构 registry：adapterId → 视图组件（body/markdown → html 串）。第三方组件在入口处注册。 */
export const ADAPTER_VIEWS = new Map();

/** 内置：pageaudit-report（markdown + 截图 gallery + verdict diff 趋势行）。 */
ADAPTER_VIEWS.set('pageaudit-report', (payload, opts) => pageAuditHtml(payload, opts));

/** 内置兜底：markdown / 文本直渲染（document-diff-reader 与未知 adapter 同走此词形）。 */
ADAPTER_VIEWS.set('default', (payload) => {
  const mime = String((payload && payload.mime) || '');
  const body = String((payload && payload.body) || '');
  if (mime.indexOf('json') >= 0) {
    let pretty = body;
    try { pretty = JSON.stringify(JSON.parse(body), null, 2); } catch { /* 原样 */ }
    return '<pre class="mono small" style="white-space:pre-wrap">' + esc(pretty) + '</pre>';
  }
  if (mime.indexOf('html') >= 0) {
    return '<div class="ra-md">' + renderMarkdown('```html\n（html 输出请用「原始输出」打开）\n```') + '</div>';
  }
  return '<div class="ra-md">' + renderMarkdown(body) + '</div>';
});

/** file:// asset URI → 受控服务路径（/v1/assets/<rel>；非 file:// 词形原样缺席不猜）。 */
export function assetSrc(uri) {
  const u = String(uri || '');
  if (!u.startsWith('file://')) return '';
  return '/v1/assets/' + u.slice('file://'.length).replace(/^\/+/, '');
}

/** 截图 gallery html（assets 词形：{uri, mime, name}；file:// 只产受控路径 img）。 */
export function assetGalleryHtml(assets) {
  const list = Array.isArray(assets) ? assets : [];
  const imgs = list.map((a) => {
    const src = assetSrc(a && a.uri);
    if (!src) return '';
    return '<figure class="ra-shot" style="margin:8px 0">' +
      '<img loading="lazy" src="' + esc(src) + '" alt="' + esc(String((a && a.name) || 'screenshot')) +
      '" style="max-width:100%;border:1px solid var(--bd,#ddd);border-radius:6px" />' +
      '<figcaption class="small faint mono">' + esc(String((a && a.name) || '')) + '</figcaption></figure>';
  }).filter(Boolean).join('');
  if (!imgs) return '';
  return '<div class="ra-gallery"><div class="ra-jump-h">' + esc(tr('截图 gallery')) + '</div>' + imgs + '</div>';
}

/** pageaudit-report 视图：markdown 正文 + gallery + diff=prev 摘要行。 */
function pageAuditHtml(payload, opts) {
  const diffFrom = payload && payload.diffFrom;
  let diffHtml = '';
  if (diffFrom && typeof diffFrom === 'object') {
    const changed = Number(diffFrom.changed || 0);
    const summary = diffFrom.summary || {};
    const p0 = Array.isArray(summary.p0) ? summary.p0 : null;
    diffHtml = '<div class="chip ' + (changed ? 'warn' : 'ok') + '" style="margin:4px 0">' +
      esc(tr('对比上一版')) + '：' + esc(String((diffFrom.against && diffFrom.against.run) != null ? '#' + String(diffFrom.against.run) : tr('上一版'))) +
      ' · ' + esc(changed ? (changed + tr(' 页有变化')) : tr('逐页无变化')) +
      (p0 ? ' · P0 ' + esc(String(p0[0])) + '→' + esc(String(p0[1])) : '') + '</div>';
  }
  return diffHtml + '<div class="ra-md">' + renderMarkdown(String((payload && payload.body) || '')) + '</div>' +
    assetGalleryHtml(payload && payload.assets);
}

/** adapters 能力矩阵缓存（模块级，一次拉取多次分发；失败不缓存——下次重试）。 */
let adaptersCache = null;
export function resetAdaptersCache() { adaptersCache = null; }

async function loadAdapters(ctx) {
  if (adaptersCache) return adaptersCache;
  const r = await ctx.api.renderAdapters();
  if (!r.ok || !r.data || !Array.isArray(r.data.adapters)) return null;
  adaptersCache = r.data;
  return adaptersCache;
}

/** 显式适配器挑选（只认显式 kind 命中，"*" 兜底不抢渲染——兜底属 structured-tree 面）。 */
export function pickAdapter(adapters, kind) {
  const list = Array.isArray(adapters) ? adapters : [];
  return list.find((a) => Array.isArray(a && a.kinds) && a.kinds.some((k) => k === String(kind || ''))) || null;
}

/**
 * ObjectReportView 主入口：按 /v1/render/adapters 能力分发渲染一个对象。
 * 无适配器/能力面缺席 → fallback()（宿主旧视图兜底，诚实降级）。
 */
export async function renderObjectReportView(el, ctx, ref, fallback) {
  const kind = String(ref && ref.kind || '');
  const scope = String(ref && ref.scope || 'global');
  const name = String(ref && ref.name || '');
  const caps = await loadAdapters(ctx);
  const adapter = caps ? pickAdapter(caps.adapters, kind) : null;
  if (!adapter) {
    if (typeof fallback === 'function') return fallback();
    el.innerHTML = '<div class="view-inner">' + emptyBoxHtml(tr('无报告适配器'), tr('该对象类型暂无 renderer——以后端 /v1/render/adapters 能力矩阵为准。')) + '</div>';
    return;
  }
  const state = { diff: '' };
  const paint = (payload, errWord) => {
    let html = '<div class="view-inner"><div class="card"><div class="card-h"><span class="h-title">' +
      esc(adapter.entry + ' · ' + kind + '/' + scope + '/' + name) + '</span><span class="h-right">' +
      '<button type="button" class="btn btn-chip sm" data-orv-diff>' + esc(tr('对比上一版')) + '</button>' +
      '</span></div><div class="card-b" data-orv-body>';
    if (errWord) html += '<div class="small faint">' + esc(errWord) + '</div>';
    else {
      const view = ADAPTER_VIEWS.get(adapter.entry) || ADAPTER_VIEWS.get('default');
      html += view(payload, state);
    }
    html += '</div></div></div>';
    el.innerHTML = html;
    const btn = el.querySelector('[data-orv-diff]');
    if (btn) btn.addEventListener('click', async () => {
      state.diff = state.diff === 'prev' ? '' : 'prev';
      btn.textContent = state.diff === 'prev' ? tr('退出对比') : tr('对比上一版');
      await load();
    });
  };
  const load = async () => {
    const slot = el.querySelector('[data-orv-body]');
    if (slot && !slot.dataset.loaded) slot.innerHTML = '<div class="small faint">' + esc(tr('渲染中…')) + '</div>';
    const params = { format: (adapter.formats && adapter.formats[0]) || 'markdown' };
    if (state.diff) params.diff = state.diff;
    const r = await ctx.api.renderObject(kind, scope, name, params);
    if (!r.ok) { paint(null, tr('渲染缺席（') + String(r.error || r.status || '') + tr('）——后端诚实缺席不冒充。')); return; }
    paint(r.data, '');
  };
  paint(null, tr('渲染中…'));
  await load();
}

function slotDatasetMark(el) {
  const slot = el.querySelector('[data-orv-body]');
  if (slot) slot.dataset.loaded = '1';
}

function emptyBoxHtml(title, note) {
  return '<div class="card"><div class="card-b"><div class="small faint">' + esc(title) + '——' + esc(note) + '</div></div></div>';
}
