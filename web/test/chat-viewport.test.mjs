import { test } from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';
import { render } from '../src/screens/chat.js';
import { CHAT } from '../src/screens/chat-state.js';
import { mountDocEdits } from '../src/screens/chat-apply.js';

const flush = () => new Promise(resolve => setImmediate(resolve));

test('session keeps the context rail optional and draft review outside the transcript', async t => {
  const { app, window } = consoleDom(t);
  const state = { ...CHAT };
  t.after(() => {
    clearInterval(CHAT.timer);
    Object.assign(CHAT, state);
  });
  const view = window.document.createElement('div');
  view.className = 'view';
  app.append(view);
  const get = name => view.querySelector('[data-cc-' + name + ']');
  const items = [];
  const writes = [];
  const api = {
    async request(path, options) {
      if (options?.method && options.method !== 'GET') writes.push(path);
      return path.endsWith('/doc-edits') ? { ok: true, data: { items } } : { ok: false };
    },
    async designDoc() { return { ok: true, data: { content: 'old' } }; },
    async draft() { return { ok: true, data: { content: 'updated' } }; },
  };
  const ctx = { store: { tasks: () => [], events: () => [], subscribe() {} }, route: 'session', params: { id: 'fixture-session' }, api };
  window.__CC_CONSOLE_CTX__ = ctx;
  const empty = async () => ({ status: 200, data: { items: [], events: [] } });
  window.__CC = { chatFaces: { sessions: empty, state: empty, send: empty, transcript: empty } };
  render(view, ctx);
  await flush();
  const panel = get('right');
  const toggle = get('context-toggle');
  const text = get('text');
  const review = get('review-drafts');
  assert.ok(panel.hidden);
  assert.equal(toggle.getAttribute('aria-expanded'), 'false');
  assert.equal(toggle.getAttribute('aria-controls'), panel.id);
  text.value = 'unsent message';
  toggle.click();
  assert.equal(panel.hidden, false);
  assert.equal(toggle.getAttribute('aria-expanded'), 'true');
  panel.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  assert.ok(panel.hidden);
  assert.equal(window.document.activeElement, toggle);
  toggle.click();
  panel.querySelector('[data-cc-context-close]').click();
  assert.ok(panel.hidden);
  assert.equal(get('saved-draft'), null);
  assert.equal(get('target-bar').nextElementSibling, get('composer'));
  assert.equal(get('target-open').textContent, '');
  assert.ok(get('target-open').querySelector('svg'));
  for (const control of [review, text, get('send'), get('target-bar')]) {
    assert.ok(control.closest('.chat-dock'));
    assert.equal(control.closest('.chat-stream-area'), null);
  }
  assert.ok(review.hidden);
  items.push({ path: 'docs/guide.md', repo: 'core_design', status: 'review', draft: { present: true } });
  await mountDocEdits(view, ctx, ctx.params.id);
  assert.equal(review.hidden, false);
  review.click();
  await flush();
  assert.ok(!get('apply-slot').hidden);
  assert.ok(get('apply-main').textContent.includes('updated'));
  assert.deepEqual(writes, []);
  get('apply-back').click();
  assert.ok(get('apply-slot').hidden);
  assert.equal(text.value, 'unsent message');
  items.length = 0;
  await mountDocEdits(view, ctx, ctx.params.id);
  assert.ok(review.hidden);
});
