// w6ident_route.test.mjs —— #91 router 现读兜底机械锚：
// ① store 缺号走 API 按号现读，命中交给 renderFn；② API 也缺→诚实空态；
// ③ 迟到注水（路由已切走 el.isConnected=false）不覆盖新屏；④ 空态不顶替。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { w6RunRoute } from '../src/screens/router.js'
import { setLocale } from '../src/core/i18n.js'

setLocale('zh')

const W = [{ workflow: 'gh-issue-trigger', run: 255, phase: 'Feedback', status: 'converged' }]
const R252 = { workflow: 'gh-issue-trigger', run: 252, phase: 'Planning', status: 'suspended', suspendWhy: 'fanout' }
const ctxOf = (rows, api) => ({ store: { runs: () => rows }, api })
const tick = () => new Promise((r) => setTimeout(r, 0))

test('w6ident store 缺号 → API 按号现读命中：交给 renderFn 的是 #252 本身', async () => {
  const seen = []
  const el = { innerHTML: '', isConnected: true }
  const ctx = ctxOf(W, { workflowRuns: async () => ({ ok: true, data: { runs: [W[0], R252] } }) })
  const handled = w6RunRoute(el, ctx, { name: 'gh-issue-trigger', n: '252' },
    (e, c, name, no, run) => seen.push([name, no, run && run.run]))
  assert.equal(handled, true)
  assert.match(el.innerHTML, /运行记录不在册/, '首帧诚实空态，不用 #255 顶替')
  await tick()
  assert.deepEqual(seen, [['gh-issue-trigger', 252, 252]], '现读命中后才渲染真 run')
})

test('w6ident API 也取不到：空态保持，renderFn 零调用', async () => {
  const seen = []
  const el = { innerHTML: '', isConnected: true }
  const ctx = ctxOf(W, { workflowRuns: async () => ({ ok: true, data: { runs: W } }) })
  w6RunRoute(el, ctx, { name: 'gh-issue-trigger', n: '252' }, () => seen.push('render'))
  await tick()
  assert.equal(seen.length, 0)
  assert.match(el.innerHTML, /运行记录不在册/)
  assert.doesNotMatch(el.innerHTML, /#255/, '不显示窗口首条')
})

test('w6ident API 读失败：保留诚实空态，不装成功、不静默顶替', async () => {
  const seen = []
  const el = { innerHTML: '', isConnected: true }
  const ctx = ctxOf(W, { workflowRuns: async () => ({ ok: false, status: 503, error: 'face 未接线' }) })
  w6RunRoute(el, ctx, { name: 'gh-issue-trigger', n: '253' }, () => seen.push('render'))
  await tick()
  assert.equal(seen.length, 0)
  assert.match(el.innerHTML, /运行记录不在册/)
})

test('w6ident 迟到注水丢弃：路由切走后命中也不覆盖新屏', async () => {
  const seen = []
  const el = { innerHTML: '', isConnected: true }
  let resolve
  const api = { workflowRuns: () => new Promise((r) => { resolve = r }) }
  const ctx = ctxOf(W, api)
  w6RunRoute(el, ctx, { name: 'gh-issue-trigger', n: '252' }, () => seen.push('render'))
  el.isConnected = false // 用户已切走深链
  resolve({ ok: true, data: { runs: [R252] } })
  await tick()
  assert.equal(seen.length, 0, '迟到命中不覆盖新屏')
  assert.match(el.innerHTML, /运行记录不在册/)
})

test('w6ident 非 run 深链不接管：返回 false 交回路由其它分支', () => {
  const el = { innerHTML: '' }
  assert.equal(w6RunRoute(el, { store: { runs: () => W } }, {}, () => {}), false)
  assert.equal(w6RunRoute(el, { store: { runs: () => W } }, { name: 'x' }, () => {}), true, '有 name 无 n=坏深链，接管为空态')
})
