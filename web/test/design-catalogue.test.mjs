import assert from 'node:assert/strict';
import test from 'node:test';
import { Window } from 'happy-dom';
import { bindDesignFilters } from '../src/screens/design-filters.js';
import { designCatalogueHtml } from '../src/screens/misc.js';

test('design catalogue shows the document title, summary, declared tag and independent filters', () => {
  const html = designCatalogueHtml({
    items: [{
      repo: 'docs', path: 'systems/example/docs/canary.md', title: 'Canary <release>',
      summary: 'Roll out a small batch first.', scope: 'systems/example', system: 'example',
      tags: ['stage:canary'],
    }],
    scopeCounts: { global: 1, 'systems/example': 1 }, systemCounts: { example: 1 },
    tagCounts: { 'stage:canary': 1 }, count: 2, hasMore: true, nextCursor: 'page-2',
  }, { scope: 'systems/example', tag: 'stage:canary' });
  assert.match(html, /aria-label="作用域"/);
  assert.match(html, /aria-label="系统"/);
  assert.match(html, /scope=systems%2Fexample&amp;tag=stage%3Acanary" aria-current="page"/);
  assert.match(html, /Canary &lt;release&gt;/);
  assert.match(html, /<p>Roll out a small batch first\.<\/p>/);
  assert.match(html, /title="stage:canary"[^>]*>canary<\/a>/);
  assert.match(html, /cursor=page-2/);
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
  assert.equal(root.querySelector('.dd-reset').getAttribute('href'), '#/designdoc');
});
