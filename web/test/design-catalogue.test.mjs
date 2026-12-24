import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { Window } from 'happy-dom';
import { bindDesignFilters } from '../src/screens/design-filters.js';
import { designCatalogueHtml, render } from '../src/screens/misc.js';
import { bindDesignNavigation, designFilters, designListRoute, designOrigin,
  rememberDesignPage, saveDesignFilters, withDesignOrigin } from '../src/screens/design-navigation.js';
import { listStateOf } from '../src/core/paged-list.js';

test('design catalogue shows the document title, summary, declared tag and independent filters', () => {
  const html = designCatalogueHtml({
    items: [{
      repo: 'docs', path: 'systems/example/docs/canary.md', title: 'Canary <release>',
      summary: 'Roll out a small batch first.', scope: 'systems/example', system: 'example',
      tags: ['stage:canary'], tagRelevance: { 'stage:canary': 0 },
    }],
    scopeCounts: { global: 1, 'systems/example': 1 }, systemCounts: { example: 1 },
    tagCounts: { 'stage:canary': 1 }, count: 2, hasMore: true, nextCursor: 'page-2',
  }, { scope: 'systems/example', tag: 'stage:canary' });
  assert.match(html, /aria-label="作用域"/);
  assert.match(html, /aria-label="系统"/);
  assert.match(html, /scope=systems%2Fexample&amp;tag=stage%3Acanary" aria-current="page"/);
  assert.match(html, /Canary &lt;release&gt;/);
  assert.match(html, /<p>Roll out a small batch first\.<\/p>/);
  assert.match(html, /data-heat="0" title="stage:canary · 相关性很低"[^>]*>canary<\/a>/);
  assert.match(html, /cursor=page-2/);
});

test('目录使用可换行的文档行，标签保留完整链接和名称，不拆成单字', t => {
  const window = new Window();
  t.after(() => window.close());
  const { document } = window;
  const style = document.createElement('style');
  style.textContent = ['components', 'console-workspace'].map(name =>
    readFileSync(new URL(`../styles/${name}.css`, import.meta.url), 'utf8')).join('\n');
  document.head.append(style);
  const host = document.body.appendChild(document.createElement('main'));
  document.body.className = 'cc-app';
  host.dataset.ddTree = '';
  const long = 'long-name-'.repeat(15);
  host.innerHTML = designCatalogueHtml({ items: [{
    repo: 'docs', path: 'a.md', system: 'sample', tags: ['group:example', '设计待审', 'topic:' + long],
  }] }, { tag: 'group:example' });
  const row = host.querySelector('[data-dd-file]');
  assert.equal(window.getComputedStyle(row).display, 'flex');
  assert.equal(window.getComputedStyle(row.querySelector('.workspace-list-copy > .small')).display, 'block');
  const tags = row.querySelectorAll('.metadata-tag');
  assert.equal(tags.length, 3);
  for (const tag of tags) {
    const css = window.getComputedStyle(tag);
    assert.equal(css.whiteSpace, 'nowrap');
    assert.equal(css.textOverflow, 'ellipsis');
  }
  assert.equal(tags[2].textContent, long);
  assert.ok(tags[2].title.includes('topic:' + long));
  assert.ok(tags[2].href.includes('tag=topic%3A' + long));
  assert.equal(host.querySelector('[data-dd-axis=tag] strong').textContent, 'example');
});

function catalogue(t, filters = {}) {
  const window = new Window();
  const root = window.document.body;
  const calls = [];
  const controller = new window.AbortController();
  root.innerHTML = designCatalogueHtml({
    scopeCounts: { builtin: 33, ...Object.fromEntries(Array.from({ length: 20 }, (_, i) => ['systems/very-long-name-' + i, 20 - i])) },
    systemCounts: { 'apps/<unsafe>': 8 }, tagCounts: { 'stage:beta': 1 },
  }, filters);
  bindDesignFilters(root, { go: route => calls.push(route), signal: controller.signal }, filters);
  t.after(() => { controller.abort(); window.close(); });
  return { root, calls, window };
}

test('标签栏收起后保留筛选、翻页位置和未提交搜索，按用户记住显示偏好', t => {
  const old = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  const storage = new Map();
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: k => storage.get(k) ?? null, setItem: (k, v) => storage.set(k, v), removeItem: k => storage.delete(k),
  } });
  t.after(() => {
    if (old) Object.defineProperty(globalThis, 'localStorage', old);
    else delete globalThis.localStorage;
  });
  const filters = { q: '目标', tag: 'stage:beta', scope: 'global', system: 'demo', cursor: 'p2' };
  saveDesignFilters(filters);
  const { root, calls } = catalogue(t, filters);
  const rail = root.querySelector('.design-tag-rail');
  const close = rail.querySelector('[data-dd-collapse-tags]');
  const open = root.querySelector('[data-dd-expand-tags]');
  root.querySelector('[name=q]').value = 'draft';
  assert.equal(rail.hidden, false);
  assert.equal(open.hidden, true);
  close.click();
  assert.equal(rail.hidden, true);
  assert.equal(open.hidden, false);
  assert.equal(open.getAttribute('aria-expanded'), 'false');
  assert.match(open.textContent, /beta/);
  assert.equal(root.ownerDocument.activeElement, open);
  assert.deepEqual(designFilters({}), filters);
  saveDesignFilters({});
  assert.equal(catalogue(t).root.querySelector('.design-tag-rail').hidden, true);
  storage.set('cc.subject', JSON.stringify({ user: 'another' }));
  assert.equal(catalogue(t).root.querySelector('.design-tag-rail').hidden, false);
  storage.delete('cc.subject');
  open.click();
  assert.equal(rail.hidden, false);
  assert.equal(root.ownerDocument.activeElement, close);
  assert.equal(close.getAttribute('aria-expanded'), 'true');
  assert.equal(rail.querySelector('[aria-current] span').textContent, 'beta');
  assert.equal(root.querySelector('[name=q]').value, 'draft');
  assert.deepEqual(calls, []);
  assert.equal(storage.size, 0);
});

