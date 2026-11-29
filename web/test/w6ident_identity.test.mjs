// w6ident_identity.test.mjs —— #91 身份错配机械锚：
// ① URL 参数只认正整数 run 号；② store 精确取 run，252 不在册绝不渲染 #255；
// ③ /r/252 /r/253 /r/255 各自独立、hero 编号恒等于 URL 号；④ 错配显式空态。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  runSeqOf, parseRunSeq, runIdentityOf, runMissingHtml, heroNoHtml,
} from '../src/screens/run-identity.js'
import { runRouteParams, runRouteResolve, w6RunRoute } from '../src/screens/router.js'
import { setLocale } from '../src/core/i18n.js'

setLocale('zh')

// 现场三 run：store 窗口只有 #255（首条），#252/#253 不在窗口（后端真值存在）。
const W = [
  { workflow: 'gh-issue-trigger', run: 255, phase: 'Feedback', status: 'converged' },
  { workflow: 'gh-issue-trigger', run: 254, phase: 'Planning', status: 'done' },
]

test('w6ident ①parseRunSeq：只认正整数；小数/符号/空/溢出一律不合法', () => {
  assert.equal(parseRunSeq('252'), 252)
  assert.equal(parseRunSeq(' 253 '), 253)
  for (const bad of ['', 'abc', '25.5', '-1', '0', '252a', '1e3', null, undefined, Number.MAX_SAFE_INTEGER + '0']) {
    assert.equal(parseRunSeq(bad), null, String(bad) + ' 不是合法 run 号')
  }
})

test('w6ident ①runSeqOf：run/no/runNo 三投影兼容，缺号空串', () => {
  assert.equal(runSeqOf({ run: 252 }), '252')
  assert.equal(runSeqOf({ no: '253' }), '253')
  assert.equal(runSeqOf({ runNo: 254 }), '254')
  assert.equal(runSeqOf({}), '')
  assert.equal(runSeqOf(null), '')
})

test('w6ident ②runIdentityOf：252 不在册→mismatch（候选 255 不得顶替）', () => {
  const v = runIdentityOf(W, 'gh-issue-trigger', '252')
  assert.equal(v.ok, false)
  assert.equal(v.reason, 'mismatch', '同工作流有别的 run——顶替高风险')
  assert.deepEqual(v.candidates, ['255', '254'])
  assert.equal(v.run, undefined, '绝不返回窗口首条 #255')
  const hit = runIdentityOf(W, 'gh-issue-trigger', '255')
  assert.equal(hit.ok, true)
  assert.equal(hit.run.run, 255)
  const none = runIdentityOf([], 'gh-issue-trigger', '252')
  assert.equal(none.reason, 'missing')
})

test('w6ident ②错位工作流不会被顶替：名字不符的 run 不是身份命中', () => {
  const rows = [{ workflow: 'bug-lifecycle', run: 252, phase: 'Idle', status: 'running' }]
  const v = runIdentityOf(rows, 'gh-issue-trigger', '252')
  assert.equal(v.ok, false)
  assert.equal(v.run, undefined)
})

test('w6ident ③三条深链各自独立：编号一致、内容不串', () => {
  const rows = W.concat([
    { workflow: 'gh-issue-trigger', run: 252, phase: 'Planning', status: 'suspended', suspendWhy: 'fanout' },
    { workflow: 'gh-issue-trigger', run: 253, phase: 'Executing', status: 'suspended', suspendWhy: 'service' },
  ])
  for (const [no, status, why] of [['252', 'suspended', 'fanout'], ['253', 'suspended', 'service'], ['255', 'converged', '']]) {
    const hit = runIdentityOf(rows, 'gh-issue-trigger', no)
    assert.equal(hit.ok, true, '#/' + no + ' 必须命中自己')
    assert.equal(String(hit.run.run), no, 'hero 编号=' + no)
    assert.equal(hit.run.status, status, '#/' + no + ' 内容独立')
    assert.equal(String(hit.run.suspendWhy || ''), why)
  }
  const hero = heroNoHtml('252')
  assert.match(hero, /#252/)
  assert.doesNotMatch(hero, /255/, 'hero 号恒等于 URL 号')
})

test('w6ident ④错配空态：显式「不在册」+ 编号=URL 号，没有别的 run 内容', () => {
  const html = runMissingHtml({ name: 'gh-issue-trigger', no: '252', reason: 'mismatch' })
  assert.match(html, /#252/, 'hero 仍显示 URL 号')
  assert.match(html, /运行记录不在册/)
  assert.match(html, /不会拿它们顶替本页/)
  assert.doesNotMatch(html, /#255|#254/, '空态不渲染候选 run 编号')
  assert.doesNotMatch(html, /Forward|去处理这条审批/, '空态无审批动作')
})

test('w6ident 深链入参校验：坏编号不进渲染', () => {
  assert.deepEqual(runRouteParams({ name: 'x', n: '252' }), { ok: true, name: 'x', no: 252, reason: '' })
  assert.equal(runRouteParams({ name: 'x', n: 'abc' }).reason, 'bad-run-no')
  assert.equal(runRouteParams({ name: '', n: '252' }).reason, 'missing-name')
  assert.equal(runRouteParams({}).reason, 'missing-name')
})

test('w6ident runRouteResolve：store 精确取；不在册带 candidates', () => {
  const ctx = { store: { runs: () => W } }
  const hit = runRouteResolve(ctx, { name: 'gh-issue-trigger', n: '255' })
  assert.equal(hit.ok, true)
  assert.equal(hit.from, 'store')
  assert.equal(hit.run.run, 255)
  const miss = runRouteResolve(ctx, { name: 'gh-issue-trigger', n: '252' })
  assert.equal(miss.ok, false)
  assert.equal(miss.reason, 'mismatch')
  assert.deepEqual(miss.candidates, ['255', '254'])
})

test('w6ident w6RunRoute 同步命中：把精确 run 交给 renderFn，不触发 API', () => {
  const calls = []
  const el = { innerHTML: '' }
  const ctx = {
    store: { runs: () => W },
    api: { workflowRuns: () => { throw new Error('命中 store 不应现读') } },
  }
  const handled = w6RunRoute(el, ctx, { name: 'gh-issue-trigger', n: '255' },
    (e, c, name, no, run) => calls.push([name, no, run && run.run]))
  assert.equal(handled, true)
  assert.deepEqual(calls, [['gh-issue-trigger', 255, 255]])
  assert.equal(el.innerHTML, '', '命中不覆盖渲染')
})

test('w6ident w6RunRoute 坏号：空态且不渲染任何 run', () => {
  const calls = []
  const el = { innerHTML: '' }
  const ctx = { store: { runs: () => W } }
  const handled = w6RunRoute(el, ctx, { name: 'gh-issue-trigger', n: 'oops' },
    () => calls.push('render'))
  assert.equal(handled, true)
  assert.equal(calls.length, 0)
  assert.match(el.innerHTML, /运行记录不在册/)
})
