import test from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom, modalShown } from './helpers/console-dom.mjs';
import { previewRoute, previewFiles, readPreview } from '../src/screens/chat-document-change.js';
import { previewDocument } from '../src/screens/chat-results.js';
import { CHAT, LAST } from '../src/screens/chat-state.js';
import { render } from '../src/screens/designdoc-edit.js';

const primary = 'systems/demo/docs/main.md';
const secondary = 'systems/demo/docs/references/main.md';
const ref = 'DesignDoc/example/';
const doc = { title: '修订稿', ref: ref + primary, content: '# 新稿', baseSha: 'a85e06f2',
  related: [{ ref: ref + secondary, content: '# 附件' }] };
const sessionId = 'chat-1';
const route = 'designdoc/example/' + encodeURIComponent(primary) + '/edit?draftSession=chat-1&draftSeq=7';
const ok = data => ({ ok: true, data });
const tick = () => new Promise(resolve => setImmediate(resolve));

test('chat and historical baseline metadata open the standard editor without putting text in the URL', t => {
  const before = { ...CHAT }, last = { ...LAST };
  t.after(() => { Object.assign(CHAT, before); Object.assign(LAST, last); });
  const routes = [];
  Object.assign(CHAT, { ctx: { go: r => routes.push(r) }, sessionId, readOnly: false, state: {},
    lastNodes: [{ seq: 7, kind: 'assistant', documentPreview: doc }] });
  previewDocument(doc);
  assert.deepEqual(routes, [route]);
  const content = '# 草稿\n\n**状态**：待审。\n**基线**：`' + ref + primary + ' @ a85e06f2`（保留原文）\n\n# 正文';
  assert.equal(previewRoute(sessionId, 7, { content }), route);
  assert.equal(previewFiles({ content })[0].baseSha, doc.baseSha);
  for (const bad of [
    { content: '引用 ' + ref + primary }, { content: '```md\n' + content + '\n```' },
    { content: content + '\n基线：' + ref + secondary }, { ...doc, ref: ref + '../x.md' },
    { ...doc, related: [doc] }, { ...doc, related: [{ ref: 'DesignDoc/other/b.md', content: 'x' }] },
  ]) assert.equal(previewRoute(sessionId, 7, bad), 'session/chat-1/document/7');
});

function transcript(draft = doc) {
  return { sessionId, events: [draft, { ...draft, content: '后续回复' }].map((documentPreview, i) =>
    ({ type: 'assistant/message', seq: 7 + i, data: { documentPreview } })) };
}

test('draft lookup checks session identity, current permission and the exact reply', async () => {
  const read = (state, seq = '7') => readPreview({ api: { request: async p =>
    ok(p.endsWith('/state') ? state : transcript()) } }, sessionId, seq);
  assert.equal((await read({ sessionId })).node.documentPreview.content, '# 新稿');
  await assert.rejects(read({ sessionId, archived: true }), /只读/);
  await assert.rejects(read({ sessionId: 'another' }), /找不到/);
  await assert.rejects(read({ sessionId }, '1'), /找不到/);
});

async function editor(t, { draft = doc, stored, path = primary, missing = false, waitForSession } = {}) {
  const { app, window } = consoleDom(t);
  t.mock.method(globalThis, 'setInterval', () => 0);
  const oldLocation = Object.getOwnPropertyDescriptor(globalThis, 'location');
  Object.defineProperty(globalThis, 'location', { configurable: true, value: window.location });
  t.after(() => {
    if (oldLocation) Object.defineProperty(globalThis, 'location', oldLocation);
    else delete globalThis.location;
  });
  window.location.hash = '#/' + route;
  const writes = [];
  const controller = new AbortController();
  const api = {
    designDoc: async (repo, path) => missing && path === secondary ? { ok: false, status: 403 } :
      ok({ repo, path, sha: 'a85e06f2abcdef', content: '---\ndocType: Goal\n---\n\n原文' }),
    designDraft: async (repo, path) => stored && path === primary ?
      ok({ repo, path, updatedAt: 'v1', content: stored }) : { ok: false, status: 404 },
    request: async (url, options) => {
      if (options?.method === 'POST' || options?.method === 'DELETE') {
        writes.push({ url, body: options.body });
        return ok({ updatedAt: 'v2' });
      }
      if (url.endsWith('/state')) await waitForSession;
      return ok(url.endsWith('/state') ? { sessionId } : transcript(draft));
    },
  };
  render(app, { params: { repo: 'example', path }, signal: controller.signal, api });
  await tick();
  const get = s => app.querySelector(s);
  return { app, window, writes, get, source: get('[data-dc-source]'), controller };
}

