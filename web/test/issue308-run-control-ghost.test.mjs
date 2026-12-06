// issue308-run-control-ghost.test.mjs —— #308 paintTraceCards 幽灵调用回归：
// paintRunControl() 未定义（run 控制绘制已由 paintRunControlBox 承担）→
// paintTraceCards 抛 ReferenceError → relations / raw-sessions 后续区块不渲染。
// 修复=删幽灵调用；本测试以 mock DOM + mock runTrace 实跑 paintTraceCards 全流程，
// 断言不抛错且后续区块 innerHTML 照常写入。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const src = readFileSync(new URL('../src/screens/workflows.js', import.meta.url), 'utf8')

test('#308 源码锚：paintTraceCards 内不再有 paintRunControl() 幽灵调用', () => {
  const body = src.slice(src.indexOf('const paintTraceCards'), src.indexOf('/* 2026-12-05 用户令：运行画布删除'))
  assert.doesNotMatch(body, /(?<!Box)\bpaintRunControl\s*\(/, 'paintRunControl() 幽灵调用已删除（未定义标识符）')
  assert.match(body, /paintRunControlBox\(\)/, 'run 控制绘制仍由 paintRunControlBox 承担')
})

const fakeEl = (mark) => ({
  __mark: mark, __html: '',
  set innerHTML(v) { this.__html = String(v); this.__written = (this.__written || 0) + 1 },
  get innerHTML() { return this.__html },
  isConnected: true,
  querySelectorAll: () => [],
  setAttribute() {},
})

// 从源码截取 paintTraceCards 闭包（const 声明 → 函数体），以显式依赖参数实跑。
const paintSrc = src.slice(src.indexOf('const paintTraceCards'), src.indexOf('/* 2026-12-05 用户令：运行画布删除'))
  .trim().replace(/;$/, '')
const makePaintTraceCards = (deps) => new Function(
  'el', 'run', 'runTrace', 'ctx', 'tr', 'esc',
  'runTriggerTraceHtml', 'runStatsCardHtml', 'paintRunControlBox',
  'runRelationsGraphHtml', 'runRawSessionsHtml', 'extractSessionLogRaw',
  'return ' + paintSrc.replace(/^const paintTraceCards = /, ''),
)(...deps)

const RUN = { workflow: 'gh-issue-trigger', run: 308, status: 'converged', trigger: { kind: 'issue' } }
const TRACE = { data: { run: { workflow: 'gh-issue-trigger', nodeArtifacts: [] } } }

test('#308 实跑 paintTraceCards 全流程不抛错，后续区块照常渲染', async () => {
  const els = {}
  const el = {
    isConnected: true,
    querySelector: (sel) => (els[sel] ||= fakeEl(sel)),
    querySelectorAll: () => [],
  }
  const htmlOf = (sel) => '<div>' + sel + '</div>'
  let boxCalls = 0
  const paint = makePaintTraceCards([
    el, RUN, TRACE,
    { store: { objects: () => [] }, api: { object: async () => ({ ok: true, data: { content: 'x' } }) } },
    (s) => s, (s) => String(s),
    htmlOf, htmlOf,
    () => { boxCalls++ },
    htmlOf, htmlOf,
    (y) => String(y || ''),
  ])
  await paint() // 修复前：此处抛 ReferenceError: paintRunControl is not defined
  assert.equal(boxCalls, 1, 'paintRunControlBox 恰好执行一次')
  assert.ok(els['[data-run-relations]'].__written, 'relations 区块照常渲染')
  assert.ok(els['[data-run-raw-sessions]'].__written, 'raw-sessions 区块照常渲染')
  assert.ok(els['[data-run-trigger-trace]'].__written && els['[data-run-stats]'].__written, '前置区块照常渲染')
})
