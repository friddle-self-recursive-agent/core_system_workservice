import test from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom, modalShown } from './helpers/console-dom.mjs';
import { CHAT } from '../src/screens/chat-state.js';
import { mapTranscript } from '../src/screens/chat-nodes.js';
import { renderTranscriptBody } from '../src/screens/chat-views.js';
import { taskDeliverable } from '../src/screens/chat-deliverable.js';
import { openTargetPicker, paintTarget, syncTaskOutput, viewTaskOutput } from '../src/screens/chat-target.js';
import { previewDocument } from '../src/screens/chat-results.js';

const event = { seq: 7, type: 'assistant/task', data: {
  workflow: 'simple-task', run: 11, runStatus: 'converged', completedEvent: 'evt',
  content: [{ type: 'text', text: '运行 #11 已完成。' }],
} };
const [row] = mapTranscript([event]);
const run = { run: 11, workflow: 'simple-task', involved: 'Session/cored/s1', eventId: 'evt', status: 'converged' };
const report = { kind: 'AgentReport', node: 'stats', role: 'report', summary: 'prefix only' };
const apiFor = (artifacts, patch = {}) => ({
  async workflowRunTrace(no) {
    assert.equal(no, 11);
    return { ok: true, data: { run: { ...run, ...patch }, artifacts } };
  },
});
const reply = agentReply => ({ llmSnapshots: [{ node: 'stats', kind: 'service-session', agentReply, response: 'private transcript' }] });
const get = api => taskDeliverable({ api }, 's1', row);
const flush = () => new Promise(resolve => setImmediate(resolve));
function fixture(t, api) {
  const old = { ...CHAT };
  const { app } = consoleDom(t);
  app.innerHTML = '<div data-cc-target-bar></div>';
  Object.assign(CHAT, { view: 'chat', ctx: { api }, sessionId: 's1', readOnly: false, lastNodes: [row], artifact: null,
    destinationTurn: null, target: null, state: null, landing: false });
  t.after(() => Object.assign(CHAT, old));
  return app;
}

test('only typed results from the matching chat and successful attempt can deliver a document', async () => {
  assert.equal(row.completedEvent, 'evt');
  const raw = { kind: 'SessionLog', role: 'raw-session', summary: 'private' };
  const task = { kind: 'NodeResult', role: 'document', summary: JSON.stringify({ title: '统计', content: '# 统计\n共 9 项' }) };
  const document = await get(apiFor([task, raw, report], reply('Summary')));
  assert.deepEqual(document, { format: 'markdown', title: '统计', content: '# 统计\n共 9 项' });
  for (const patch of [{ run: 12 }, { workflow: 'other' }, { status: 'failed' }, { verify: { ok: false } },
    { eventId: 'other' }, { involved: 'Session/cored/different' }, { parentRun: 10 }]) {
    assert.equal(await get(apiFor([task], patch)), undefined);
  }
  for (const patch of [{}, reply(''), reply('blocked\n[decision:blocked]'),
    { llmSnapshots: [{ node: 'stats', agentReply: 'partial', agentReplyTruncated: true }] },
    { llmSnapshots: [{ node: 'stats', agentReply: 'partial', finishReason: 'length' }] }]) {
    assert.equal(await get(apiFor([raw, report], patch)), undefined);
  }
  assert.equal(await get(apiFor([{ ...task, summary: '{"evidence":"partial","evidenceTruncated":true}' }])), undefined);
  const draft = await get(apiFor([report], reply('{"document":{"title":"周报","content":"本周 9 项"}}\n[decision:advance]')));
  assert.deepEqual(draft, { title: '周报', content: '本周 9 项', format: 'markdown' });
  assert.equal(await get(apiFor([report], reply('{"result":{"status":"blocked","document":"不完整"}}'))), undefined);
  const result = await get(apiFor([report], reply('{"result":{"document":{"title":"统计","content":"共 9 项"},"report":"摘要"}}')));
  assert.equal(result.content, '共 9 项');
  assert.equal(result.format, 'markdown');
});

test('Scheme presentation resolves an authorized report object with the document renderer', async t => {
  const api = apiFor([{ kind: 'Metrics', name: 'daily', scope: 'demo' }]);
  api.object = async (...a) => {
    assert.deepEqual(a, ['Metrics', 'demo', 'daily']);
    return { ok: true, data: { content: 'kind: Metrics\nspec:\n  title: 客户统计\n  findings:\n    - 共 9 项' } };
  };
  const app = fixture(t, api);
  CHAT.ctx.store = { kinds: () => [{ name: 'Metrics', presentation: 'report' }] };
  await viewTaskOutput(app, 7);
  const modal = app.querySelector('[data-cc-modal]');
  await modalShown(modal);
  assert.equal(modal.querySelector('h2').textContent, '客户统计');
  assert.match(modal.querySelector('[data-presentation="report"]').textContent, /发现.*共 9 项/s);
  assert.match(app.querySelector('[data-cc-target-bar]').textContent, /交互模式报告交互物客户统计查看报告/);
  modal.querySelector('[data-cc-modal-x]').click();
});

