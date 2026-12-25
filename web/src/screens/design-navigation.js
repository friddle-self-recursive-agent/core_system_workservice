import { btn } from '../ui/kit.js';
import { explicitSubjectJson } from '../core/api.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listQuery, listRoute, listStateOf } from '../core/paged-list.js';

const pages = new Map();
// disabled=1：只看已停用文档（停用文档缺省不进目录与搜索——这是找回并恢复它们的入口）。
const keys = ['q', 'cursor', 'scope', 'system_group', 'system', 'tag', 'docType', 'disabled'];

function storageKey(part = 'filters') {
  const user = JSON.parse(explicitSubjectJson() || '{}').user || '';
  return 'cc.design.' + part + ':' + user;
}

// Keep layout preferences independent of filter resets, shared URLs and cursors.
export function tagRailCollapsed() {
  try { return localStorage.getItem(storageKey('tagRailCollapsed')) === '1'; }
  catch { return false; }
}

export function saveTagRailCollapsed(collapsed) {
  try {
    const key = storageKey('tagRailCollapsed');
    if (collapsed) localStorage.setItem(key, '1');
    else localStorage.removeItem(key);
  } catch { /* The in-page toggle also works with storage disabled. */ }
}

// docType/system_group/disabled 只在取值非空时入筛选对象（未启用停用视图时不带 disabled 键——
// 路由、查询与既有调用方看到的筛选形态保持不变）。
function pick(params) {
  return Object.fromEntries(keys.filter(key => !['docType', 'system_group', 'disabled'].includes(key) || params?.[key])
    .map(key => [key, typeof params?.[key] === 'string' ? params[key] : '']));
}

export function designFilters(params = listStateOf()) {
  // Explicit links, including an intentional reset, always win over defaults.
  if (Object.keys(params).length) return pick(params);
  try { return pick(JSON.parse(localStorage.getItem(storageKey()))); }
  catch { return pick(); }
}

export function saveDesignFilters(filters) {
  const criteria = pick(filters);
  try {
    if (Object.values(criteria).some(Boolean)) localStorage.setItem(storageKey(), JSON.stringify(criteria));
    else localStorage.removeItem(storageKey());
  } catch { /* Private browsing still has the URL. */ }
}

export function designListRoute(filters) {
  const route = listRoute('designdoc', filters);
  return route === 'designdoc' ? 'designdoc?all=1' : route;
}

export function designOrigin(params = listStateOf()) {
  const filters = pick(params);
  return params.from === 'catalog' || Object.values(filters).some(Boolean) ? filters : null;
}

export function withDesignOrigin(route, filters = designOrigin()) {
  return filters ? listRoute(route, { ...filters, from: 'catalog' }) : route;
}

export function designDocRoute(file) {
  return 'designdoc/' + [file.repo, file.path].map(encodeURIComponent).join('/');
}

export function designCatalogueQuery(filters) {
  return listQuery('v1/design-docs', { ...filters, view: 'catalog', tree: '1' });
}

function pageKey(filters) {
  return storageKey() + '|' + listRoute('designdoc', pick(filters));
}

function previousPage(filters) {
  if (!filters.cursor) return;
  for (const prior of pages.values()) {
    if (prior.next === filters.cursor && pages.get(pageKey({ ...filters, cursor: prior.cursor })) === prior) return prior;
  }
}

// Preserve the displayed order, without caching document bodies or disclosing
// the IDs of every other document in a shared link.
export function rememberDesignPage(filters, data) {
  const ids = (data.items || data.docs || []).map(designDocRoute);
  const page = { ids, next: data.hasMore ? data.nextCursor || '' : '', cursor: filters.cursor || '', count: data.count };
  // A shared cursor may be in the middle of the list. Never guess its offset.
  const prior = previousPage(filters);
  if (!page.cursor) page.offset = 0;
  else if (!page.next && page.count >= ids.length) page.offset = page.count - ids.length;
  else if (prior?.count === page.count && Number.isInteger(prior?.offset)) page.offset = prior.offset + prior.ids.length;
  const key = pageKey(filters);
  pages.delete(key);
  if (pages.size >= 32) pages.delete(pages.keys().next().value);
  pages.set(key, page);
  return page;
}

async function readPage(ctx, filters) {
  const cached = pages.get(pageKey(filters));
  if (cached) return cached;
  const result = await ctx.api.request(designCatalogueQuery(filters), { signal: ctx.signal });
  if (ctx.signal?.aborted || !result?.ok) return null;
  return rememberDesignPage(filters, result.data || {});
}

async function adjacentPage(ctx, filters, page, forward) {
  if (forward) return readPage(ctx, { ...filters, cursor: page.next });
  const cached = previousPage(filters);
  if (cached) return cached;
  // A shared deep link has no client history. Only walk opaque cursors if the
  // reader explicitly steps backwards across the first item of that page.
  const seen = new Set();
  let cursor = '';
  while (!seen.has(cursor) && !ctx.signal?.aborted) {
    seen.add(cursor);
    const previous = await readPage(ctx, { ...filters, cursor });
    if (!previous?.next) break;
    if (previous.next === page.cursor) return previous;
    cursor = previous.next;
  }
  return null;
}

export async function bindDesignNavigation(nav, ctx, filters, file) {
  const alive = () => nav.isConnected && !ctx.signal?.aborted;
  const unavailable = () => {
    if (alive()) nav.textContent = tr('列表已变化，请返回列表查看');
  };
  try {
    const page = await readPage(ctx, filters);
    if (!alive()) return;
    const index = page?.ids.indexOf(designDocRoute(file)) ?? -1;
    if (index < 0) { unavailable(); return; }
    saveDesignFilters(filters);
    if (page.ids.length === 1 && !page.next && !page.cursor) return;
    const link = (step, label) => {
      const id = page.ids[index + step];
      if (id) return btn(label, {route:withDesignOrigin(id, filters)});
      const more = step > 0 ? page.next : page.cursor;
      return btn(label, {attrs:'data-dd-step="' + step + '"' + (more ? '' : ' disabled')});
    };
    const range = page.offset + page.ids.length <= page.count
      ? (page.offset + index + 1) + ' / ' + page.count
      : (page.next || page.cursor ? tr('本页') + ' ' : '') + (index + 1) + ' / ' + page.ids.length;
    nav.innerHTML = link(-1, '上一篇') + '<span>' + esc(range) + '</span>' + link(1, '下一篇');
    nav.querySelectorAll('button:not(:disabled)').forEach(button => {
      button.addEventListener('click', async () => {
        if (nav.hasAttribute('aria-busy')) return;
        nav.setAttribute('aria-busy', 'true');
        button.disabled = true;
        const forward = button.dataset.ddStep === '1';
        const target = await adjacentPage(ctx, filters, page, forward).catch(() => null);
        if (!alive()) return;
        nav.removeAttribute('aria-busy');
        const id = target?.ids.at(forward ? 0 : -1);
        if (!id || target.cursor === page.cursor) { unavailable(); return; }
        ctx.go(withDesignOrigin(id, { ...filters, cursor: target.cursor }));
      });
    });
  } catch { unavailable(); }
}
