// issue354-workflow-metrics.test.mjs —— #354 console 验收锚：
// ① run 详情统计卡出真实 token 三元组/分段耗时/ctxPack 大小/相关性分布条形；
// ② welcome per-workflow 日汇总卡出日曲线与四族数字；③ 旧代无 metrics=显式无记录，不冒 0。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { runStatsCardHtml, runMetricBarsHtml } from '../src/screens/run-trace.js';
import { workflowMetricsCardHtml } from '../src/screens/welcome.js';

const METRICS = {
  tokens: {
    calls: 2, promptTokens: 420, completionTokens: 140, totalTokens: 560, missingCalls: 1,
    nodes: [{ node: 'judge', op: 'judge', model: 'gpt-low', calls: 1, totalTokens: 160 }],
  },
  duration: {
    totalMs: 2400000, retries: 1,
    phases: [{ phase: 'Analyzing', elapsedMs: 300000 }, { phase: 'Verifying', elapsedMs: 1800000, overBudget: true }],
    stations: [{ station: '领单等待', count: 1, elapsedMs: 120000 }],
    slowChains: ['Verifying 停留 30m0s'],
  },
  context: {
    packs: 2, totalBytes: 10000, estTokens: 5000, overBudget: 1, hugePacks: 1,
    blocks: [{ name: '文档 ref 块', items: 3, bytes: 4000 }, { name: '背景块', items: 2, bytes: 6000 }],
  },
  relevance: {
    injected: 6, low: 3, lowShare: 0.5, mean: 51.7, reuseRate: 0.5,
    buckets: { '0-19': 1, '20-39': 2, '60-79': 3 },
  },
  gaps: ['部分调用未装配上下文包——上下文大小缺样'],
};

test('run 统计卡：真实四族条形（token 三元组/分节点/相位/上下文/相关性）', () => {
  const html = runStatsCardHtml({ run: 354, metrics: METRICS });
  assert.match(html, /运行统计/);
  assert.match(html, /token 三元组/);
  assert.match(html, /420 \/ 140 \/ 560/); // prompt/completion/total 实数
  assert.match(html, /judge · judge · gpt-low/); // node×op×model 下钻
  assert.match(html, /分段耗时/);
  assert.match(html, /Verifying ⚠/); // >30m 慢链标位
  assert.match(html, /慢链：Verifying 停留 30m0s/);
  assert.match(html, /10,000 字节 \/ ≈5,000 token/);
  assert.match(html, /文档 ref 块/);
  assert.match(html, /低相关占比 50%/);
  assert.match(html, /产物复用率 50%/);
  assert.match(html, /0-19 分/);
  assert.match(html, /data-width="100"/); // 条形宽度按最大值归一
});

test('旧代 run 无 metrics：#369 三态=早于采集启用形态，', () => {
  const html = runStatsCardHtml({ run: 1 });
  assert.match(html, /该 run 早于指标采集启用——无历史数据/);
  assert.doesNotMatch(html, /0 \/ 0 \/ 0/);
});

test('welcome 日汇总卡：per-workflow 日曲线 + P50/P95 + 四族数字', () => {
  const payload = {
    workflows: [{
      workflow: 'gh-issue-trigger', runs: 3, totalTokens: 630, p50Tokens: 210, p95Tokens: 310,
      days: [
        { day: '2026-12-08', runs: 2, totalTokens: 320, avgDurationMs: 60000, contextBytes: 2000, lowShare: 0.5 },
        { day: '2026-12-09', runs: 1, totalTokens: 310, avgDurationMs: 60000, contextBytes: 1000, lowShare: 0.5 },
      ],
    }],
  };
  const html = workflowMetricsCardHtml(payload);
  assert.match(html, /运行指标 · 按 Workflow 日汇总/);
  assert.match(html, /gh-issue-trigger/);
  assert.match(html, /P50 210/);
  assert.match(html, /P95 310/);
  assert.match(html, /2026-12-08/);
  assert.match(html, /2026-12-09/);
  assert.match(html, /低相关 50%/);
});

test('welcome 空态：窗口内无可聚合的运行（不是 0）', () => {
  const html = workflowMetricsCardHtml({ workflows: [] });
  assert.match(html, /窗口内无可聚合的运行（不是 0）/);
  assert.doesNotMatch(html, /0 字节/);
});

test('现读失败=显式降级形态（runMetricBarsHtml 零指标不编造，#369 三态）', () => {
  const html = runMetricBarsHtml({ metrics: { tokens: {}, context: {}, relevance: {} } });
  assert.match(html, /token 三元组：暂无（run 起跑后尚无完成 LLM 调用，完成后自动填充）/);
  assert.match(html, /预制上下文：暂无/);
  assert.match(html, /注入块相关性：暂无/);
  assert.doesNotMatch(html, /token 三元组：无记录/);
});