test('all scopes are searchable without horizontal tabs and a selection resets only pagination', t => {
  const { root, calls, window } = catalogue(t, { q: 'before', cursor: 'p2', system: 'apps', tag: 'stage:beta' });
  const box = root.querySelector('[data-dd-axis=scope]');
  assert.equal(root.querySelector('.design-filter-tabs'), null);
  assert.equal(box.querySelectorAll('a').length, 22);
  assert.equal(box.querySelector('small').textContent, '33');
  root.querySelector('[name=q]').value = '  new search ';
  box.open = true;
  const input = box.querySelector('input');
  input.value = 'NAME-19';
  input.dispatchEvent(new window.Event('input'));
  assert.equal(box.querySelectorAll('a:not([hidden])').length, 1);
  input.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
  assert.deepEqual(calls, ['designdoc?q=new+search&system=apps&tag=stage%3Abeta&scope=systems%2Fvery-long-name-19']);
  assert.equal(box.open, false);
});

test('a stale facet can be cleared, labels are escaped, Escape and outside focus close without navigation', t => {
  const { root, calls, window } = catalogue(t, { system: 'gone', scope: 'global', cursor: 'p2' });
  const box = root.querySelector('[data-dd-axis=system]');
  assert.equal(box.querySelector('unsafe'), null);
  assert.equal(box.querySelector('a[aria-current] span').textContent, 'gone');
  assert.equal(box.querySelector('a[aria-current] small').textContent, '0');
  box.open = true;
  const input = box.querySelector('input');
  input.value = 'nonexistent';
  input.dispatchEvent(new window.Event('input'));
  assert.equal(box.querySelector('[role=status]').hidden, false);
  input.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  assert.equal(box.open, false);
  assert.equal(root.ownerDocument.activeElement, box.querySelector('summary'));
  box.open = true;
  root.querySelector('[name=q]').focus();
  assert.equal(box.open, false);
  assert.equal(calls.length, 0);
  box.querySelector('a[data-value=""]').click();
  assert.deepEqual(calls, ['designdoc?scope=global']);
  assert.equal(root.querySelector('.dd-reset').getAttribute('href'), '#/designdoc?all=1');
});

const file = (repo, path = 'same/goal.md') => ({ repo, path });

test('the catalogue remembers applied filters per user, with explicit URLs and clear taking priority', t => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  const storage = new Map();
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true, value: {
      getItem: k => storage.get(k) || null, setItem: (k, v) => storage.set(k, v), removeItem: k => storage.delete(k),
    },
  });
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, 'localStorage', previous);
    else delete globalThis.localStorage;
  });
  const criteria = { q: '目标', scope: 'global', system: 'demo', tag: 'beta', cursor: 'p2' };
  saveDesignFilters(criteria);
  assert.deepEqual(designFilters({}), criteria);
  assert.equal(designFilters({ tag: 'release' }).q, '');
  assert.equal(designOrigin({ section: 'anchor' }), null);
  storage.set('cc.subject', JSON.stringify({ user: 'another' }));
  assert.equal(designFilters({}).tag, '');
  storage.delete('cc.subject');
  const reset = listStateOf(designListRoute({ tag: '' }));
  assert.equal(designFilters(reset).tag, '');
  saveDesignFilters(designFilters(reset));
  assert.equal(designFilters({}).tag, '');
  assert.equal(storage.size, 0);
});

