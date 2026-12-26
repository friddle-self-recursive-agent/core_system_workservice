import test from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';
import { checkPreview, applyPreview, editablePreview } from '../src/screens/chat-document-change.js';
import { previewDocument } from '../src/screens/chat-results.js';
import { render } from '../src/screens/chat-document-apply.js';
import { paintTarget } from '../src/screens/chat-target.js';
import { CHAT, LAST } from '../src/screens/chat-state.js';

const draft = { title: '示例', content: '# 示例\n\n新的正文' };
const input = { sessionId: 'conversation', previewSeq: 7, operation: 'create', repo: 'example',
  path: 'docs/test.md', docType: 'Rule', content: draft.content };
const ok = data => ({ ok: true, data });
const tick = () => new Promise(resolve => setImmediate(resolve));

function fixture() {
  const posts = [];
  const api = {
    designDocs: async () => ok({ repos: [{ name: 'example' }, { name: 'cored-builtin' }] }),
    designDoc: async () => ok({ content: '---\nparentRef: docs/top.md\n---\n\n旧正文', sha: 'base' }),
    async request(path, options) {
      if (path === 'v1/scheme/docTypes') return ok({ docTypes: [{ name: 'Rule' }, { name: 'Log', category: 'runtime' }] });
      assert.equal(path, 'v1/design-docs/apply');
      assert.equal(options.method, 'POST');
      posts.push(options.body);
      const { dryRun, repo, path: file, previewSeq, baseSha } = options.body;
      return ok({ dryRun, previewSeq, resource: 'DesignDoc/' + repo + '/' + file,
        action: dryRun ? 'dry-run' : baseSha ? 'update' : 'create', sha: dryRun ? baseSha : 'new' });
    },
  };
  return { posts, api };
}

test('draft validation is read-only and pins the reviewed target, content and version', async () => {
  const { api, posts } = fixture();
  const source = { ...input };
  const checked = await checkPreview(api, source);
  assert.equal(posts.length, 1);
  assert.deepEqual(posts[0], { repo: 'example', path: 'docs/test.md', baseSha: '',
    fieldManager: 'console:chat', sessionId: 'conversation', previewSeq: 7,
    content: '---\ndocType: "Rule"\n---\n\n' + draft.content, dryRun: true });
  source.path = 'different.md';
  source.content = 'changed';
  assert.ok(Object.isFrozen(checked.payload));
  await applyPreview(api, checked);
  assert.deepEqual(posts[1], { ...posts[0], dryRun: false, designConfirmed: true });
  const update = await checkPreview(api, { ...source, operation: 'update' });
  assert.equal(update.payload.baseSha, 'base');
  assert.equal(update.payload.content, '---\nparentRef: docs/top.md\n---\n\nchanged');
  const explicit = '---\ndocType: Goal\n---\nbody';
  assert.equal((await checkPreview(api, { ...input, content: explicit })).payload.content, explicit);
});

test('malformed destinations, read-only originals and invalid receipts never enable confirmation', async () => {
  const { api, posts } = fixture();
  for (const invalid of [{ path: '../a.md' }, { repo: 'cored-builtin' }, { path: '/docs/a.md' },
    { path: 'settings.yaml' }, { previewSeq: 0 }, { sessionId: '' }, { content: '---\ntitle: x\n---\n ' }]) {
    await assert.rejects(checkPreview(api, { ...input, ...invalid }));
  }
  api.designDoc = async () => ok({ content: 'example', sha: 'base', readOnly: true });
  await assert.rejects(checkPreview(api, { ...input, operation: 'update' }), /只读/);
  assert.equal(posts.length, 0);
  const receipt = { resource: 'DesignDoc/example/docs/test.md', action: 'dry-run', sha: '', dryRun: true, previewSeq: 7 };
  for (const invalid of [{ resource: 'other' }, { sha: 'old' }, { dryRun: false }, { previewSeq: 8 }, { action: 'noop' }]) {
    api.request = async () => ok({ ...receipt, ...invalid });
    await assert.rejects(checkPreview(api, input), /校验回执/);
  }
});

test('read-only and mode-restricted sessions cannot start an Apply', () => {
  const mode = { name: 'chat-edit', enabled: true, capabilities: { 'doc-edit': true } };
  const session = { sessionId: 'a', state: { chatMode: { modes: [mode] } } };
  assert.equal(editablePreview(session), true);
  assert.equal(editablePreview({ ...session, readOnly: true }), false);
  assert.equal(editablePreview({ ...session, state: { chatMode: { fixed: 'chat', modes: [mode] } } }), false);
  assert.equal(editablePreview({ ...session, state: { chatMode: { fixed: 'chat-edit', modes: [mode] } } }), true);
  assert.equal(editablePreview({ ...session, state: { chatMode: { modes: [mode, { name: 'doc-edit', enabled: true, capabilities: { 'doc-edit': true } }] } } }), true);
  mode.capabilities = { 'doc-edit': false };
  assert.equal(editablePreview(session), false);
});

