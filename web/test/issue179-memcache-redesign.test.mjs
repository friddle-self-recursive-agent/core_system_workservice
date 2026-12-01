/* issue179-memcache-redesign.test.mjs —— #179 记忆缓存页重设计机械回归：
 * 记忆卡（「系统替你记住」叙事+缓存态徽标）/ 三裸数字→人话统计行 / 会话沉淀时间线 / 术语零裸奔。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { normalizeContext, renderSessionCtx, memStatsLine, memTimelineHtml } from '../src/screens/sessionctx.js';

const m = normalizeContext({
  sessionId: 's1',
  session: { state: 'running', phase: 'run', lastAction: '整理记忆', heartbeats: 12, lastBeat: '2026-11-30T10:00:00Z' },
  pack: { takeBudget: 40000, takeBudgetDefault: 30000, tagSig: ['domain:cache'], chunks: [], degraded: true },
  shards: [{ tagKey: 'domain:cache', docs: 3, topDocs: ['Rule/global/r1'], stale: false },
           { tagKey: 'lifecycle:bug', docs: 1, topDocs: [], stale: true }],
  shardsStats: { total: 9, stale: 2, rebuildThreshold: 75 },
  override: { revision: 1, takeBudget: 40000, updatedAt: '2026-11-30T09:00:00Z', by: 'console:web' },
});

test('#179 记忆卡：tag+缓存态徽标+「系统替你记住」叙事', () => {
  const html = renderSessionCtx(m);
  assert.match(html, /记忆：/, '记忆卡头词形在场');
  assert.match(html, /缓存新鲜/, '新鲜徽标在场');
  assert.match(html, /已过期待重建/, 'stale 徽标=人话（非裸 stale）');
  assert.match(html, /系统替你记住了 3 份相关内容/, '叙事行在场');
  assert.match(html, /data-obj-mem-card/, '记忆卡结构锚在场');
});

test('#179 统计行：三裸数字→一句人话（stale 意味着什么）', () => {
  const line = memStatsLine(m);
  assert.match(line, /记忆缓存：9 片/);
  assert.match(line, /其中 2 片内容已过期/);
  assert.match(line, /自动重建，不用你管/, '要不要管=答案在场');
  assert.equal(memStatsLine(normalizeContext({})), '', '无统计=空行不编造');
  const fresh = memStatsLine(normalizeContext({ shardsStats: { total: 4, stale: 0, rebuildThreshold: 75 } }));
  assert.match(fresh, /全部新鲜/);
});

test('#179 会话沉淀时间线：动作/心跳/人工调整有账才列', () => {
  const tl = memTimelineHtml(m);
  assert.match(tl, /最近动作：整理记忆/);
  assert.match(tl, /最近心跳/);
  assert.match(tl, /最近人工调整/);
  assert.match(memTimelineHtml(normalizeContext({})), /还没有沉淀记录/, '零账=诚实空态');
});

test('#179 术语零裸奔：takeBudget/tagSig/shardMaxTokens 不再直出面板', () => {
  const html = renderSessionCtx(m);
  assert.ok(!html.includes('takeBudget'), '引擎词退场（改「本会话取用预算」）');
  assert.ok(!html.includes('tagSig'), '引擎词退场（改「记忆标签」）');
  assert.ok(!html.includes('shardMaxTokens'), '内部参数行整体退场');
  assert.match(html, /本会话取用预算/, '人话标签在场');
  assert.match(html, /记忆标签/, '人话标签在场');
  assert.match(html, /会话沉淀时间线/, '时间线区头在场');
});
