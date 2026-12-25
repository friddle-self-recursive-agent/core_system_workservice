// w6ev_aggregate.test.mjs —— #88 事件流同因折叠验收：
// ① 同因 30 条 → 1 组 ×30、折叠行带「最近/最早」、明细仍可逐条点开；
// ② 不同因（reason 体现在 dedupKey / involved / level / type）互不合并；
// ③ 服务端聚合字段 deduped/count 计入显示条数；④ 单条事件零变化；⑤ 列表屏确实接线。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { groupEventRows, eventRowsHtml, eventPageResultsHtml, detailBodyHtml } from '../src/screens/events.js'

const involved = 'Workflow/global/gh-issue-trigger'
const nowMs = Date.parse('2026-11-29T09:30:00Z')
function escalates(n, opts = {}) {
  return Array.from({ length: n }, (_, i) => ({
    eventId: 'evt-' + i,
    type: 'Escalate', level: 'error', involved: opts.involved || involved,
    dedupKey: 'inspection-hang-run' + (253 + i) + '-' + (1795901259 + i * 60),
    ts: new Date(Date.parse('2026-11-29T09:00:00Z') + i * 60000).toISOString(),
  }))
}

test('w6ev ①：同因 30 条 → 1 组 ×30，最近/最早可见，明细可逐条点开', () => {
  const groups = groupEventRows(escalates(30))
  assert.equal(groups.length, 1, '同 type+involved+level 合为 1 组')
  assert.equal(groups[0].count, 30, '计数=30')
  assert.equal(groups[0].events.length, 30, '30 条原始行都留在明细里')
  const html = eventRowsHtml(groups, nowMs)
  assert.equal((html.match(/<details class="ev-group"/g) || []).length, 1, '列表首屏只占 1 行')
  assert.match(html, /×30/, '折叠行显式计数 30')
  assert.match(html, /（最近 [^<]+，最早 [^<]+）/, '最近/最早相对时刻在场')
  assert.equal((html.match(/data-go="event\/evt-/g) || []).length, 30, '点开后 30 条明细仍可逐条进详情')
  assert.ok(html.indexOf('<details class="ev-group"') < html.indexOf('data-go="event/evt-0"'), '明细嵌在折叠里，不在首屏平铺')
})

test('w6ev ②：不同因 / 不同 involved / 不同 level / 不同 type 互不合并', () => {
  const rows = escalates(3)
  rows.push({ ...rows[0], eventId: 'other-reason', dedupKey: 'escalate:Escalate:' + involved + ':fanout-hang' })
  rows.push({ ...rows[0], eventId: 'other-involved', involved: 'Workflow/global/other' })
  rows.push({ ...rows[0], eventId: 'other-level', level: 'warn' })
  rows.push({ ...rows[0], eventId: 'other-type', type: 'NeedsHuman' })
  const groups = groupEventRows(rows)
  assert.equal(groups.length, 5, '四类差异各成一组')
  assert.deepEqual(groups.map((g) => g.count).sort(), [1, 1, 1, 1, 3])
  const html = eventRowsHtml(groups, nowMs)
  assert.equal((html.match(/<details class="ev-group"/g) || []).length, 1, '只有同因三条折叠，其余单行照旧')
  assert.equal((html.match(/data-go="event\//g) || []).length, rows.length, '总明细条数不丢')
})

test('w6ev ③：服务端同因计数（deduped/count）折叠后仍显示为总条数', () => {
  const groups = groupEventRows([{
    eventId: 'agg-1', type: 'Escalate', level: 'error', involved,
    dedupKey: 'escalate:Escalate:' + involved + ':service-hang',
    deduped: 29, ts: '2026-11-29T09:29:00Z',
  }])
  assert.equal(groups[0].count, 30, '1 行+deduped=29 → ×30（后端不新增行，前端仍报总量）')
  assert.match(eventRowsHtml(groups, nowMs), /×30/)
  const explicit = groupEventRows([{ type: 'Escalate', level: 'error', involved, count: 30 }])
  assert.equal(explicit[0].count, 30, '显式 count 字段同样采纳')
})

test('w6ev ④：单条事件仍是原来的 mini-row，无折叠壳', () => {
  const html = eventRowsHtml(groupEventRows([{ eventId: 'solo', type: 'ApprovalGranted', level: 'info', involved: 'Workflow/global/w' }]), nowMs)
  assert.doesNotMatch(html, /<details/)
  assert.match(html, /class="mini-row" data-go="event\/solo"/)
})

test('w6ev ⑤：每页继续折叠同因事件，明细和下一页均可访问', () => {
  const page = { events: escalates(15), hasMore: true, nextCursor: 'second-page' }
  const html = eventPageResultsHtml({ ok: true, data: page }, { sort: 'level' })
  assert.match(html, /data-ev-page-count="15"/)
  assert.match(html, /<details class="ev-group"/)
  assert.match(html, /×15/)
  assert.equal((html.match(/data-go="event\/evt-/g) || []).length, 15)
  assert.match(html, /cursor=second-page"[^>]* data-list-next/)
  assert.match(detailBodyHtml({ type: 'Escalate', involved }), /<div class="ev-head">Escalate/)
})
