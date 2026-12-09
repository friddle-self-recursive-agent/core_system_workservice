// issue369-metrics-norecord-tri.test.mjs —— #369 运行统计卡「无记录」三态细分：
// ① 早于采集上线（run.metrics 缺席）；② 尚无完成 LLM 调用（metrics 在、四族无样本、无 gaps）；
// ③ 采集缺口（gaps 在=显式原因词形）。不接受笼统「无记录」误导为采集故障。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { runMetricsNoRecordOf, runMetricBarsHtml, runStatsCardHtml } from '../src/screens/run-trace.js';

test('#369 ① 旧代 run 无 metrics=「早于指标采集启用」词形（单一说明行，不逐条刷屏）', () => {
  const r = runMetricsNoRecordOf({});
  assert.equal(r.kind, 'pre-collect');
  assert.match(r.word, /早于指标采集启用/);
  const html = runMetricBarsHtml({ run: 1 });
  assert.match(html, /早于指标采集启用/);
  assert.doesNotMatch(html, /token 三元组/); // 不再逐族刷「无记录」
  assert.doesNotMatch(html, /0 \/ 0 \/ 0/);
});

test('#369 ② metrics 在但尚无 LLM 调用=动态「暂无…自动填充」词形', () => {
  const run = { run: 2, status: 'running', metrics: { tokens: {}, duration: {}, context: {}, relevance: {} } };
  const r = runMetricsNoRecordOf(run);
  assert.equal(r.kind, 'no-calls');
  assert.match(r.word, /尚无完成 LLM 调用/);
  assert.match(r.word, /自动填充/);
  const html = runStatsCardHtml(run);
  assert.match(html, /token 三元组：暂无/);
  assert.doesNotMatch(html, /token 三元组：无记录/);
});

test('#369 ③ 有 gaps=采集缺口词形，且逐族行也用缺口词形而非「无记录」', () => {
  const run = { run: 3, metrics: { tokens: {}, gaps: ['LLM 回执未携带 usage——token 无记录，不按 0 计'] } };
  const r = runMetricsNoRecordOf(run);
  assert.equal(r.kind, 'gap');
  assert.match(r.word, /采集缺口/);
  const html = runMetricBarsHtml(run);
  assert.match(html, /采集缺口/);
  assert.match(html, /LLM 回执未携带 usage/);
  assert.doesNotMatch(html, /token 三元组：无记录/);
});

test('#369 有实数=不进无记录词形（回归护栏）', () => {
  const run = { run: 4, metrics: { tokens: { calls: 1, totalTokens: 100, promptTokens: 60, completionTokens: 40 } } };
  assert.equal(runMetricsNoRecordOf(run), null);
  assert.match(runMetricBarsHtml(run), /60 \/ 40 \/ 100/);
});
