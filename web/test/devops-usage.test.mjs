// devops-usage.test.mjs —— #202 usage plugin 前端机械锚（V1–V5 对应判据）：
// ① 声明与读面纯函数：开关归一/usage 归一（关=off、缺锚=empty 不伪造数值）；
// ② 节点 session 片：sessionId 深链 #/session/:id，关态 usage 卡不渲染（V1）；
// ③ usage 卡：ok 渲染 token/model/耗时，缺锚=空态文案（V2/V3）；
// ④ 源码锚：api.js 暴露 usage 面、main.js 注册缺省关路由（V1/V2）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import {
  PAGE_DECL, USAGE_OPS, usageStatusUrl, usageSessionUrl, usageSummaryUrl, sessionRoute, wfRoute,
  normalizeStatus, normalizeUsage, normalizeSummary, usageOf, summaryRows, artifactsOf, nodeRowsOf,
  SUMMARY_WINDOW_DEFAULT, SUMMARY_WINDOWS,
} from '../src/screens/devops-usage-status.js'
import { usageCardHtml, summaryCardHtml, nodeSessionHtml, artifactsHtml, toggleButtonHtml } from '../src/screens/devops-usage.js'

test('#202 页面声明缺省关（V1）', () => {
  assert.equal(PAGE_DECL.id, 'devops-usage')
  assert.equal(PAGE_DECL.defaultOn, false)
})

test('#202 读地址与深链词形', () => {
  assert.equal(usageStatusUrl(), 'v1/usage/status')
  assert.equal(usageSessionUrl('s1'), 'v1/usage/session?ref=s1')
  assert.equal(sessionRoute('session-abc'), 'session/session-abc')
  assert.equal(wfRoute('wf-a', 3), 'wf/wf-a/r/3')
  assert.deepEqual([...USAGE_OPS], ['session-list', 'session-get', 'session-usage', 'session-summary'])
  assert.equal(usageSummaryUrl(), 'v1/usage/summary?window=24h')
  assert.equal(usageSummaryUrl('7d', 'devops'), 'v1/usage/summary?window=7d&scope=devops')
  assert.equal(SUMMARY_WINDOW_DEFAULT, '24h')
  assert.deepEqual([...SUMMARY_WINDOWS], ['1h', '24h', '7d', '30d'])
})

test('#202 status 归一：失败=error 不冒充开启；成功保留开关与准入词形', () => {
  const off = normalizeStatus(null)
  assert.equal(off.state, 'error')
  assert.equal(off.enabled, false)
  const ok = normalizeStatus({ ok: true, data: { enabled: true, defaultOn: false, connector: 'connectops-magpie', schemeAdmission: 'green', ops: USAGE_OPS } })
  assert.equal(ok.state, 'ok')
  assert.equal(ok.enabled, true)
  assert.equal(ok.schemeAdmission, 'green')
})

test('#202 usage 归一：关=off；缺锚=empty 且 usage=null（V3 不伪造数值）', () => {
  const off = normalizeUsage({ ok: true, data: { state: 'off', reason: 'usage 追踪未开启' } })
  assert.equal(off.state, 'off')
  assert.equal(off.usage, null)
  const empty = normalizeUsage({ ok: true, data: { state: 'empty', reason: 'usage 锚未回填' } })
  assert.equal(empty.state, 'empty')
  assert.equal(empty.usage, null)
})

test('#202 usage 卡：关态不渲染（V1）；ok 渲染 token/model/耗时（V2）', () => {
  assert.equal(usageCardHtml({ state: 'off' }), '')
  const html = usageCardHtml({ state: 'ok', usage: { promptTokens: 12, completionTokens: 8, totalTokens: 20, model: 'gpt-x', elapsedMs: 3400 } })
  assert.match(html, /data-usage-state="ok"/)
  assert.match(html, /20/)
  assert.match(html, /gpt-x/)
  assert.match(html, /3\.4 s/)
})

test('#202 usage 卡：缺锚=空态文案，无数值词形（V3）', () => {
  const html = usageCardHtml(normalizeUsage({ ok: true, data: { state: 'empty', reason: 'usage 锚未回填' } }))
  assert.match(html, /usage 锚未回填/)
  assert.doesNotMatch(html, /data-usage-state="ok"/)
  assert.doesNotMatch(html, /totalTokens|promptTokens/)
})

test('#202 节点 session 行：sessionId 深链 #/session/:id；关态零 usage 卡（V2/V1）', () => {
  const node = { workflow: 'wf-a', run: 3, phase: 'develop', sessionId: 'session-abc', usageRef: 'magpie-7' }
  const offHtml = nodeSessionHtml(node, false, { state: 'ok', usage: { totalTokens: 9, model: 'm', elapsedMs: 1 } })
  assert.match(offHtml, /data-go="session\/session-abc"/)
  assert.doesNotMatch(offHtml, /usage-card/)
  const onHtml = nodeSessionHtml(node, true, { state: 'ok', usage: { totalTokens: 9, model: 'm', elapsedMs: 1 } })
  assert.match(onHtml, /usage-card/)
})

