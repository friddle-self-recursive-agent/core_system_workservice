import { test } from 'node:test';
import assert from 'node:assert/strict';
import { CHAT } from '../src/screens/chat-state.js';
import { applyModelOf, applyProgress, applyViewHtml, confirmApply, readApplyFiles } from '../src/screens/chat-apply.js';
import { enter } from '../src/library/motion.js';
import { normalizeMetric } from '../src/screens/magpie-metric-status.js';

function fixture(t) {
  const model = applyModelOf({ items: ['a.md', 'b.md'].map(path => ({
    path, repo: 'demo', draft: { present: true }, status: 'review',
  })) }, 'session');
  const diffs = Object.fromEntries(model.files.map(f => [f.key, {
    next: f.path, head: { sha: 'original' }, updatedAt: 'draft-1', old: '', lines: [],
  }]));
  const a = { model, diffs, activeKey: model.files[0].key, edits: {} };
  const el = { querySelector: () => null };
  const prev = { ...CHAT };
  Object.assign(CHAT, { el, sessionId:'session', state: { policy: { plan: { designApply: 'direct' } } }, apply:a, editTarget:null });
  t.after(() => Object.assign(CHAT, prev));
  return { a, el, b: model.files[1].key };
}

test('Apply waits for every draft, keeps missing files visible and blocks partial writes', async t => {
  const { a, b, el } = fixture(t);
  delete a.diffs[b];
  let writes = 0;
  const ctx = { api:{ request: () => { writes++; } } };
  assert.equal(applyProgress(a).ready, false);
  assert.match(applyViewHtml(a.model, a.diffs), /data-cc-apply-ok[^>]*disabled/);
  await confirmApply(el, ctx);
  a.diffs[b] = { error: 'unavailable' };
  assert.match(applyViewHtml(a.model, a.diffs), /data-cc-apply-reload/);
  await confirmApply(el, ctx);
  assert.equal(writes, 0);
});

test('Confirm locks synchronously and retries only failed files', async t => {
  const { a, el } = fixture(t);
  const writes = [];
  const ctx = { api:{ request: async (_, {body}) => {
    writes.push(body.path);
    return { ok: writes.length !== 2, status: writes.length === 2 ? 503 : 200 };
  } } };
  await Promise.all([confirmApply(el, ctx), confirmApply(el, ctx)]);
  assert.deepEqual(writes, ['a.md', 'b.md']);
  assert.equal(applyProgress(a).done, 1);
  assert.equal(a.busy, false);
  await confirmApply(el, ctx);
  assert.deepEqual(writes, ['a.md', 'b.md', 'b.md']);
  assert.equal(CHAT.apply, null);
});

test('Conflicts require a new read and explicit confirmation using the updated version', async t => {
  const { a, b, el } = fixture(t);
  const writes = [];
  const ctx = { api: {
    request: async (_, {body}) => { writes.push(body); return { ok: writes.length !== 2, status: 409 }; },
    designDoc: async () => ({ ok:true, data:{ sha:'new', content:'new base' } }),
    draft: async () => ({ ok:true, data:{ updatedAt:'draft-2', content:'edited' } }),
  } };
  await confirmApply(el, ctx);
  assert.ok(a.diffs[b].error);
  await confirmApply(el, ctx);
  await readApplyFiles(el, ctx, a, applyProgress(a).unreadable);
  assert.equal(writes.length, 2);
  await confirmApply(el, ctx);
  assert.equal(writes[2].path, 'b.md');
  assert.equal(writes[2].baseSha, 'new');
  assert.equal(writes[2].expectedDraftAt, 'draft-2');
});

test('A changed session stops the rest of the original batch', async t => {
  const { el } = fixture(t);
  let count = 0;
  await confirmApply(el, {api:{request: async () => {
    count++; CHAT.sessionId = 'another'; return {ok:true};
  }}});
  assert.equal(count, 1);
});

test('Reduced motion skips the entrance effect', t => {
  const media = globalThis.matchMedia;
  t.after(() => { if (media) globalThis.matchMedia = media; else delete globalThis.matchMedia; });
  globalThis.matchMedia = () => ({matches:true});
  enter({animate: () => assert.fail('unexpected animation')});
});

