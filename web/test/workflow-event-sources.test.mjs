import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createStore } from '../src/core/store.js';
import { listScreen } from '../src/screens/workflow-list-screen.js';
import { consoleDom } from './helpers/console-dom.mjs';
import { eventSourceHtml, producerNodes, runProductionHtml, sourceRows, sourceTraceHtml } from '../src/screens/workflow-event-sources.js';

const w = { name: 'sybran-upstream-collect', primaryScope: 'sybran-resources', specSource: 'object',
  spec: { agent: 'Agent/global/reader', triggers: { timer: { enabled: true, interval: '5m' } },
    phases: ['elk', 'kubernetes', 'grafana', 'clickhouse', 'ansible', 'tmux'].map(name =>
      ({ name, unit: 'connectops', op: 'inspect', connector: 'connectops-' + name })) } };
const run = { workflow: w.name, workflowScope: w.primaryScope, run: 1065, type: 'TimerTick', status: 'converged' };
const result = (node, data) => ({ kind: 'NodeResult', role: 'result', node, summary: JSON.stringify(data) });
const event = 'evt-MetricThreshold-1797566637884781722';
const trace = { run, artifacts: [
  result('elk', { summary: { 'elk-test': { status: 'ok', logs: 100, filtered: 2 } } }),
  result('kubernetes', { summary: { 'kubernetes-test': { status: 'ok', pods: 41 }, 'kubernetes-bi': { status: 'ok', coverage: 'management', metrics: 'forbidden' } },
    items: [{ service: '<script>', rule: 'ImagePullBackOff' }], events: [event] }),
  result('clickhouse', { summary: { 'clickhouse-bi': { status: 'missing-log-table' } } }),
] };

test('only timer-bound source nodes produce events, including legacy collector', () => {
  assert.equal(producerNodes(w).length, 4);
  assert.deepEqual(producerNodes({ ...w, name: 'other' }), []);
  assert.deepEqual(producerNodes({ ...w, spec: { ...w.spec, triggers: {} } }), []);
  const spec = { ...w.spec, eventSource: { mode: 'scheduled-script', type: 'MetricThreshold', nodes: ['elk', 'tmux', 'absent'] } };
  assert.deepEqual(producerNodes({ ...w, spec }).map(n => n.name), ['elk']);
});

test('missing receipts, partial samples, unavailable sources and zero matches stay distinct', () => {
  const rows = sourceRows(producerNodes(w), trace);
  assert.deepEqual(rows.map(r => r.published), [0, 1, null, null]);
  assert.deepEqual(rows.map(r => r.gap), [false, true, true, true]);
  const html = sourceTraceHtml(w, trace);
  assert.match(html, /每 5 分钟/);
  assert.match(html, /无节点回执/);
  assert.match(html, /无指标读取权限/);
  assert.match(html, /未找到日志表/);
  assert.match(html, /1 条已发布/);
  assert.ok(html.includes('event/' + event) && !html.includes('<script>'));
  assert.ok(runProductionHtml(run, trace).includes('sample=1065'));
  assert.doesNotMatch(sourceTraceHtml(w, { ...trace, run: { ...run, workflow: 'other' } }), /已发布/);
});

test('receipt totals take precedence over bounded ID samples, historical samples show lower bound', () => {
  const sample = { summary: { 'elk-test': { status: 'ok' } }, events: Array(25).fill(event), suppressed: 3 };
  const html = production => sourceTraceHtml(w, { run, artifacts: [result('elk', { ...sample, production })] });
  assert.match(html(), /25\+ 条已发布/);
  const p = { node: 'elk', workflow: w.name, eventType: 'MetricThreshold', script: 'collect.py', revision: 'abcdef123456',
    dedupSeconds: 3600, candidates: 43, suppressed: 3, published: 40 };
  assert.match(html(p), /40 条已发布/);
  assert.match(html(p), /60 分钟窗口/);
  assert.match(html({ ...p, node: 'tmux' }), /回执不匹配/);
});

test('only matching connector events link to the source, including legacy notes', () => {
  const ev = { type: 'MetricThreshold', source: 'connector', involved: 'WorkService/global/sybran-monitor',
    note: JSON.stringify({ sampleRun: 1065, connector: 'connectops-kubernetes' }) };
  assert.match(eventSourceHtml(ev), /sample=1065/);
  assert.match(eventSourceHtml({ ...ev, note: { ...JSON.parse(ev.note), sampleNode: 'pods', sampleWorkflow: w.name } }), /pods/);
  for (const extra of [{ source: 'human' }, { involved: 'other' }, { note: 'broken' }, { note: { sampleRun: -1, connector: 'connectops-elk' } }]) {
    assert.equal(eventSourceHtml({ ...ev, ...extra }), '');
  }
});

test('workflow sources tab lazily reads one trace and ignores stale responses', async t => {
  const { app } = consoleDom(t);
  const requested = [];
  let first;
  listScreen(app, { store: createStore(), api: {
    workflows: async () => ({ ok: true, data: { workflows: [w] } }),
    workflowRunsPage: async () => ({ ok: true, data: { runs: [{ ...run, run: 1066 }, run] } }),
    workflowRunTrace: async n => { requested.push(n); if (n === 1066) return new Promise(resolve => { first = resolve; }); return { ok: true, data: trace }; },
  } });
  await new Promise(setImmediate);
  assert.deepEqual(requested, []);
  app.querySelector('[data-wf-ctab="sources"]').click();
  await new Promise(setImmediate);
  const picker = app.querySelector('[data-evs-run]');
  picker.value = '1065';
  picker.onchange();
  await new Promise(setImmediate);
  first({ ok: true, data: { run: { ...run, run: 1066 } } });
  await new Promise(setImmediate);
  assert.deepEqual(requested, [1066, 1065]);
  assert.match(app.querySelector('[data-evs-body]').textContent, /采集运行 #1065/);
  assert.ok(app.querySelector('[data-evs-body] [data-go="event/' + event + '"]'));
});

test('interrupted collector marks the phase sampled after restart', () => {
  const history = [{ on: 'connectops-retry', actor: 'system:restart', to: 'Planning', at: '2026-12-18T04:24:29Z' }];
  assert.match(sourceTraceHtml(w, { ...trace, run: { ...run, history } }), /重启后重新采集 · Planning/);
  assert.doesNotMatch(sourceTraceHtml(w, trace), /重启后重新采集/);
});
