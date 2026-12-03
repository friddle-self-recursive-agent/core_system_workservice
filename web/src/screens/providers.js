/* providers.js —— Provider 面（能力→Provider→Skill 缓存；provider.md 规则 1/2/8/9）。
 *
 * 2026-11-27 用户裁决「点击任意 Provider 徽章即可弹出 OpenAIProvider 配置抽屉」+
 * 2026-12-03 用户令「provider 做 skill 缓存。按设计」——本屏是那个抽屉的只读展示版：
 *   左：Provider 清单（GET /v1/objects/Provider?scope=global）
 *   右：能力面（auth/config/models/档位映射/任务映射）+ 该 Provider 名下 Skill 缓存
 *       （GET /v1/skills?provider=<name>）
 *
 * 边界（不造第二条写通路）：Provider 变更走人审（规则 1）——本屏不改声明、不建 Provider，
 * 只读展示 + 把人指向「对话 / 对象工作台 apply」这条唯一写路。写面缺席=如实说明，不假装可编辑。
 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import {
  PROVIDERS_ROUTE, providerRowsOf, providerListHtml, providerDetailHtml,
  capabilityOf, skillCacheRowsOf,
} from './providers-model.js';

export { PROVIDERS_ROUTE };

const PROVIDERS_WIRED = new WeakSet();

function screenHtml(body) {
  return '<div class="page-head"><div><h1>' + esc(tr('Provider')) + '</h1>' +
    '<div class="small faint">' +
    esc(tr('外部能力账号包：谁拿钥匙、怎么配、走哪个连接。只读展示；改声明走人审（对话或对象工作台 apply）。')) +
    '</div></div></div>' +
    '<div class="panel" data-provider-body>' + body + '</div>';
}

function layoutHtml(listHtml, detailHtml) {
  return '<div style="display:flex;gap:16px;align-items:flex-start;flex-wrap:wrap">' +
    '<div style="flex:0 0 260px;min-width:220px" data-provider-left>' + listHtml + '</div>' +
    '<div style="flex:1 1 380px;min-width:320px" data-provider-right>' + detailHtml + '</div>' +
    '</div>';
}

/** 页面主体：先骨架→注水；重绘只换 data-provider-body（监听器挂屏根一次）。 */
export function render(el, ctx) {
  el.innerHTML = screenHtml(layoutHtml(
    '<div class="small faint">' + esc(tr('Provider 清单现读中…')) + '</div>',
    '<div class="small faint">' + esc(tr('能力面现读中…')) + '</div>',
  ));
  if (!PROVIDERS_WIRED.has(el)) {
    PROVIDERS_WIRED.add(el);
    el.addEventListener('click', (ev) => {
      const hit = ev.target && ev.target.closest ? ev.target.closest('[data-provider-open],[data-go]') : null;
      if (!hit || !el.contains(hit)) return;
      ev.preventDefault();
      if (hit.hasAttribute('data-go')) {
        const p = hit.getAttribute('data-go');
        if (p && ctx.go) ctx.go(p);
        return;
      }
      const name = hit.getAttribute('data-provider-open');
      if (name) void paint(el, ctx, name);
    });
  }
  void paint(el, ctx, '');
}

async function paint(el, ctx, want) {
  const body = el.querySelector('[data-provider-body]');
  if (!body) return;
  const api = ctx && ctx.api;
  if (!api || typeof api.listObjects !== 'function') {
    body.innerHTML = '<div class="small faint">' + esc(tr('读面未接线（api 缺席）——Provider 面不可用。')) + '</div>';
    return;
  }
  const listRes = await api.listObjects('Provider', 'global');
  if (!listRes || !listRes.ok) {
    body.innerHTML = '<div class="small faint">' +
      esc(tr('Provider 清单读取失败：') + String((listRes && (listRes.error || listRes.status)) || '?')) + '</div>';
    return;
  }
  const rows = providerRowsOf(listRes.data);
  let selected = String(want || '').trim();
  if (!selected && rows.length) selected = rows[0].name;
  if (!selected) {
    body.innerHTML = layoutHtml(providerListHtml(rows, ''), providerDetailHtml(null, null, []));
    return;
  }
  const row = rows.find((r) => r.name === selected) || { name: selected, scope: 'global', rv: 0 };
  const objRes = await api.object('Provider', row.scope, row.name);
  const cap = (objRes && objRes.ok && objRes.data) ? capabilityOf(objRes.data.content) : capabilityOf('');
  let cacheRows = [];
  if (typeof api.skillsOf === 'function') {
    const sk = await api.skillsOf(row.name);
    if (sk && sk.ok) cacheRows = skillCacheRowsOf(sk.data);
  }
  body.innerHTML = layoutHtml(providerListHtml(rows, row.name), providerDetailHtml(row, cap, cacheRows));
}
