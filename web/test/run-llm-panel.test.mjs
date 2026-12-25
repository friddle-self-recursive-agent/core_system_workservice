import { test } from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';
import { render } from '../src/screens/workflows.js';
import { llmPanelHtml } from '../src/screens/llmpanel.js';

test('运行详情刷新后保留当前节点的页签和快照，正文使用最新内容', async t => {
  const { app } = consoleDom(t);
  let tick;
  t.mock.method(globalThis, 'setInterval', fn => { tick = fn; });
  const workflow = 'sample';
  const node = { name: 'review', phase: 'Reviewing', unit: 'agent' };
  let revision = 0;
  const row = run => ({
    workflow, run, phase: node.phase, status: 'running', nodes: [node],
    llmSnapshots: ['first', 'second'].map(id => ({
      node: node.name, prompt: id, contextPack: { tags: [id + revision] }, refs: ['ref-' + id],
    })),
  });
  const show = n => render(app, {
    params: { name: workflow, n },
    store: { runs: () => [row(n)] },
    api: {
      workflowRunTrace: async () => ({ ok: true, data: { run: row(n) } }),
      object: async () => ({ ok: true, data: { content: 'title: Sample' } }),
    },
  });
  const settle = () => new Promise(resolve => setImmediate(resolve));
  const panel = () => app.querySelector('[data-llm-panel]');
  const open = () => {
    assert.equal(panel(), null, '隐藏的模型页不提前读取快照');
    app.querySelector('[data-node-tab="model"]').click();
    const section = app.querySelector('[data-run-llm]').parentElement;
    section.open = true;
    section.dispatchEvent(new Event('toggle'));
  };
  show(41);
  await settle();
  open();
  const before = panel();
  before.querySelector('[data-llm-snap="1"]').click();
  before.querySelector('[data-llm-tab="ctx"]').click();
  assert.match(before.textContent, /second0/);
  revision++;
  tick();
  await settle();
  assert.notEqual(panel(), before);
  assert.equal(panel().dataset.llmCur, '1');
  assert.equal(panel().querySelector('[data-llm-tab].on').dataset.llmTab, 'ctx');
  assert.match(panel().textContent, /second1/);
  panel().querySelector('[data-llm-tab="refs"]').click();
  tick();
  await settle();
  assert.equal(panel().querySelector('[data-llm-tab][aria-pressed="true"]').dataset.llmTab, 'refs');
  assert.match(panel().textContent, /ref-second/);
  show(42);
  await settle();
  open();
  assert.equal(panel().dataset.llmCur, '0');
  assert.equal(panel().querySelector('[data-llm-tab].on').dataset.llmTab, 'prompt');
});

test('Prompt、User 和回复使用可换行样式，保留完整文本与原有换行', t => {
  const { app } = consoleDom(t);
  const text = '示例 <key>\n' + JSON.stringify({ value: 'a'.repeat(1024) });
  app.innerHTML = llmPanelHtml([{ prompt: text, user: text, response: text }]);
  const blocks = app.querySelectorAll('[data-llm-prompt]');
  assert.equal(blocks.length, 3);
  for (const block of blocks) {
    assert.equal(block.textContent, text);
    assert.ok(block.classList.contains('kit-notebox'));
  }
});
