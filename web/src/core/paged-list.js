import { btn } from '../ui/kit.js';
import { esc } from './format.js';
import { t as tr } from './i18n.js';

const priorByList = new Map();

export function listQuery(path, filters, limit = 20) {
  const query = new URLSearchParams({ limit: String(limit) });
  Object.entries(filters || {}).forEach(([key, value]) => {
    if (value != null && value !== '') query.set(key, String(value));
  });
  return path + '?' + query.toString();
}

export function listStateOf(hash = globalThis.location?.hash || '') {
  const index = hash.indexOf('?');
  return Object.fromEntries(new URLSearchParams(index < 0 ? '' : hash.slice(index + 1)));
}

export function listRoute(route, filters) {
  const query = new URLSearchParams();
  Object.entries(filters || {}).forEach(([key, value]) => {
    if (value != null && value !== '') query.set(key, String(value));
  });
  return route + (query.size ? '?' + query.toString() : '');
}

export function pageLinks(route, filters, response, cursorKey = 'cursor') {
  const { [cursorKey]: cursor = '', ...criteria } = filters || {};
  const base = listRoute(route, criteria);
  let prior = priorByList.get(base);
  if (!prior) {
    prior = new Map();
    if (priorByList.size >= 32) priorByList.delete(priorByList.keys().next().value);
    priorByList.set(base, prior);
  }
  const next = response?.hasMore ? response.nextCursor : '';
  if (next && next !== cursor) {
    if (prior.size >= 80) prior.delete(prior.keys().next().value);
    prior.set(next, cursor);
  }
  return {
    previous: cursor ? listRoute(route, { ...criteria, [cursorKey]: prior.get(cursor) || '' }) : '',
    previousLabel: cursor && !prior.has(cursor) ? tr('回到第一页') : tr('上一页'),
    next: next ? listRoute(route, { ...criteria, [cursorKey]: next }) : '',
  };
}

export function listPagerHtml(route, filters, response, cursorKey) {
  const links = pageLinks(route, filters, response, cursorKey);
  if (!links.previous && !links.next) return '';
  const link = (to, label, attr) => btn(label, to ? { route: to, attrs: attr } : { attrs: 'disabled' });
  return '<nav class="obj-pager" aria-label="' + esc(tr('列表分页')) + '" data-list-pager>' +
    link(links.previous, links.previousLabel, 'data-list-previous') + ' ' +
    link(links.next, tr('下一页'), 'data-list-next') + '</nav>';
}
