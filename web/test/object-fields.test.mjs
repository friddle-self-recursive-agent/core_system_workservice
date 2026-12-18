import test from 'node:test';
import assert from 'node:assert/strict';
import { parse } from 'yaml';
import { consoleDom, modalShown } from './helpers/console-dom.mjs';
import { fieldModel, patchFields, fieldsShell, mountFields, validateDeclaration } from '../src/screens/object-fields.js';
import { declarationDiff, openDeclarationDialog } from '../src/screens/object-apply-dialog.js';
import { objEditScreenHtml, objChatScreenHtml, objSessionModelOf, saveObjectChange, editabilityOf } from '../src/screens/objects.js';
import { buildEditPrompt } from '../src/screens/doc-chat.js';
import { chatEditRoute } from '../src/screens/settings-scheme-view.js';
import { applyAckBodyHtml } from '../src/screens/objects-create-gate.js';

const ref = { kind: 'Workflow', name: 'demo', scope: 'systems/east', rv: 8 };
const value = { apiVersion: 'core/v1', kind: 'Workflow',
  metadata: { scope: ref.scope, name: ref.name, resourceVersion: 8 },
  spec: { title: 'Test', enabled: false, phases: [{ name: 'Check', timeout: 10, prompt: 'original' }],
    transitions: [{ from: 'Check', to: 'Done' }] }, status: { phase: 'Ready' } };
const base = JSON.stringify(value);
const next = base.replace('Test', 'Run');
const field = (model, key) => model.fields.find(f => f.path.join('.') === key);

test('compact JSON can be edited by section, retaining typed values, paths and unsaved changes', t => {
  const { app, window } = consoleDom(t);
  app.innerHTML = fieldsShell(true);
  const get = mountFields(app, base, '', true, () => {});
  const input = (title, text) => {
    const el = app.querySelector('[aria-label="' + title + '"]');
    el.value = text;
    el.dispatchEvent(new window.Event('input', { bubbles: true }));
  };
  input('标题', 'Title "quoted"');
  app.querySelector('[role=switch]').click();
  const open = title => [...app.querySelectorAll('nav button')].find(b => b.textContent.startsWith(title)).click();
  open('阶段');
  assert.match(app.querySelector('summary').textContent, /Check/);
  input('超时', '25');
  input('提示词', 'hello\nworld');
  open('基本信息');
  assert.equal(app.querySelector('[aria-label=标题]').value, 'Title "quoted"');
  const updated = JSON.parse(get());
  assert.deepEqual(updated.spec.phases[0], { name: 'Check', timeout: 25, prompt: 'hello\nworld' });
  assert.equal(updated.spec.enabled, true);
  assert.deepEqual(updated.metadata, value.metadata);
  assert.deepEqual(updated.status, value.status);
  open('元数据');
  assert.equal(app.querySelector('[data-of-section] input'), null);
  app.querySelector('[data-of-reset]').click();
  assert.equal(get(), base);
});