function reader(t, api) {
  const win = new Window();
  const nav = win.document.body.appendChild(win.document.createElement('nav'));
  const routes = [];
  const ctrl = new win.AbortController();
  t.after(() => { ctrl.abort(); win.close(); });
  return { nav, routes, ctrl, ctx: { api, signal: ctrl.signal, go: route => routes.push(route) } };
}

test('page order uses repo plus path, even for duplicates, and switches pages with the original filters', async t => {
  const filters = designFilters({ tag: 'test-A', scope: 'systems/a', q: 'a & b' });
  const data = { items: [file('x'), file('y')], count: 3, hasMore: true, nextCursor: 'p2' };
  rememberDesignPage(filters, data);
  const calls = [];
  const { nav, routes, ctx } = reader(t, { request: async url => {
    calls.push(url);
    return { ok: true, data: { docs: [file('z')], count: 3 } };
  } });
  await bindDesignNavigation(nav, ctx, filters, file('y'));
  assert.match(nav.textContent, /2 \/ 3/);
  const before = nav.querySelector('a').getAttribute('href');
  assert.match(before, /designdoc\/x\/same%2Fgoal.md/);
  assert.deepEqual(designOrigin(listStateOf(before)), filters);
  assert.equal(calls.length, 0);
  nav.querySelector('button').click();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(calls.length, 1);
  assert.match(calls[0], /cursor=p2/);
  assert.doesNotMatch(calls[0], /from=/);
  const next = { ...filters, cursor: 'p2' };
  assert.equal(routes[0], withDesignOrigin('designdoc/z/same%2Fgoal.md', next));
  await bindDesignNavigation(nav, ctx, next, file('z'));
  assert.match(nav.textContent, /3 \/ 3/);
  assert.equal(nav.querySelector('[data-dd-step="1"]').disabled, true);
  nav.querySelector('[data-dd-step="-1"]').click();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(routes[1], withDesignOrigin('designdoc/y/same%2Fgoal.md', filters));
  assert.equal(calls.length, 1);
});

test('opening a deep link reconstructs the current page and finds its predecessor only on request', async t => {
  const filters = designOrigin({ cursor: 'p3', tag: 'test-B' });
  const cursors = [];
  const { nav, routes, ctx } = reader(t, { request: async url => {
    const cursor = listStateOf(url).cursor || '';
    cursors.push(cursor);
    return { ok: true, data: {
      items: [file('repo', cursor + '/first'), file('repo', cursor + '/last')],
      hasMore: cursor !== 'p3', nextCursor: cursor === 'p2' ? 'p3' : 'p2',
    } };
  } });
  await bindDesignNavigation(nav, ctx, filters, file('repo', 'p3/first'));
  assert.match(nav.textContent, /本页 1 \/ 2/);
  assert.deepEqual(cursors, ['p3']);
  nav.querySelector('button').click();
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(cursors, ['p3', '', 'p2']);
  assert.equal(routes[0], 'designdoc/repo/p2%2Flast?cursor=p2&tag=test-B&from=catalog');
});

test('standalone and single document views avoid unrelated neighbours and stale reads', async t => {
  const { nav, ctx, ctrl } = reader(t, { request: async () => {
    ctrl.abort();
    return { ok: true, data: { items: [file('a'), file('b')] } };
  } });
  const filters = designFilters({ tag: 'test-C' });
  rememberDesignPage(filters, { docs: [file('one')] });
  await bindDesignNavigation(nav, ctx, filters, file('one'));
  assert.equal(nav.childElementCount, 0);
  await bindDesignNavigation(nav, ctx, { tag: 'unknown' }, file('a'));
  assert.equal(nav.childElementCount, 0);
});

test('an expired saved position retries the first page once without losing the filters', async t => {
  const win = new Window({ url: 'http://localhost/#/designdoc' });
  const ctrl = new win.AbortController();
  const store = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: win.localStorage });
  t.after(() => {
    ctrl.abort();
    if (store) Object.defineProperty(globalThis, 'localStorage', store);
    else delete globalThis.localStorage;
    win.close();
  });
  saveDesignFilters({ tag: 'beta', cursor: 'expired' });
  const reads = [];
  render(win.document.body, { route: 'designdoc', signal: ctrl.signal, api: {
    request: async url => {
      reads.push(listStateOf(url));
      return reads.length === 1 ? { ok: false, status: 400 } : { ok: true, data: { items: [file('docs')] } };
    },
  } });
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(reads.map(row => [row.cursor || '', row.tag]), [['expired', 'beta'], ['', 'beta']]);
  assert.equal(designFilters({}).cursor, '');
  assert.equal(designFilters({}).tag, 'beta');
  const list = new Window();
  list.document.body.innerHTML = designCatalogueHtml({ items: [file('docs')] }, { cursor: 'p2' });
  assert.equal(list.document.querySelector('[data-list-previous]').getAttribute('href'), '#/designdoc?all=1');
  list.close();
});
