import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { after, test } from 'node:test';
import { Window } from 'happy-dom';
import { bindDesignLinks } from '../src/render/design-links.js';
import { formatRuleLists } from '../src/render/design-rules.js';

// Initialise DOMPurify with a window so these tests use Marked, including its
// distinct markup for lists with and without blank lines between items.
const browser = new Window();
globalThis.window = browser;
const { designPreviewHtml } = await import('../src/screens/design-preview.js');
const { rawDisclosure } = await import('../src/render/md.js');
after(() => { delete globalThis.window; browser.close(); });

test('the shared raw view wraps within its parent even without the reader stylesheet', t => {
  const doc = browser.document;
  const style = doc.createElement('style');
  style.textContent = readFileSync(new URL('../styles/components.css', import.meta.url), 'utf8');
  const host = doc.createElement('div');
  host.className = 'cc-app';
  doc.head.append(style);
  doc.body.append(host);
  t.after(() => { host.remove(); style.remove(); });
  const source = '# 原文\n\n  ' + 'long_path_'.repeat(250) + '\n';
  host.innerHTML = rawDisclosure('查看 Markdown 原文', source);
  host.querySelector('details').open = true;
  const pre = host.querySelector('pre');
  const css = browser.getComputedStyle(pre);
  assert.equal(css.boxSizing, 'border-box');
  assert.equal(css.maxWidth, '100%');
  assert.equal(css.whiteSpace, 'pre-wrap');
  assert.equal(css.overflowWrap, 'anywhere');
  assert.equal(pre.textContent, source);
});

function preview(body, { reader = true, type = 'Rule' } = {}) {
  const content = '---\ndocType: ' + type + '\n---\n# Document\n\n' + body;
  const root = browser.document.createElement('div');
  root.innerHTML = designPreviewHtml({ content }, { reader });
  const article = root.querySelector('article');
  formatRuleLists(article);
  return article;
}

test('loose rule lists separate titles, modes and sources and keep sanitised inline Markdown', () => {
  const article = preview([
    '- id: R-ONE',
    '  rule: Keep `code` and **emphasis**.',
    '  source: [notes](./notes.md)',
    '',
    '- id: R-TWO（只读权限）',
    '  rule: Allow access.',
    '  mode: human',
    '  source: `src/example.js`',
  ].join('\n'));
  assert.ok(article.classList.contains('markdown-body'));
  assert.doesNotMatch(article.textContent, /docType/);
  const items = article.querySelectorAll('.design-rules > li');
  assert.equal(items.length, 2);
  assert.equal(items[0].querySelector('.design-rule-id').textContent, 'R-ONE');
  assert.equal(items[0].querySelectorAll('.design-rule-mode').length, 0);
  assert.equal(items[0].querySelector('.design-rule-body code').textContent, 'code');
  assert.equal(items[0].querySelector('.design-rule-body strong').textContent, 'emphasis');
  bindDesignLinks(article, 'core', 'docs/rule.md');
  assert.equal(items[0].querySelector('.design-rule-source a').getAttribute('href'), '#/designdoc/core/docs%2Fnotes.md');
  assert.equal(items[1].querySelector('.design-rule-title').textContent, '只读权限');
  assert.equal(items[1].querySelector('.design-rule-mode').textContent, '模式 · human');
  assert.equal(items[1].querySelector('.design-rule-source code').textContent, 'src/example.js');
});

test('tight rules use text nodes for escaped titles and body content', () => {
  const article = preview('- id: R-1 (&lt;img&gt;)\n  rule: &lt;b&gt;\n- id: R-2\n  rule: second');
  assert.equal(article.querySelectorAll('.design-rule-body').length, 2);
  assert.equal(article.querySelector('.design-rule-title').textContent, '<img>');
  assert.equal(article.querySelector('.design-rule-body').textContent, '<b>');
  assert.equal(article.querySelectorAll('img, b').length, 0);
});

test('mixed lists, nested lists and duplicate or extra fields keep their original markup', () => {
  for (const tail of ['\n- unrelated', '\n  - nested', '\n  rule: second', '\n  extra: note']) {
    const article = preview('- id: R-1\n  rule: first' + tail);
    assert.equal(article.querySelectorAll('.design-rules').length, 0);
    assert.match(article.textContent, /rule: first/);
    assert.ok(article.textContent.includes(tail.split(' ').at(-1)));
  }
});

test('ordinary documents and embedded previews do not reformat rule-like text', () => {
  const sample = '- id: R-1\n  rule: first';
  for (const options of [{ type: 'Guide' }, { reader: false }]) {
    const article = preview(sample, options);
    assert.equal(article.classList.contains('markdown-body'), options.reader !== false);
    assert.equal(article.querySelectorAll('.design-rules').length, 0);
    assert.match(article.textContent, /id: R-1/);
  }
});