test('Gateway authentication errors do not pass upstream detail into the page', () => {
  const r = normalizeMetric({ok:false,status:502,error:'HTTP 401: upstream private detail'});
  assert.match(r.reason, /鉴权/);
  assert.doesNotMatch(r.reason, /private detail/);
});

test('Design draft reads preserve the literal global repository name', async t => {
  const { createApi } = await import('../src/core/api.js');
  const seen = [];
  t.mock.method(globalThis, 'fetch', async url => {
    seen.push(String(url));
    return new Response('{"content":"draft"}', {status:200});
  });
  const api = createApi();
  await api.draft('DesignDoc', 'a/b.md', 'global');
  await api.draft('Task', 'example', 'global');
  assert.deepEqual(seen, ['/v1/drafts/DesignDoc/a%2Fb.md?scope=global', '/v1/drafts/Task/example']);
});

test('Metrics prefetch coalesces identical requests and isolates API clients', async () => {
  const { warmMetrics } = await import('../src/screens/workflow-metrics.js');
  let calls = 0;
  const request = async () => { calls++; return { ok:true, data:{workflows:[]} }; };
  const api = {request};
  warmMetrics(api);
  warmMetrics(api);
  await new Promise(resolve => setImmediate(resolve));
  warmMetrics(api);
  warmMetrics({request});
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(calls, 2);
});

test('Apply includes all files beyond the activity feed preview and merges repeated paths', () => {
  const items = Array.from({length:27}, (_,i) => ({repo:'demo',path:i%26+'.md',draft:{present:true}}));
  assert.equal(applyModelOf({items},'demo').files.length, 26);
});

test('Task selection joins a single preview, starts events immediately and never reuses it on refresh', async () => {
  const { prepareTaskRead, loadTaskDetail } = await import('../src/screens/task-reads.js');
  let finish;
  const paths = [];
  const api = {
    request(path) {
      paths.push(path);
      return new Promise(resolve => { finish = resolve; });
    },
    async events(limit, params) { paths.push(params.involved); return { ok: true }; },
  };
  const id = 'global/task 1';
  prepareTaskRead(api, id);
  prepareTaskRead(api, id);
  const { detail, events } = loadTaskDetail(api, id);
  assert.deepEqual(paths, ['v1/tasks/global/task%201', 'Task/global/task 1']);
  assert.equal((await events).ok, true);
  finish({ ok: true, data: { name: 'task 1' } });
  assert.equal((await detail).data.name, 'task 1');
  const refresh = loadTaskDetail(api, id);
  assert.equal(paths.length, 4);
  finish({ ok: false, status: 404 });
  assert.equal((await refresh.detail).status, 404);
});

test('Failed or mismatched task previews do not hide the requested task', async () => {
  const { prepareTaskRead, loadTaskDetail } = await import('../src/screens/task-reads.js');
  const paths = [];
  const api = { async request(path) { paths.push(path); return { ok: paths.length !== 1, data: path }; } };
  prepareTaskRead(api, 'global/a');
  await new Promise(resolve => setImmediate(resolve));
  assert.equal((await loadTaskDetail(api, 'global/a').detail).ok, true);
  prepareTaskRead(api, 'global/a');
  assert.equal((await loadTaskDetail(api, 'global/b').detail).data, 'v1/tasks/global/b');
});

async function approvalPreview(name, face) {
  const { hydrateApprovalDetail } = await import('../src/screens/approvals.js');
  const draft = { kind: 'DesignDoc', name, scope: 'global', reasonRef: 'chat:sc-source' };
  const body = '<script>unsafe</script>\n' + 'body\n'.repeat(40) + 'draft end';
  const reads = [];
  const api = {
    async draft(...args) { reads.push(args); return { ok: true, data: { ...draft, updatedAt: 'v1', content: body } }; },
    async designDoc(...args) { reads.push(args); return face; },
    async object() { return { ok: false }; },
  };
  const button = { disabled:true };
  const box = { innerHTML:'', querySelector: () => ({ addEventListener() {} }) };
  const root = {
    querySelectorAll: () => [],
    querySelector: selector => selector.startsWith('[data-apdiff') ? box : selector.startsWith('[data-ap-approve') ? button : null,
  };
  hydrateApprovalDetail({api}, {kind:'draft', draft}, root);
  await new Promise(resolve => setImmediate(resolve));
  return { button, html: box.innerHTML, reads };
}

