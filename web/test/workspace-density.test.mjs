import { test } from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';
import { wfRunRowHtml } from '../src/screens/workflow-runs-ui.js';

test('the responsive run row preserves long names, reference suffixes, timing labels and actions', t => {
  const { app } = consoleDom(t);
  const workflow = 'workspace-density-acceptance-long-workflow';
  const title = '核验高密度工作流运行列表中需要完整显示的任务名 <test> & #1234';
  const involved = 'Issue/global/long-identifier-with-an-important-suffix-9876';
  app.innerHTML = '<table><tbody>' + wfRunRowHtml({
    workflow, run: 1234, title, involved, status: 'failed', failureEvidence: 'check me',
  }) + '</tbody></table>';
  const row = app.querySelector('tr');
  assert.equal(row.querySelectorAll('td').length, 7);
  assert.equal(row.querySelector('[data-run-title]').textContent, title);
  assert.ok(row.children[1].textContent.includes(workflow));
  assert.equal(row.querySelector('.wf-run-refs').textContent, '…'+involved.slice(-31));
  assert.equal(row.querySelectorAll('td[data-label]').length, 2);
  assert.ok(row.querySelector('.wf-run-tools [data-wf-run-del="1234"][data-nogo]'));
  assert.ok(row.querySelector('[data-wf-fail-evidence][data-nogo]'));
  assert.equal(row.querySelector('test'), null);
});

test('run search keeps visible workflow and status labels after server results arrive', async t => {
  const { app, window } = consoleDom(t);
  const { listScreen } = await import('../src/screens/workflow-list-screen.js');
  const controller = new window.AbortController();
  t.after(() => controller.abort());
  const rows = [{ workflow: 'builtin-devops-core', run: 1193, status: 'done' }];
  const queries = [];
  listScreen(app, {
    signal: controller.signal, store: { runs: () => [], refs: () => [] },
    api: {
      async workflows() { return { ok: true, data: { workflows: [] } }; },
      async workflowRunsPage({ q }) {
        queries.push(q);
        return { ok: true, data: { runs: q ? [] : rows } };
      },
    },
  });
  await new Promise(resolve => setImmediate(resolve));
  for (const term of ['运维处理', '已完成', '未匹配的关键词']) {
    const input = app.querySelector('[data-wf-q]');
    input.value = term;
    input.dispatchEvent(new window.Event('input', { bubbles: true }));
    await new Promise(resolve => setTimeout(resolve, 300));
    assert.equal(queries.at(-1), term);
    assert.equal(app.querySelectorAll('.wf-table-scroll tbody tr').length, term === '未匹配的关键词' ? 0 : 1);
  }
});

test('workflow references preserve suffixes, full titles and navigation without a copy button', t => {
  const { app } = consoleDom(t);
  const involved='Repository/global/core_system_workservice#450';
  app.innerHTML='<table><tbody>'+wfRunRowHtml({workflow:'a',run:42,involved,status:'failed'})+'</tbody></table>';
  const ref=app.querySelector('.wf-run-refs .chip');
  assert.equal(ref.textContent,'…'+involved.slice(-31));
  assert.ok(ref.title.includes(involved));
  assert.equal(app.querySelector('[data-copy-link]'),null);
  assert.equal(ref.textContent.endsWith('#450'),true);
});

test('run list uses workflow titles and localizes phase labels without losing technical ids', async t => {
  const {app} = consoleDom(t);
  const {wfTabsHtml}=await import('../src/screens/workflow-runs-ui.js');
  app.innerHTML = wfTabsHtml(['deploy'],'deploy',()=>0,()=>1,()=> '发布服务')+
    '<table><tbody>'+wfRunRowHtml({workflow:'deploy',run:1,phase:'Analyzing'})+'</tbody></table>';
  assert.equal(app.querySelector('[data-wf-tab=deploy] .wf-rail-name').textContent,'发布服务');
  assert.equal(app.querySelector('[data-wf-tab=deploy] .wf-rail-name').title,'deploy');
  assert.equal(app.querySelector('td[title=Analyzing]').textContent,'分析');
});

test('suspended runs show one status and a separate elapsed duration', t => {
  const { app } = consoleDom(t);
  app.innerHTML = '<table><tbody>' + wfRunRowHtml({
    workflow: 'fixture', run: 9, phase: 'Designing', status: 'suspended', suspendWhy: 'nodeExecute',
    startedAt: new Date(Date.now() - 120000).toISOString(),
  }) + '</tbody></table>';
  assert.equal(app.querySelector('td[title=Designing]').textContent, '设计');
  const elapsed = app.querySelector('tr').children[3].textContent;
  assert.match(elapsed, /^2m\d\ds$/);
});

test('long session titles retain their full text without introducing markup', async t => {
  const { app } = consoleDom(t);
  const { sessionListRowHtml } = await import('../src/screens/chat.js');
  const title = 'chat title '.repeat(8) + '"<test>&';
  app.innerHTML = sessionListRowHtml({ sessionId:'session-450', title }, '');
  const label = app.querySelector('.chat-li-title');
  assert.equal(label.title, title);
  assert.equal(label.textContent, title);
  assert.equal(label.children.length, 0);
});