test('source edits preserve comments and block values including colons and newlines', () => {
  const raw = 'kind: Workflow\nspec:\n  title: 你好 # note\n  prompt: | # keep\n    a\n    b\n  list: [1, 2, 3]\n';
  const m = fieldModel(raw);
  const output = patchFields(m, new Map([[field(m, 'spec.title').id, 'false'], [field(m, 'spec.prompt').id, 'key: value\n# test']]));
  assert.deepEqual(parse(output).spec, { title: 'false', prompt: 'key: value\n# test', list: [1,2,3] });
  assert.match(output, /# note/);
  assert.match(output, /# keep/);
  assert.match(output, /list: \[1, 2, 3\]/);
  assert.throws(() => patchFields(m, new Map([[field(m, 'kind').id, 'Other']])));
});

test('markdown and frontmatter can be edited without losing the boundary or document text', () => {
  const source = '---\ntitle: Old\n---\n# text\n';
  const m = fieldModel(source, 'frontmatter');
  const output = patchFields(m, new Map([[field(m, 'title').id,'New'], [0, '# changed\n']]));
  assert.equal(output, '---\ntitle: "New"\n---\n# changed\n');
  assert.throws(() => validateDeclaration(ref, source, '# no fields', 'frontmatter'));
  const prose = fieldModel('# text\n', 'markdown');
  assert.equal(patchFields(prose, new Map([[0, 'New document']])), 'New document');
});

test('paste rejects invalid syntax, a different identity, stale version and missing configuration', () => {
  for (const bad of ['', 'spec: [', '---\na: 1\n---\nb: 2', 'kind: Workflow\nkind: Agent',
    base.replace('Workflow', 'Goal'), base.replace('demo', 'another'), base.replace('east', 'west'),
    base.replace('":8', '":7'), JSON.stringify({ ...value, spec: undefined })]) {
    assert.throws(() => validateDeclaration(ref, base, bad), bad);
  }
  validateDeclaration(ref, base, next);
  assert.doesNotMatch(declarationDiff(base, base.replace('Test','</textarea><script>')), /<script>/);
});

test('chat edit uses a reloadable encoded route and never prints the generated instruction or source in the user bubble', () => {
  const path = chatEditRoute({ ...ref, name: 'demo #1+2' });
  assert.equal(path, 'chat_edit?kind=Workflow&scope=systems%2Feast&name=demo+%231%2B2');
  const session = objSessionModelOf([{ kind: 'user', text: buildEditPrompt(ref, base, 'change title') }], base);
  const html = objChatScreenHtml(ref, session, 'obj', 'obj/edit');
  assert.match(html, /change title/);
  assert.doesNotMatch(html, /原文如下|修改意图：|apiVersion|doc-collab/);
  const locked = objEditScreenHtml(ref, base, editabilityOf(ref, base.replace('"enabled":false','"immutable":true')), session);
  assert.doesNotMatch(locked, /data-of-review|data-of-open|data-obj-chat-edit|data-of-direct/);
});

test('modal previews without writes, requires design ack, applies once and supports cancel', async t => {
  const { app } = consoleDom(t);
  const calls = [];
  let success;
  const opts = {
    ref, original: base, content: () => base, paste: true, ack: applyAckBodyHtml(ref.kind),
    save: async (source, ack) => { calls.push({ source, ack }); return { ok: true }; },
    saved: result => { success = result; },
  };
  await openDeclarationDialog(opts);
  await modalShown(app.querySelector('[data-cc-modal]'));
  const get = s => app.querySelector(s);
  get('[data-of-load]').click();
  assert.equal(get('textarea').value, base);
  get('textarea').value = 'a: [';
  get('[data-of-next]').click();
  assert.ok(get('[role=alert]').textContent);
  get('textarea').value = next;
  get('[data-of-next]').click();
  assert.equal(get('[data-of-next]').disabled, true);
  assert.match(get('.of-diff').textContent, /Run/);
  get('[data-of-back]').click();
  assert.equal(get('textarea').value, next);
  get('[data-of-next]').click();
  get('[data-of-cancel]').click();
  assert.equal(calls.length, 0);
  await openDeclarationDialog({ ...opts, paste: false, content: () => next });
  await modalShown(get('[data-cc-modal]'));
  get('[data-apply-designack]').click();
  const ok = get('[data-of-next]');
  ok.click(); ok.click();
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(calls, [{ source: next, ack: true }]);
  assert.equal(success?.ok, true);
});

test('manual and chat changes respect draft base revision and conflict responses, without blind retry', async () => {
  const calls = [];
  const ctx = { api: {
    apply: async payload => { calls.push(payload); return { ok: false, status: 409 }; },
    saveDraft: async payload => { calls.push(payload); return { ok: true }; },
  } };
  await assert.rejects(saveObjectChange(ctx, ref, true, next, 7, true), /版本/);
  await assert.rejects(saveObjectChange(ctx, ref, true, next, 8, false), /设计文档/);
  assert.equal(calls.length, 0);
  await assert.rejects(saveObjectChange(ctx, ref, true, next, 8, true), /版本/);
  assert.equal(calls.length, 2);
  assert.equal(calls[0].baseResourceVersion, 8);
  assert.equal(calls[0].content, next);
  assert.equal(calls[1].fromDraft, true);
  assert.equal(calls[1].designAck, true);
  ctx.api.apply = async payload => ({ ok: true, data: payload });
  const ok = await saveObjectChange(ctx, ref, false, next, 8, true);
  assert.equal(ok.data.resourceVersion, 8);
  assert.equal(ok.data.content, next);
});

test('long menus expose a compact selector and disambiguate transitions sharing endpoints', t => {
  const { app, window } = consoleDom(t);
  app.innerHTML = fieldsShell(true);
  const extra = { services: {}, approval: {}, triggers: {}, transitions: [
    { from: 'Run', on: 'done', to: 'End' }, { from: 'Run', on: 'skip', to: 'End' },
  ] };
  mountFields(app, JSON.stringify({ ...value, spec: { ...value.spec, ...extra } }), '', true);
  const menu = app.querySelector('select');
  menu.value = [...menu.options].find(o => o.textContent.includes('流转规则')).value;
  menu.dispatchEvent(new window.Event('change', { bubbles: true }));
  const summaries = app.querySelectorAll('summary');
  assert.match(summaries[0].textContent, /done/);
  assert.match(summaries[1].textContent, /skip/);
});

test('chat_edit loads the requested object and generates a reviewable document suggestion without applying', async t => {
  const { window, app } = consoleDom(t);
  const { renderChatEdit } = await import('../src/screens/objects.js');
  const controller = new AbortController();
  const old = globalThis.location;
  t.after(() => {
    controller.abort();
    if (old === undefined) delete globalThis.location;
    else globalThis.location = old;
  });
  globalThis.location = { hash: '#/' + chatEditRoute(ref) };
  const requests = [];
  const events = [];
  const draft = 'kind: Workflow\nmetadata: { name: demo, scope: systems/east }\nspec: { title: New }';
  const fences = String.fromCharCode(96).repeat(3);
  window.__CC = { chatFaces: {
    create: async () => ({ status: 200, data: { sessionId: 'example' } }),
    send: async () => { throw Error('expected document suggestion channel'); },
    suggestDocument: async (sid, text) => {
      requests.push({ sid, text });
      events.push({ type: 'user/message', data: { source: { kind: 'user' }, content: [{ type: 'text', text }] } },
        { type: 'assistant/message', data: { content: [{ type: 'text', text: fences + 'yaml\n' + draft + '\n' + fences }] } });
      return { status: 200 };
    },
    transcript: async () => ({ status: 200, data: { events } }),
    state: async () => ({ status: 200, data: { running: false } }),
  } };
  await renderChatEdit(app, {
    signal: controller.signal, store: { objects: () => [] },
    api: { object: async (kind, scope, name) => {
      assert.deepEqual([kind, scope, name], [ref.kind, ref.scope, ref.name]);
      return { ok: true, data: { content: base, resourceVersion: ref.rv } };
    } },
  });
  app.querySelector('textarea').value = 'change the title';
  app.querySelector('[data-objs-send]').click();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(requests.length, 1);
  assert.equal(requests[0].sid, 'example');
  assert.ok(requests[0].text.includes(base));
  assert.match(app.querySelector('[data-objs-transcript]').textContent, /change the title/);
  assert.doesNotMatch(app.querySelector('[data-objs-transcript]').textContent, /apiVersion/);
  assert.ok(app.querySelector('[data-objs-apply]'));
});

test('single sections skip redundant navigation and multiple sections label the active panel', t => {
  const { app } = consoleDom(t);
  app.innerHTML = fieldsShell(true);
  mountFields(app, '# Example\n\nText', 'markdown', true);
  assert.equal(app.querySelector('nav').hidden, true);
  assert.equal(app.querySelectorAll('[data-of-group]').length, 0);
  assert.equal(app.querySelectorAll('[data-of-section] textarea').length, 1);
  app.innerHTML = fieldsShell(false);
  mountFields(app, base, '', false);
  const groups = app.querySelectorAll('[data-of-group]');
  assert.ok(groups.length > 1);
  groups[1].click();
  const current = app.querySelector('nav [aria-current=true] span').textContent;
  assert.equal(app.querySelector('[data-of-section]').getAttribute('aria-label'), current);
});