test('Unbound chat designs show the complete draft and source without guessing a file', async () => {
  const { button, html, reads } = await approvalPreview('topic');
  assert.deepEqual(reads, [['DesignDoc', 'topic', 'global']]);
  assert.match(html, /session\/sc-source/);
  assert.match(html, /draft end/);
  assert.doesNotMatch(html, /<script>|批准即创建/);
  assert.equal(button.disabled, true);
});

test('Design review requires readable original and stable versions, with complete text beyond diff preview', async () => {
  const valid = { sha:'rev', content:'old\n'.repeat(40) + 'original end' };
  const view = await approvalPreview('rules/a.md', {ok:true, data:valid});
  assert.deepEqual(view.reads[1], ['global','rules/a.md']);
  assert.match(view.html, /original end/);
  assert.match(view.html, /draft end/);
  assert.doesNotMatch(view.html, /<script>/);
  assert.equal(view.button.disabled, false);
  for (const face of [{ok:false,status:403}, {ok:false,status:404}, {ok:true,data:{sha:'rev'}},
    {ok:true,data:{content:'old'}}, {ok:true,data:{...valid,readOnly:true}}]) {
    const blocked = await approvalPreview('rules/a.md', face);
    assert.equal(blocked.button.disabled, true);
    assert.match(blocked.html, /draft end/);
  }
});

test('New DesignDoc draft with an explicit empty baseSha is approvable as a creation', async () => {
  const { hydrateApprovalDetail } = await import('../src/screens/approvals.js');
  const draft = { kind: 'DesignDoc', name: 'systems/demo/docs/providers.md', scope: 'public', baseSha: '', updatedAt: 'v1', reasonRef: 'run/1' };
  const api = {
    async draft() { return { ok: true, data: { ...draft, content: '---\ntitle: New\n---\n# New\nbody\n' } }; },
    async designDoc() { return { ok: false, status: 404 }; },
    async object() { return { ok: false, status: 404 }; },
  };
  const button = { disabled: true };
  const box = { innerHTML: '', querySelector: () => ({ addEventListener() {} }) };
  const root = {
    querySelectorAll: () => [],
    querySelector: (selector) => selector.startsWith('[data-apdiff') ? box : selector.startsWith('[data-ap-approve') ? button : null,
  };
  hydrateApprovalDetail({ api }, { kind: 'draft', draft }, root);
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(button.disabled, false);
  assert.match(box.innerHTML, /新增文档/);
  assert.match(box.innerHTML, /草稿全文/);
});

test('Approval full original and draft text use the Markdown display box without template frontmatter', async () => {
  const { hydrateApprovalDetail } = await import('../src/screens/approvals.js');
  const draft = { kind: 'DesignDoc', name: 'docs/acceptance.md', scope: 'global', updatedAt: 'v1',
    content: '---\ntitle: 模板标题\nsystem: demo\n---\n# 验收报告\n\n**重点** 内容\n\n- 草稿项\n' };
  const face = { ok: true, data: { sha: 'rev',
    content: '---\ntitle: 旧标题\n---\n# 原验收\n\n- 原文项\n' } };
  const api = {
    async draft() { return { ok: true, data: draft }; },
    async designDoc() { return face; },
    async object() { return { ok: false, status: 404 }; },
  };
  const box = { innerHTML: '', querySelector: () => null };
  const root = { querySelectorAll: () => [],
    querySelector: selector => selector.startsWith('[data-apdiff') ? box : null };
  hydrateApprovalDetail({ api }, { kind: 'draft', draft }, root);
  await new Promise(resolve => setImmediate(resolve));
  const html = box.innerHTML;
  assert.match(html, /class="[^"]*ap-doc-body[^"]*"[^>]*data-md-render="1"/);
  assert.match(html, /<h1[^>]*>验收报告<\/h1>/);
  assert.match(html, /<strong>重点<\/strong>/);
  assert.match(html, /<h1[^>]*>原验收<\/h1>/);
  const fullTexts = [...html.matchAll(/<details data-approval-text[\s\S]*?<\/details>/g)].map(m => m[0]);
  assert.equal(fullTexts.length, 2);
  for (const part of fullTexts) assert.doesNotMatch(part, /模板标题|旧标题|system: demo/);
  assert.doesNotMatch(html, /<pre class="pre-line">/);
});
