// w5run_trigger.test.mjs —— #80 trigger 面收敛机械锚：
// ① demo 词形 ≤4 个（全量事件不在 run 页铺开）+ 深链去事件流（按类型过滤）；
// ② 范围词=「共 N 类」+ 完整清单去事件管控的指路注记（#209 事件流升一级 tab 事件管控）；
// ③ tag 锚=入口 docTypes → docs/tag 深链；④ 多入口行 + 定时行；
// ⑤ types 全缺席=诚实空态（logSource.events 兜底；双缺席不编造）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { wfTriggerPanelHtml, wfTriggerSummary, wfTriggerLabel, TRIGGER_DEMO_MAX } from '../src/screens/workflow-parts.js'

const WF_TRIGGERS = {
  spec: {
    triggers: {
      events: { types: ['BugReport', 'MetricThreshold', 'ExternalChanged', 'ReconcileTick', 'LoopRequested', 'DocApplied'], minLevel: 'warn' },
      timer: { enabled: true, cron: '*/30 * * * *', interval: '30m' },
    },
    entryPoints: [
      { node: 'log-event', phase: 'Idle', enabled: true, events: ['BugReport'] },
      { node: 'doc-apply', phase: 'Planning', enabled: true, events: ['DocApplied'], docTypes: ['Goal', 'BugDoc'] },
    ],
  },
}

test('w5run trigger ①②：demo ≤4 + 范围头 + 完整清单指路事件流（run 页零全量铺开）', () => {
  const s = wfTriggerSummary(WF_TRIGGERS)
  assert.equal(s.types.length, 6, 'types 全量进摘要账')
  assert.ok(s.demo.length <= TRIGGER_DEMO_MAX, 'demo 截断常量 ≤4')
  assert.equal(s.demo.length, 4)
  const html = wfTriggerPanelHtml(WF_TRIGGERS)
  assert.equal((html.match(/data-go="events\?type=/g) || []).length, 4, 'demo 词恰好 4 个（多出的事件不进 run 页）')
  assert.ok(!html.includes('data-go="events?type=LoopRequested"'), '第 5 个事件不作 demo（收进范围头）')
  assert.match(html, /共 6 类/, '范围头=总数词形')
  assert.match(html, /完整事件清单在事件管控页/, '完整事件去事件管控的指路注记')
  const visible = html.replace(/data-go="[^"]*"/g, '').replace(/title="[^"]*"/g, '')
  assert.doesNotMatch(visible, /BugReport|MetricThreshold|ExternalChanged|ReconcileTick|LoopRequested/,
    '内部事件类型词不入 trigger 面可见文案（只留深链参数）')
  assert.match(visible, /缺陷上报/, 'demo 词=人话标签')
  assert.match(html, /events\?type=BugReport/, 'demo 深链=按类型过滤事件流')
})

test('w5run trigger ③④：tag 锚=入口 docTypes→docs/tag；多入口行+定时行在册', () => {
  const html = wfTriggerPanelHtml(WF_TRIGGERS)
  const visible = html.replace(/data-go="[^"]*"/g, '').replace(/title="[^"]*"/g, '')
  assert.match(html, /docs\/tag\/Goal/, '入口 docTypes→tag 深链')
  assert.match(html, /docs\/tag\/BugDoc/)
  assert.match(visible, /Idle：缺陷上报/, '多入口行 1（人话事件标签）')
  assert.match(visible, /Planning：文档修改/, '多入口行 2')
  assert.equal(wfTriggerLabel('BugReport'), '缺陷上报')
  assert.equal(wfTriggerLabel('UnknownThing'), '触发样例', '未登记类型=通用人话标签（不暴露内部词）')
  assert.match(html, /\*\/30 \* \* \* \*/, '定时词=cron 原样（不编造频率）')
  assert.match(html, /w5run-trigger/, '收敛卡类锚在场')
})

test('w5run trigger ⑤：types 缺席=logSource.events 兜底；双缺席=诚实空态', () => {
  const viaLog = wfTriggerSummary({ spec: { logSource: { events: ['BugReport'], minLevel: 'warn' } } })
  assert.deepEqual(viaLog.types, ['BugReport'], 'logSource.events 兜底（不编造 types）')
  const none = wfTriggerSummary({ spec: {} })
  assert.equal(none.types.length, 0)
  const noneHtml = wfTriggerPanelHtml({ spec: {} })
  assert.match(noneHtml, /未声明触发事件类型/, '诚实空态（不冒充有触发）')
  assert.ok(!noneHtml.includes('data-go="events?type='), '零声明零 demo（不铺全量词表）')
  assert.equal(wfTriggerPanelHtml(null).includes('未声明触发事件类型'), true, 'wf 缺席不抛')
})

test('w5run trigger ⑥：enabled=false 入口不进多入口行（不冒充已启用）', () => {
  const html = wfTriggerPanelHtml({
    spec: {
      triggers: { events: { types: ['BugReport'] } },
      entryPoints: [{ phase: 'Idle', enabled: false, events: ['BugReport'] }, { phase: 'Planning', events: ['DocApplied'] }],
    },
  })
  assert.ok(!html.includes('Idle：'), '显式禁用入口不展示')
  assert.match(html, /Planning：文档修改/, '无 enabled 键=默认启用照常展示')
})
