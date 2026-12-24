import { test } from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom, modalShown } from './helpers/console-dom.mjs';
import { runActionsHtml, performRunAction } from '../src/screens/run-actions.js';
import { isApprovalGate, runStatusWord } from '../src/screens/run-identity.js';
import { workflowNodesHtml } from '../src/screens/workflow-run-detail.js';
import { listScreen } from '../src/screens/workflow-list-screen.js';

const turn = () => new Promise(resolve => setImmediate(resolve));
const failed = { run: 71, status: 'failed', workflow: 'report', controls: ['resume', 'fork'] };

test('Run actions follow server capabilities and a fork navigates to the new run', async t => {
  const { app } = consoleDom(t);
  assert.equal(runActionsHtml({ ...failed, controls: [] }), '');
  app.innerHTML = runActionsHtml(failed);
  assert.ok(app.querySelector('[data-run-action="resume"]'));
  assert.equal(app.querySelector('[data-run-action="pause"]'), null);
  const calls = [];
  const ctx = { api: { triggerWorkflow: async (wf, body) => {
    calls.push([wf, body]);
    return { ok: true, data: { run: 72, status: 'queued' } };
  } }, go: route => calls.push(route) };
  const button = app.querySelector('[data-run-action="fork"]');
  const action = performRunAction(button, failed, ctx, () => assert.fail('unnecessary refresh'));
  await performRunAction(button, failed, ctx, () => assert.fail('double click'));
  await modalShown(app.querySelector('[data-cc-modal]'));
  app.querySelector('[data-cc-modal-ok]').click();
  await action;
  assert.deepEqual(calls, [['report', { forkRun: 71 }], 'wf/report/r/72']);
});

test('pause hides approval actions and retry leaves past rejection in the log only', t => {
  const { app } = consoleDom(t);
  const run = { ...failed, phase: 'AwaitingApproval', status: 'paused',
    nodes: [{ name: 'confirm', phase: 'AwaitingApproval' }],
    history: [{ from: 'AwaitingApproval', to: 'Failed', on: 'ApprovalRejected' },
      {from: 'Failed', to: 'AwaitingApproval', on: 'operator-retry'},
      {from: 'AwaitingApproval', to: 'AwaitingApproval', on: 'operator-pause'}] };
  assert.equal(isApprovalGate(run), false);
  assert.equal(isApprovalGate({...run, status: 'suspended'}), true);
  app.innerHTML = workflowNodesHtml(run, {events: [], artifacts: []}, {}, new Map(), { events: () => [] }, '', '');
  assert.equal(app.querySelector('.run-node-status').textContent, runStatusWord(run));
  assert.notEqual(runStatusWord({...run, status:'queued'}), 'queued');
});

test('Run status filter goes to the server before pagination', async t => {
  const { app, window } = consoleDom(t);
  const controller = new window.AbortController();
  t.after(() => controller.abort());
  const queries = [];
  listScreen(app, { signal: controller.signal, store: { runs: () => [], refs: () => [] }, api: {
    async workflows() {return {ok:true,data:{workflows:[]}};},
    async workflowRunsPage(opts) {
      queries.push(opts);
      return { ok:true, data:{ runs:[failed], total:1, pages:1, page:1, workflowCounts:{report:1} } };
    },
  } });
  await turn();
  const form = app.querySelector('[data-wf-dimensions]');
  form.elements.namedItem('status').value = 'failed';
  form.dispatchEvent(new window.Event('submit',{ bubbles:true,cancelable:true }));
  await turn();
  assert.equal(queries.at(-1).status, 'failed');
  assert.equal(queries.at(-1).page, 1);
  assert.ok(app.querySelector('[data-run-action="resume"]'));
});
