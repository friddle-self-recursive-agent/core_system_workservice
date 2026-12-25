import test, { after } from 'node:test';
import { Window } from 'happy-dom';
import { readFileSync } from 'node:fs';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';
// Initialise DOMPurify before importing the Markdown renderer.
const browser = new Window();
globalThis.window = browser;
const { objEditScreenHtml } = await import('../src/screens/objects.js');
const { mountFields } = await import('../src/screens/object-fields.js');
const { sourceSection, bindSource, showDesign } = await import('../src/screens/object-sections.js');
after(() => { delete globalThis.window; browser.close(); });

const ref = { kind: 'Workflow', scope: 'global', name: 'daily-page-audit', rv: 12 };
const yaml = 'kind: Workflow\nspec:\n  title: Audit\n  enabled: false # manual\n';

function mountPage(t) {
  const { app, window } = consoleDom(t);
  app.innerHTML = objEditScreenHtml(ref, yaml, { editable: true }, null, '', '');
  return { app, window };
}

test('the four independent panels keep the working fields separate from original text', t => {
  const { app, window } = mountPage(t);
  const panels = [...app.querySelectorAll('.doc-main > details')];
  assert.deepEqual(panels.map(p => p.querySelector('summary').firstChild.textContent),
    ['设计文档', 'Scheme 原文', 'Scheme 编辑', '相关记录']);
  assert.deepEqual(panels.map(p => p.open), [true, false, true, false]);
  assert.ok(panels.every(p => !p.hasAttribute('name')));
  assert.equal(app.querySelector('[data-run-config]'), null);
  const editor = panels[2].querySelector('[data-of-editor]');
  const get = mountFields(editor, yaml, '', true, () => {});
  const input = editor.querySelector('[aria-label=标题]');
  input.value = 'Revised';
  input.dispatchEvent(new window.Event('input', { bubbles: true }));
  panels[1].open = true;
  panels[2].open = false;
  panels[3].open = true;
  panels[2].open = true;
  assert.ok(panels.every(p => p.open));
  assert.match(get(), /title: "Revised"/);
  assert.equal(panels[1].querySelector('code').textContent, yaml);
});

test('plain text starts in full, preserves indentation and literal markup and can switch to pages', t => {
  const { app, window } = consoleDom(t);
  const long = '  prompt: </code><script>alert(1)</script>' + 'x'.repeat(800);
  const lines = [...Array.from({ length: 24 }, (_, i) => '  # ' + i), long];
  const raw = lines.join('\n') + '\n';
  app.innerHTML = sourceSection(raw, true);
  bindSource(app, raw);
  const find = q => app.querySelector(q);
  const text = () => find('pre').textContent;
  assert.equal(text(), raw);
  assert.equal(find('script'), null);
  assert.ok(find('[data-of-pager]').hidden);
  find('[data-of-full]').click();
  assert.equal(text(), lines.slice(0, 12).join('\n'));
  assert.ok(find('[data-of-prev]').disabled);
  find('[data-of-next]').click();
  assert.equal(text(), lines.slice(12, 24).join('\n'));
  find('select').value = '2';
  find('select').dispatchEvent(new window.Event('change'));
  assert.equal(text(), long);
  assert.ok(find('[data-of-next]').disabled);
  find('[data-of-full]').click();
  assert.equal(text(), raw);
  assert.equal(find('script'), null);
  find('[data-of-full]').click();
  assert.equal(text(), long);
  find('[data-of-prev]').click();
  assert.equal(text(), lines.slice(12, 24).join('\n'));
});

test('inline design uses the exact workflow and scope, resolves Markdown links and labels the generic fallback', async t => {
  const { app } = mountPage(t);
  const host = app.querySelector('.of-design');
  const designDoc = { path: 'workflow-design/global/daily-page-audit.md', repo: 'design', content: '# Audit\n\n[Link](next.md)' };
  const data = { object: { designDoc }, design: { designDoc: { content: '# General' } } };
  const api = { schemeDesignFacet: async (...args) => {
    assert.deepEqual(args, [ref.kind, ref.name, ref.scope]);
    return { data };
  } };
  await showDesign(host, api, ref, () => true);
  assert.match(host.querySelector('article').textContent, /^Audit/);
  assert.equal(host.querySelector('a').getAttribute('href'), '#/designdoc/design/workflow-design%2Fglobal%2Fnext.md');
  delete data.object;
  await showDesign(host, api, ref, () => true);
  assert.equal(host.querySelector('article').textContent.trim(), 'General');
  assert.match(host.querySelector('summary').textContent, /通用设计说明/);
});

test('an unavailable or stale design response cannot remove the other panels', async t => {
  const { app } = mountPage(t);
  const host = app.querySelector('.of-design');
  const api = { schemeDesignFacet: async () => { throw Error('offline'); } };
  await showDesign(host, api, ref, () => false);
  assert.equal(host.querySelector('[aria-busy]').textContent, '读取中…');
  await showDesign(host, api, ref, () => true);
  assert.equal(host.querySelector('button').textContent, '重试');
  assert.ok(app.querySelector('[data-of-editor]'));
  assert.equal(app.querySelector('.of-original code').textContent, yaml);
});

test('design and raw text flow naturally without a nested scroll viewport', t => {
  const { app, window } = mountPage(t);
  const style = document.createElement('style');
  style.textContent = readFileSync(new URL('../styles/console-workspace.css', import.meta.url), 'utf8');
  document.head.append(style);
  const pre = app.querySelector('.of-original pre');
  const css = window.getComputedStyle(pre);
  for (const block of [pre, app.querySelector('[data-of-design]')]) {
    const style = window.getComputedStyle(block);
    assert.ok(!style.maxHeight || style.maxHeight === 'none');
    assert.ok(!style.height || style.height === 'auto');
    assert.ok(!style.overflowY || style.overflowY === 'visible');
  }
  assert.equal(css.boxSizing, 'border-box');
  assert.equal(css.maxWidth, '100%');
  const text = window.getComputedStyle(pre.querySelector('code'));
  assert.equal(text.whiteSpace, 'pre-wrap');
  assert.equal(text.overflowWrap, 'anywhere');
});

test('tracking has a brief slot and compact groups keep empty and unavailable states distinct', async t => {
  const { app } = consoleDom(t);
  const { tracePanelHtml, chainPanelHtml } = await import('../src/screens/objects.js');
  app.innerHTML = objEditScreenHtml(ref, yaml, { editable: true }, null,
    tracePanelHtml({}) + chainPanelHtml({}), '<div data-obj-brief></div>');
  const tracking = app.querySelector('.object-document-tracking');
  assert.ok(tracking.querySelector('[data-panel="obj-brief"] [data-obj-brief]'));
  assert.equal(tracking.querySelectorAll('.of-record').length, 2);
  assert.equal(tracking.querySelectorAll('.card').length, 0);
  assert.equal(tracking.querySelector('.of-unset').open, false);
  assert.equal(tracking.querySelectorAll('[data-chain-row]').length, 5);
  assert.doesNotMatch(tracePanelHtml({}, { text: 'HTTP 503' }), /没有登记|0 条/);
});