test('#202 节点行投影：只取带 sessionId 的 history 行，usageRef 原样透传', () => {
  const runs = { recent: [{ workflow: 'wf-a', run: 3, history: [
    { from: 'x', to: 'develop', sessionId: 'session-abc', usageRef: 'magpie-7' },
    { from: 'develop', to: 'build', sessionId: '' },
    { from: 'build', to: 'verify', sessionId: 'session-xyz' },
  ] }] }
  const rows = nodeRowsOf(runs)
  assert.equal(rows.length, 2)
  assert.equal(rows[0].sessionId, 'session-abc')
  assert.equal(rows[0].usageRef, 'magpie-7')
  assert.equal(nodeRowsOf(null).length, 0)
})

test('#202 产物片投影：程序名/run/会话/状态；缺记录=空态', () => {
  const rows = artifactsOf({ ok: true, data: { records: [{ Run: 7, Node: 'developer-system', Session: 'session-a', Status: 'spawned' }] } })
  assert.equal(rows.length, 1)
  assert.equal(rows[0].run, 7)
  assert.equal(rows[0].sessionId, 'session-a')
  assert.match(artifactsHtml([]), /暂无 developer 产物/)
})

test('#202 开关按钮词形与取值', () => {
  assert.match(toggleButtonHtml(false), /开启 usage 追踪/)
  assert.match(toggleButtonHtml(true), /关闭 usage 追踪/)
  assert.match(toggleButtonHtml(false), /data-usage-toggle="1"/)
})

test('#202 源码锚：api 暴露 usage 面；路由注册缺省关；usageOf 缺席=error 态', () => {
  const api = readFileSync(new URL('../src/core/api.js', import.meta.url), 'utf8')
  assert.match(api, /usageStatus: \(\) => request\('v1\/usage\/status'\)/)
  assert.match(api, /usageSession: \(ref\) => request\('v1\/usage\/session\?ref=/)
  assert.match(api, /usageSummary: \(window, scope\) => request\('v1\/usage\/summary\?window='/)
  assert.match(api, /usageToggle: \(enabled\) => request\('v1\/usage\/toggle'/)
  const main = readFileSync(new URL('../src/main.js', import.meta.url), 'utf8')
  assert.match(main, /\.route\('devops-usage', lazyScreen\('devopsUsage'\)\)/)
  /* T-UI-01（2026-12-04）：usage 追踪收进 sys「系统底层」折叠组；icon ⧉→◔（豆腐块清理）。 */
  assert.match(main, /\['devops-usage', 'usage 追踪', '◔'\]/)
  assert.equal(usageOf({}, 'nope').state, 'error')
})

test('#214 summary 归一：off/empty=summary null（optional 缺席不报错）；ok 保留协议词形', () => {
  const off = normalizeSummary({ ok: true, data: { state: 'off', reason: 'usage 追踪未开启' } })
  assert.equal(off.state, 'off')
  assert.equal(off.summary, null)
  const empty = normalizeSummary({ ok: true, data: { state: 'empty', reason: 'magpie 连接器未装配' } })
  assert.equal(empty.state, 'empty')
  assert.equal(empty.summary, null)
  const ok = normalizeSummary({ ok: true, data: { state: 'ok', summary: {
    window: '24h', sessions: 7, tokens: { in: 120, out: 80 }, byModel: { 'gpt-x': 200 },
    durationP50: 1200, durationP95: 4800, stopReasons: { end_turn: 6, error: 1 },
  } } })
  assert.equal(ok.state, 'ok')
  assert.equal(ok.summary.sessions, 7)
  assert.equal(ok.summary.tokens.in, 120)
  assert.equal(ok.summary.tokens.out, 80)
  assert.equal(ok.summary.byModel['gpt-x'], 200)
  assert.equal(ok.summary.durationP50, 1200)
  assert.equal(ok.summary.durationP95, 4800)
  assert.equal(ok.summary.stopReasons.end_turn, 6)
})

test('#214 summary 卡：关态不渲染（零展示）；empty=诚实「统计未启用」；ok 渲染总量/分位/分组', () => {
  assert.equal(summaryCardHtml({ state: 'off' }), '')
  const empty = summaryCardHtml(normalizeSummary({ ok: true, data: { state: 'empty', reason: 'magpie 连接器未装配' } }))
  assert.match(empty, /data-summary-state="empty"/)
  assert.match(empty, /统计未启用/)
  assert.doesNotMatch(empty, /data-summary-sessions/)
  const html = summaryCardHtml(normalizeSummary({ ok: true, data: { state: 'ok', summary: {
    window: '24h', sessions: 7, tokens: { in: 120, out: 80 }, byModel: { 'gpt-x': 200 },
    durationP50: 1200, durationP95: 4800, stopReasons: { end_turn: 6 },
  } } }))
  assert.match(html, /data-summary-state="ok"/)
  assert.match(html, /data-summary-sessions>7</)
  assert.match(html, /120\/80/)
  assert.match(html, /1\.2 s/)
  assert.match(html, /4\.8 s/)
  assert.match(html, /gpt-x/)
  assert.match(html, /end_turn/)
})

test('#214 summaryRows：按值降序、同值按键升序（渲染确定性）', () => {
  assert.deepEqual(summaryRows({ b: 2, a: 2, c: 9 }), [
    { key: 'c', value: 9 }, { key: 'a', value: 2 }, { key: 'b', value: 2 },
  ])
  assert.deepEqual(summaryRows(null), [])
})
