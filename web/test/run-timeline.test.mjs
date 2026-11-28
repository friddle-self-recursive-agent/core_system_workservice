// run-timeline.test.mjs —— issue #31 时间轴前端验收：
// 边转移时刻标注、耗时词形、关注命中。零编造（无 history 不标时间）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { wfClock, wfElapsed, wfAttention, phaseGraphHtml } from '../src/screens/workflows.js'

test('wfClock：RFC3339Nano 截纳秒到毫秒后可格式化为 HH:MM:SS', () => {
  assert.match(wfClock('2026-11-28T11:00:00.123456789Z'), /^\d{2}:\d{2}:\d{2}$/)
  assert.match(wfClock('2026-11-28T11:00:00+08:00'), /^\d{2}:\d{2}:\d{2}$/)
  assert.equal(wfClock(''), '—')
})

test('wfElapsed：投影 totalElapsed 优先，缺席用 startedAt 相对时间兜底', () => {
  assert.equal(wfElapsed({ totalElapsed: '9m0s', startedAt: '2026-11-28T11:00:00Z' }), '9m0s')
  assert.equal(wfElapsed({ startedAt: new Date(Date.now() - 60000).toISOString() }).includes('前'), true)
  assert.equal(wfElapsed({}), '—')
})

test('wfAttention：仅 attentionReasons 非空命中', () => {
  assert.equal(wfAttention({ attentionReasons: ['悬挂 35m0s'] }), true)
  assert.equal(wfAttention({ attentionReasons: [] }), false)
  assert.equal(wfAttention({}), false)
})

test('phaseGraphHtml：相位链每条边标该 from→to 最近一次迁移时刻', () => {
  const run = {
    phases: ['Analyzing', 'Executing', 'Reporting'], phase: 'Executing', status: 'running',
    history: [
      { from: 'Analyzing', to: 'Executing', at: '2026-11-28T11:00:00Z' },
      { from: 'Executing', to: 'Reporting', at: '2026-11-28T11:05:00Z' },
    ],
    phaseElapsed: [{ phase: 'Analyzing', elapsed: '3m0s' }],
  }
  const html = phaseGraphHtml(run, {})
  assert.equal((html.match(/pg-edge-time/g) || []).length, 2, '两条边各标一次')
  assert.match(html, /title="2026-11-28T11:00:00Z"/, '边 title=原始时刻可核对')
  assert.match(html, /title="2026-11-28T11:05:00Z"/)
  assert.match(html, /title="停留 3m0s"/, '节点标题=相位停留')

  const none = phaseGraphHtml({ phases: ['A', 'B'], history: [] }, {})
  assert.doesNotMatch(none, /pg-edge-time/, '无 history 不标转移时刻（不编造）')
})