test('reopened chat draft can be corrected and rechecked after a conflict, then applied only once', async t => {
  const { app } = consoleDom(t);
  const { api, posts } = fixture();
  const original = { ...CHAT }, last = { ...LAST };
  t.after(() => { Object.assign(CHAT, original); Object.assign(LAST, last); });
  Object.assign(CHAT, { sessionId: input.sessionId, lastNodes: [{ kind: 'assistant', seq: 7, documentPreview: draft }] });
  const get = selector => app.querySelector(selector);
  const click = async name => { get('[data-preview-' + name + ']').click(); await tick(); };
  const routes = [];
  CHAT.ctx = { go: route => routes.push(route) };
  previewDocument(draft, api);
  assert.deepEqual(routes, ['session/conversation/document/7']);
  assert.equal(get('[data-cc-modal-x]'), null);
  assert.equal(get('[data-preview-apply]'), null);
  const originalRequest = api.request;
  const sessionId = input.sessionId;
  const events = [{ seq: 7, type: 'assistant/message', data: { documentPreview: draft } }];
  api.request = async (path, opts) => path.startsWith('v1/chat/sessions/') ? ok({ sessionId, events }) : originalRequest(path, opts);
  await render(app, { api, params: { id: sessionId, seq: '7' } });
  assert.match(app.textContent, /文档 \/ 全局/);
  const fields = get('form').elements;
  assert.equal(fields.repo.value, 'example');
  assert.equal(fields.docType.options.length, 2);
  fields.path.value = input.path;
  fields.content.value = '<iframe src="x"></iframe>';
  assert.equal(posts.length, 0);
  await click('check');
  assert.equal(get('iframe'), null);
  assert.match(get('.diff').textContent, /<iframe/);
  await click('edit');
  fields.content.value = '修订后';
  await click('check');
  const request = api.request;
  api.request = async () => ({ ok: false, status: 409, data: { current: 'other' } });
  await click('apply');
  assert.equal(get('[data-preview-apply]'), null);
  assert.match(get('[role=alert]').textContent, /路径已存在/);
  assert.equal(fields.content.value, '修订后');
  fields.path.value = 'docs/new.md';
  api.request = request;
  await click('check');
  const apply = get('[data-preview-apply]');
  apply.click();
  apply.click();
  await tick();
  assert.equal(posts.filter(p => !p.dryRun).length, 1);
  assert.equal(posts.at(-1).path, 'docs/new.md');
  assert.equal(posts.at(-1).content, '修订后');
  assert.equal(get('.chat-preview-actions a').getAttribute('href'), '#/designdoc/example/docs%2Fnew.md');
  assert.equal(get('[data-preview-apply]'), null);
});

test('a completed document has a scoped editor shortcut for this turn only', t => {
  const { app } = consoleDom(t);
  const original = { ...CHAT };
  t.after(() => Object.assign(CHAT, original));
  app.innerHTML = '<div data-cc-target-bar></div>';
  const reply = { kind: 'assistant', seq: 9, documentPreview: { ...draft, kind: 'Doc', scope: 'global' } };
  const tail = { kind: 'turntail', reason: 'completed' };
  Object.assign(CHAT, { sessionId: 'a/b', state: null, target: null, lastNodes: [reply, tail] });
  paintTarget(app);
  const link = app.querySelector('[data-cc-document-intent]');
  assert.equal(link.textContent, '确认');
  assert.ok(app.textContent.includes(draft.title));
  assert.equal(link.getAttribute('href'), '#/session/a%2Fb/document/9');
  assert.equal(CHAT.target, null);
  CHAT.lastNodes.push({ kind: 'assistant', run: 23 }, tail);
  paintTarget(app);
  assert.equal(app.querySelector('[data-cc-document-intent]'), null);
});

test('latest draft link resolves older previews but never treats a source document as writable', async t => {
  const { app } = consoleDom(t);
  const { api, posts } = fixture();
  const original = { ...LAST };
  t.after(() => Object.assign(LAST, original));
  const req = api.request, id = 'sample';
  const message = (seq, documentPreview) => ({ seq, type: 'assistant/message', data: { documentPreview } });
  const events = [message(1, { title: '示例策略', content: '- **类型**：Rule（参考）\n# 正文' }),
    message(3, { title: '检索原文', path: 'not-a-draft.md', repo: 'example' })];
  api.request = async (path, opts) => path.startsWith('v1/chat/sessions/') ?
    ok({ sessionId: id, events, chatMode: { scope: 'global' } }) : req(path, opts);
  await render(app, { api, params: { id, seq: 'latest' } });
  const fields = app.querySelector('form').elements;
  assert.equal(fields.docType.value, 'Rule');
  assert.equal(fields.path.value, 'rule/示例策略.md');
  fields.content.value = '手工修改';
  await render(app, { api, params: { id, seq: 'latest' } });
  assert.equal(app.querySelector('textarea').value, '手工修改');
  await render(app, { api, params: { id, seq: '3' } });
  assert.equal(app.querySelector('form'), null);
  assert.equal(posts.length, 0);
});