test('fresh task shows only the full final answer once, user can reopen and history stays passive', async t => {
  const api = apiFor([report], reply('# 日报\n共 9 项\n[decision:advance]'));
  const app = fixture(t, api);
  const html = renderTranscriptBody([{ kind:'intent', mode:'task' }, row], { flat: true, interactionBar: true });
  assert.equal(html, '');
  assert.match(renderTranscriptBody([row], { flat: true }), /查看运行/);
  paintTarget(app);
  assert.match(app.textContent, /查看运行/);
  assert.equal(syncTaskOutput(app, 6), 7);
  await flush();
  const modal = app.querySelector('[data-cc-modal]');
  await modalShown(modal);
  assert.match(modal.textContent, /日报.*共 9 项/s);
  assert.doesNotMatch(modal.textContent, /decision|prefix|private|运行 #/);
  modal.querySelector('[data-cc-modal-x]').click();
  await flush();
  syncTaskOutput(app, 7);
  assert.equal(app.querySelector('[data-cc-modal]'), null);
  assert.doesNotMatch(app.textContent, /查看运行/);
  await viewTaskOutput(app, row.seq);
  assert.ok(app.querySelector('[data-cc-modal]'));
  await flush();
  app.querySelector('[data-cc-modal-x]').click();
});

test('restoring a chat resolves the declared Agent output without popping up or polling again', async t => {
  let reads = 0;
  const api = { async workflowRunTrace() {
    reads++;
    return { ok: true, data: {
      run: { ...run, nodes: [{ name: 'stats', outputs: ['Daily'] }] },
      outputPresentations: { Daily: 'report' },
      artifacts: [{ node: 'stats', kind: 'NodeResult', role: 'Daily', summary: '{"title":"指定产物","findings":["9"]}' },
        { node:'helper', kind: 'NodeResult', role: 'document', summary: '辅助文档' }],
    } };
  } };
  const app = fixture(t, api);
  syncTaskOutput(app, null);
  await flush();
  syncTaskOutput(app, 7);
  assert.match(app.textContent, /指定产物查看报告/);
  assert.equal(reads, 1);
  assert.equal(app.querySelector('[data-cc-modal]'), null);
});

test('older intakes restore the exact chat task only, never trigger a popup or a duplicate receipt', async t => {
  const [intake] = mapTranscript([{ ...event, data: { model: 'core-task-channel', workflow: run.workflow, run: 11,
    eventId: 'evt', content: [{ type: 'text', text: '已受理' }] } }]);
  const api = apiFor([report], reply('# 旧报告\n已核验'));
  const app = fixture(t, api);
  CHAT.lastNodes = [intake];
  assert.equal(renderTranscriptBody([intake], { flat: true, interactionBar: true }), '');
  assert.equal(await taskDeliverable({ api }, 's1', { ...intake, taskIntake: 'other' }), undefined);
  assert.equal(await taskDeliverable({ api }, 's1', { ...intake, taskIntake: '' }), undefined);
  syncTaskOutput(app, 0);
  await flush();
  assert.match(app.textContent, /旧报告查看报告/);
  assert.equal(app.querySelector('[data-cc-modal]'), null);
});

test('late task results never open over a different chat or replace its selection', async t => {
  let release;
  const app = fixture(t, { workflowRunTrace: () => new Promise(r => { release = r; }) });
  syncTaskOutput(app, 6);
  CHAT.sessionId = 's2';
  CHAT.lastNodes = [];
  paintTarget(app);
  release(await apiFor([report], reply('previous session')).workflowRunTrace(11));
  await flush();
  assert.equal(app.textContent, '');
  assert.equal(app.querySelector('[data-cc-modal]'), null);
});

test('a document stays above the input. Preview does not navigate, confirmation leads to the editor', async t => {
  const app = fixture(t, {});
  const doc = { title: '日统计', content: '# 日统计\n共 9 项\n\n## 分布\n\n| 类型 | 数量 |\n| --- | --- |\n| 验证 | 9 |' };
  CHAT.lastNodes = [{ kind: 'assistant', seq: 8, text: '重复回执', documentPreview: doc }, { kind: 'turntail', reason: 'completed' }];
  CHAT.ctx.go = () => assert.fail('preview must not navigate');
  paintTarget(app);
  assert.doesNotMatch(renderTranscriptBody(CHAT.lastNodes, { flat: true, interactionBar: true }), /重复回执|chat-receipt/);
  assert.match(app.textContent, /交互模式文档交互物日统计/);
  assert.equal(app.querySelector('.card .btn-ghost[data-cc-target-open] .metadata-tag').textContent, '文档');
  assert.equal(app.querySelector('.chip.warn').textContent, '待确认');
  assert.equal(app.querySelectorAll('.btn-primary').length, 1);
  assert.ok(app.querySelector('.btn-secondary[data-cc-preview-document]'));
  const preview = previewDocument(doc, CHAT.ctx.api, true);
  const modal = app.querySelector('[data-cc-modal]');
  await modalShown(modal);
  assert.match(modal.textContent, /共 9 项/);
  assert.equal(modal.querySelector('a').getAttribute('href'), '#/session/s1/document/8');
  assert.ok(modal.querySelector('[data-md-render] .table-responsive .md-tbl'));
  assert.equal(modal.querySelector('[data-md-render] h1'), null);
  modal.querySelector('[data-cc-modal-x]').click();
  await preview;
  openTargetPicker(app, CHAT.ctx);
  const picker = app.querySelector('[data-cc-modal]');
  await modalShown(picker);
  assert.match(picker.textContent, /交互记录.*日统计/s);
  assert.ok(picker.querySelector('select.form-select'));
  assert.ok(picker.querySelector('input.form-control'));
  picker.querySelector('[data-cc-modal-x]').click();
});
