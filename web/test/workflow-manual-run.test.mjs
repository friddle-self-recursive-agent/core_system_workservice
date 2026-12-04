// workflow-manual-run.test.mjs —— 手动触发按钮（用户裁决功能）+ 设计文档展示（后端
// POST /v1/workflows/{name}/runs 已就绪）机械锚：
// ① timer 型按钮 → POST 路径/方法/空 body 正确，回执 run 深链渲染返回 run id；
// ② 事件型 → 面板列出声明事件类型，提交载荷 {eventType, involved, level, dedupKey}（send what exists）；
// ③ 403/401/404 错误词形上屏；accepted=false 显式 reason。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createApi } from '../src/core/api.js'
import {
  wfEventTypesOf, wfHasEventTriggers, wfRunRouteOf, wfManualRunBtnHtml,
  manualRunPanelHtml, wfManualRunOutcomeHtml, wfManualRunErrorOf,
  wfManualRunPayloadOf, wfDesignDocsHtml, wfDesignDocRoute,
} from '../src/screens/workflow-actions.js'
import { setLocale, ensureLocale } from '../src/core/i18n.js'

await ensureLocale('en')
setLocale('zh') // 断言中文词形（词典缺译回退键本身，词形恒定）

const TIMER_WF = { name: 'nightly-loop', spec: { triggers: { timer: { cron: '0 3 * * *' } } } }
const EVENT_WF = {
  name: 'doc-loop',
  spec: { triggers: { events: { types: ['DocApplied', 'BugReport'], minLevel: 'info' } } },
}

function withFetchCapture(respond) {
  const seen = []
  const orig = globalThis.fetch
  globalThis.fetch = async (url, opts) => {
    seen.push({ url: String(url), opts: opts || {} })
    return respond(seen.length - 1, url, opts || {})
  }
  return { seen, restore: () => { globalThis.fetch = orig } }
}

test('触发源判读：timer/无事件=直触型；声明事件类型=事件型（与 wfTriggerSummary 同源）', () => {
  assert.equal(wfHasEventTriggers(TIMER_WF), false)
  assert.equal(wfHasEventTriggers(EVENT_WF), true)
  assert.deepEqual(wfEventTypesOf(EVENT_WF), ['DocApplied', 'BugReport'])
  assert.deepEqual(wfEventTypesOf(null), [])
})

test('timer workflow 按钮 → POST /v1/workflows/{name}/runs（空 body）→ 回执 run 深链带返回 run id', async () => {
  const fc = withFetchCapture(() => ({
    ok: true, status: 200, text: async () => JSON.stringify({ accepted: true, run: 42 }),
  }))
  try {
    const api = createApi()
    const html = wfManualRunBtnHtml(TIMER_WF)
    assert.match(html, /data-wf-manual-run/, '手动触发按钮在册')
    assert.doesNotMatch(html, /data-wf-manual-run-event/, 'timer 型不带事件面板标记')
    const r = await api.triggerWorkflow('nightly-loop', {})
    assert.equal(fc.seen[0].url, '/v1/workflows/nightly-loop/runs', 'POST 路径正确')
    assert.equal(fc.seen[0].opts.method, 'POST')
    assert.equal(fc.seen[0].opts.body, '{}', 'timer 型=空 body（后端接受 {}）')
    const out = wfManualRunOutcomeHtml('nightly-loop', r)
    assert.match(out, /触发源=手动/, '后端标 ManualRun——前端词形「触发源=手动」')
    assert.match(out, /已触发 run #42/, 'runId 上屏')
    assert.match(out, /data-go="wf\/nightly-loop\/r\/42"/, 'run 详情深链（复用 wf/<name>/r/<no> 词位）')
    assert.equal(wfRunRouteOf('nightly-loop', 42), 'wf/nightly-loop/r/42')
  } finally { fc.restore() }
})

test('事件 workflow → 面板列出声明事件类型；提交载荷只带非空键（send what exists）', async () => {
  const html = wfManualRunBtnHtml(EVENT_WF)
  assert.match(html, /data-wf-manual-run-event="1"/, '事件型标记在册')
  const panel = manualRunPanelHtml(EVENT_WF)
  assert.match(panel, /value="DocApplied"/, '声明事件类型 1 在面板')
  assert.match(panel, /value="BugReport"/, '声明事件类型 2 在面板')
  assert.match(panel, /data-wf-manual-involved/, 'involved 输入在册')
  assert.match(panel, /data-wf-manual-level/, 'level 选择在册')
  assert.match(panel, /data-wf-manual-dedup/, 'dedupKey 输入在册')
  assert.deepEqual(wfManualRunPayloadOf({ eventType: 'DocApplied', involved: 'Doc/global/a.md', level: '', dedupKey: '' }),
    { eventType: 'DocApplied', involved: 'Doc/global/a.md' }, '空键不出（后端接受 {}）')
  const fc = withFetchCapture((_i, _u, opts) => ({
    ok: true, status: 200, text: async () => JSON.stringify({ accepted: true, run: 7 }),
  }))
  try {
    const api = createApi()
    await api.triggerWorkflow('doc-loop', wfManualRunPayloadOf({ eventType: 'DocApplied', involved: 'Doc/global/a.md', level: 'warn', dedupKey: 'k1' }))
    assert.equal(fc.seen[0].url, '/v1/workflows/doc-loop/runs')
    assert.deepEqual(JSON.parse(fc.seen[0].opts.body), { eventType: 'DocApplied', involved: 'Doc/global/a.md', level: 'warn', dedupKey: 'k1' })
  } finally { fc.restore() }
})

test('403/401/404 错误词形；accepted=false 显式 reason；深链词位', () => {
  assert.match(wfManualRunOutcomeHtml('x', { ok: false, status: 403, error: 'denied write on global' }), /显式拒绝：denied write on global/)
  assert.match(wfManualRunErrorOf({ ok: false, status: 401, unauthorized: true }), /401/)
  assert.match(wfManualRunErrorOf({ ok: false, status: 404 }), /workflow 不在册/)
  const declined = wfManualRunOutcomeHtml('x', { ok: true, data: { accepted: false, reason: 'dedup 命中在途' } })
  assert.match(declined, /未受理：dedup 命中在途/, 'accepted=false 显式 reason 上屏')
  assert.doesNotMatch(declined, /data-go=/, '未受理不出 run 深链')
  assert.match(wfManualRunOutcomeHtml('x', { ok: false, status: 403 }), /chip esc/)
})

test('设计文档面：canonical concepts/workflow.md 恒出 + 名称匹配 WorkflowDesign 清单 + 三段式说明', () => {
  const html = wfDesignDocsHtml('doc-loop', [
    { kind: 'WorkflowDesign', scope: 'global', name: 'workflow-design-doc-loop' },
    { kind: 'WorkflowDesign', scope: 'global', name: 'unrelated-thing' },
  ])
  assert.match(html, /data-go="designdoc\/core_design\/concepts%2Fworkflow\.md"/, 'canonical 设计文档路由恒出')
  assert.match(html, /workflow-design-doc-loop/, '名称匹配 WorkflowDesign 对象在册')
  assert.doesNotMatch(html, /unrelated-thing/, '不匹配对象不上屏')
  assert.match(html, /修改 workflow = 修改 workflow 文档/, '三段式 edit path 一句话在册')
  assert.match(html, /scheme 投影/, '三段式中段在册')
  assert.equal(wfDesignDocRoute(), 'designdoc/core_design/concepts%2Fworkflow.md')
})