test('same-named tabs keep separate buffers, source metadata and save only the edited file', async t => {
  const { app, window, get, source, writes, controller } = await editor(t);
  assert.equal(get('[data-dde-manual]').hidden, false);
  assert.equal(get('[data-set-current]'), null);
  assert.equal(source.value, '---\ndocType: Goal\n---\n\n# 新稿');
  const tabs = [...app.querySelectorAll('[role="tablist"] [role="tab"]')];
  assert.deepEqual(tabs.map(a => a.textContent), ['main.md', 'main.md']);
  assert.deepEqual(tabs.map(a => a.title), [primary, secondary]);
  tabs[0].dispatchEvent(new window.KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
  assert.equal(tabs[1].getAttribute('aria-selected'), 'true');
  assert.match(source.value, /# 附件$/);
  assert.equal(get('.dh-sub').textContent, 'example/' + secondary);
  source.value = '人工编辑';
  source.dispatchEvent(new Event('input'));
  tabs[0].click();
  assert.match(source.value, /# 新稿$/);
  tabs[1].click();
  assert.equal(source.value, '人工编辑');
  controller.abort();
  await tick();
  assert.equal(writes.length, 1);
  assert.equal(writes[0].url, 'v1/design-docs/draft');
  assert.equal(writes[0].body.path, secondary);
  assert.equal(writes[0].body.content, '人工编辑');
});

test('existing draft is retained unless the user compares and loads, which still does not write', async t => {
  const { get, source, writes, controller } = await editor(t, { stored: '我的草稿' });
  assert.equal(source.value, '我的草稿');
  assert.equal(get('[data-set-conflict]').hidden, false);
  get('[data-set-import]').click();
  await tick();
  await modalShown(get('[data-cc-modal]'));
  assert.match(get('.diff').textContent, /我的草稿/);
  const closed = new Promise(resolve => get('[data-cc-modal]').addEventListener('hidden.bs.modal', resolve, { once: true }));
  get('[data-cc-modal-ok]').click();
  await closed;
  await tick();
  assert.match(source.value, /新稿/);
  controller.abort();
  await tick();
  assert.deepEqual(writes, []);
});

test('the main compare action reviews the imported draft without sending another message or saving', async t => {
  const { get, writes } = await editor(t, { draft: { ...doc, related: [] } });
  assert.equal(get('[data-dc-preview]').disabled, false);
  get('[data-dc-preview]').click();
  await tick();
  await modalShown(get('.dc-review'));
  assert.match(get('.dc-review .diff').textContent, /新稿/);
  get('[data-dc-dismiss]').click();
  await tick();
  assert.deepEqual(writes, []);
});

test('a stale source version requires comparison before loading', async t => {
  const { source, get, writes } = await editor(t, { draft: { ...doc, baseSha: '1234567' } });
  assert.match(get('[data-set-reason]').textContent, /版本已变化/);
  assert.match(source.value, /原文$/);
  assert.deepEqual(writes, []);
});

for (const [name, config] of [['a changed destination', { path: 'another.md' }], ['an unreadable related file', { missing: true }]]) {
  test(name + ' never stages a partial document set', async t => {
    const { get, source, writes } = await editor(t, config);
    assert.match(get('[data-set-msg]').textContent, /不匹配|无法关联/);
    assert.match(source.value, /原文$/);
    assert.deepEqual(writes, []);
  });
}

test('returning to chat while a draft is loading leaves the next screen untouched', async t => {
  let release;
  const waitForSession = new Promise(resolve => { release = resolve; });
  const { app, controller, writes } = await editor(t, { waitForSession });
  controller.abort();
  app.textContent = '会话';
  release();
  await tick();
  assert.equal(app.textContent, '会话');
  assert.deepEqual(writes, []);
});
