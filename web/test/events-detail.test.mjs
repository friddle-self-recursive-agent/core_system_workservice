// events-detail.test.mjs —— #7 事件详情：长文 markdown 全文卡，标识符退 kv，原始载荷折叠保留。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { detailBodyHtml, approvalDetailRouteOf } from '../src/screens/events.js'
import { esc } from '../src/core/format.js'

test('#7 summary/message 走 markdown 全文卡（零 200 字符截断、零 kv 行）', () => {
  const long = '第一段 ' + '长'.repeat(260) + '\n\n**结论**：已完成\n\n- 步骤一\n- 步骤二'
  const e = {
    type: 'Task/修复', level: 'info', summary: long,
    message: '注意事项 <img src=x onerror=alert(1)> **强调**',
    dedupKey: 'k'.repeat(240), involved: 'Task/global/x',
  }
  const html = detailBodyHtml(e)
  assert.match(html, /class="card ev-md" data-md-render="1"/, 'markdown 卡在场')
  assert.match(html, /<strong>结论<\/strong>/, 'markdown 行内格式真实渲染')
  assert.match(html, /步骤一/, '列表渲染')
  assert.ok(html.includes('长'.repeat(260)), '长文全文在场，不截到 200 字符')
  assert.match(html, /&lt;img src=x onerror=alert\(1\)&gt;/, '注入转义')
  assert.ok(!html.includes('<img'), '无裸标签直插')
  assert.ok(!/<span class="k">(summary|message)<\/span>/.test(html), '长文不再退化为 kv 行')
})

test('#7 标识符仍走 kv（有界 esc）+ 原始 JSON 折叠保留', () => {
  const e = { type: 'Phase/变更', summary: '短摘要', dedupKey: 'k'.repeat(240), route: 'workflows/wf-a' }
  const html = detailBodyHtml(e)
  assert.match(html, /<span class="k">dedupKey<\/span>/, '标识符 kv 保留')
  assert.match(html, /k{200}…/, '标识符仍有 200 字符上界')
  assert.match(html, /<span class="k">type<\/span>/)
  assert.match(html, /data-go="wf\/wf-a"/, '链路 chip 未丢')
  assert.match(html, /<details class="md-raw">/, '原始载荷仍折叠')
  assert.ok(html.includes(esc(JSON.stringify(e, null, 2))), 'JSON 全文在折叠内')
})

test('#7 无长文字段=零 md 卡；非对象载荷不炸', () => {
  const html = detailBodyHtml({ type: 'Only/meta', level: 'warn' })
  assert.ok(!html.includes('ev-md'), '无长文不出空卡')
  assert.match(html, /<div class="ev-head">Only\/meta/, '头仍在')
  assert.match(detailBodyHtml('raw-string'), /<details class="md-raw">/, '非对象载荷不炸，折叠兜底仍在')
  assert.ok(detailBodyHtml({ raw: 'plain' }).includes(esc(JSON.stringify({ raw: 'plain' }, null, 2))), '非对象 r.data 原始值随 JSON 保留')
})

test('ApprovalNeeded 事件详情给「去 Agent 辅助 · 审批详情」深链（收件箱权威 link 优先，run 兜底）', () => {
  const ev = {
    type: 'ApprovalNeeded', eventId: 'evt-ApprovalNeeded-1796358635510844121',
    involved: 'Workflow/global/builtin-devops-core', run: 10998,
  }
  assert.equal(approvalDetailRouteOf(ev, []), 'approvals/10998', '无收件箱行时用事件 run 号')
  assert.equal(
    approvalDetailRouteOf(ev, [{ eventId: ev.eventId, link: '#/approvals/11047' }]),
    'approvals/11047', '收件箱同 eventId 的 link 是权威')
  assert.equal(approvalDetailRouteOf({ type: 'Escalate', run: 5 }, []), '', '非审批事件不给审批入口')
  assert.equal(approvalDetailRouteOf({ type: 'ApprovalNeeded' }, []), '', '无 run 无落点=空，不编造')
  const html = detailBodyHtml(ev, [], approvalDetailRouteOf(ev, []))
  assert.match(html, /去 Agent 辅助 · 审批详情/, '详情头有可点入口')
  assert.ok(html.includes('data-go="approvals/10998"'), '深链指向审批详情')
})
