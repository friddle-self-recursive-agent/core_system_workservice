import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listRoute } from '../core/paged-list.js';

export const levelName = name => name === 'core' ? 'sys' : name;
const enc = encodeURIComponent;
const pageURL = page => {
  try {
    const url = new URL(page.ref);
    if (/^https?:$/.test(url.protocol) && !url.username && !url.password) return url.href;
  } catch { /* no navigation for a malformed reference */ }
  return '';
};

export function workbenches(tree, data) {
  const sections = tree.map(item => ({ ...item, items: [...item.items] }));
  for (const scope of data?.scopes || []) {
    const level = levelName(scope.name);
    const route = 'scope/' + enc(scope.name);
    let sec = sections.find(s => s.level === level);
    if (!sec) {
      sec = { level, label: scope.label || scope.name, icon: '▦', home: route, items: [] };
      sections.push(sec);
    }
    sec.items.push([route, '系统分组', '▦']);
    // A management system is not a single-page declaration.
    if (scope.systemPage) {
      const found = pagesOf(data, scope.name).filter(p => p.system + '/' + p.name === scope.systemPage);
      if (found.length === 1) sec.single = found[0];
    }
    const menu = pageMenu(data, scope.name);
    if (menu && !sec.single) {
      const welcome = sec.items.findIndex(item => item[0] === 'home');
      sec.items.splice(welcome < 0 ? sec.items.length : welcome + 1, 0, menu);
    }
  }
  return sections;
}
export function pagesOf(data, scope) {
  return Object.entries(data?.systems || {}).flatMap(([system, item]) =>
    item.scopes.includes(scope) ? (item.pages || []).flatMap(page => {
      const url = pageURL(page);
      const scopes = [...(page.scopes || []), page.scope].filter(Boolean);
      if (!url || (scopes.length && !scopes.includes(scope))) return [];
      // The page itself must opt in to this scope, including on deep links.
      const embed = page.fio_embed === true && scopes.includes(scope);
      const route = ['scope', scope, system, page.name].map(enc).join('/');
      return [{ ...page, system, url, route, embed }];
    }) : []);
}
function link(page, title, forceExternal = false) {
  const attrs = page.embed && !forceExternal ? 'href="#/' + esc(page.route) + '"' :
    'target="_blank" rel="noopener noreferrer" href="' + esc(page.url) + '"';
  return '<a ' + attrs + '>' + esc(title) + (page.embed && !forceExternal ? '' : ' ↗') + '</a>';
}
export function pageMenu(data, scope) {
  const pages = pagesOf(data, scope).filter(p => p.embed);
  if (!pages.length && scope !== 'core') return null;
  return {
    label: '系统页面', icon: '▤', foldKey: 'pages/' + scope,
    empty: '暂无内嵌页面',
    items: pages.map(p => {
      const repeated = pages.some(other => other !== p && other.name === p.name);
      return [p.route, repeated ? p.system + ' · ' + p.name : p.name, '▥'];
    }),
  };
}
export function groupedSystems(data, scope = '') {
  const entries = Object.entries(data?.systems || {}).filter(([, item]) => !scope || item.scopes.includes(scope));
  const groups = new Map();
  for (const [system, item] of entries.sort(([a], [b]) => a.localeCompare(b))) {
    const group = item.system_group || tr('未分组');
    if (!groups.has(group)) groups.set(group, []);
    const pages = scope ? pagesOf({ systems: { [system]: item } }, scope) :
      item.scopes.flatMap(sc => pagesOf({ systems: { [system]: item } }, sc));
    const links = [...new Map(pages.map(p => [p.name + p.url, p])).values()].map(p => link(p, p.name)).join(' ');
    const to = listRoute('designdoc', { scope, system });
    groups.get(group).push('<li><a href="#/' + esc(to) + '">' + esc(system) + '</a><small>' +
      esc(item.scopes.join(' · ')) + '</small>' + links + '</li>');
  }
  return '<div class="system-groups">' + [...groups].sort(([a], [b]) => a.localeCompare(b))
    .map(([group, rows]) => '<details open><summary>' + esc(group) + ' <small>' + rows.length +
      '</small></summary><ul>' + rows.join('') + '</ul></details>').join('') + '</div>';
}
export function renderFacet(el, ctx) {
  const { scope, system, page } = ctx.params;
  const data = ctx.systemFacets;
  if (!data) { el.textContent = tr('正在加载…'); return; }
  const view = data.scopes.find(s => s.name === scope);
  if (!view) { el.textContent = tr('没有匹配项'); return; }
  const active = pagesOf(data, scope).find(p => p.system === system && p.name === page && p.embed);
  if (active?.adapter === 'sybran-kol-contract' && system === active.adapter) {
    el.textContent = tr('正在加载…');
    return import('./kol-observation.js').then(({ renderKOL }) => {
      if (!ctx.signal?.aborted) return renderKOL(el, ctx, active);
    }).catch(() => {
      if (!ctx.signal?.aborted) el.textContent = tr('观测页加载失败，请刷新重试。');
    });
  }
  const body = active ? '<p>' + link(active, active.system + ' · ' + active.name, true) + '</p>' +
    '<iframe class="system-frame" referrerpolicy="no-referrer" sandbox="allow-forms allow-scripts" title="' +
    esc(active.name) + '" src="' + esc(active.url) + '"></iframe>' : groupedSystems(data, scope);
  el.innerHTML = '<div class="view-inner workspace-page"><h1>' + esc(view.label || scope) +
    '</h1><a href="#/designdoc?scope=' + enc(scope) + '">' + esc(tr('设计文档')) + '</a>' + body + '</div>';
}
