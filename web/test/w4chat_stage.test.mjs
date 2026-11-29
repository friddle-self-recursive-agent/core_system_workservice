// w4chat_stage.test.mjs —— #68 ① Agent 流程三阶段 tab 化（纯函数锚，零 DOM）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { stageTabModel, stageTabsHtml } from '../src/screens/chat.js'

test('stageTabModel：三阶段词形固定；ctxReady=tab1 完成、running=tab2 进行中、回整账=tab3 完成', () => {
  const early = stageTabModel({ ctxReady: false, running: false, writebacks: [] })
  assert.deepEqual(early.map((s) => s.n), [1, 2, 3])
  assert.deepEqual(early.map((s) => s.label), ['背景装配', '预算执行', '属性回整'])
  assert.deepEqual(early.map((s) => s.state), ['active', 'idle', 'idle'])

  const mid = stageTabModel({
    ctxReady: true, running: true, writebacks: [],
    chunks: [{ kind: 'Doc', scope: 'global', name: 'cli', score: 80 }],
  })
  assert.deepEqual(mid.map((s) => s.state), ['done', 'active', 'idle'])
  assert.equal(mid[0].chunks.length, 1)

  const done = stageTabModel({ ctxReady: true, running: false,
    writebacks: [{ resource: 'Doc/global/cli', at: '2026-11-29T00:00:00Z', tagsAdded: ['x'] }] })
  assert.deepEqual(done.map((s) => s.state), ['done', 'done', 'done'], '回整账在册=三段均可回看')
})

test('stageTabsHtml：阶段推进点亮、tab 可回看，tab 内容只在所属 tab 展开；缺席显式空态', () => {
  const model = stageTabModel({
    ctxReady: true, running: false, writebacks: [],
    chunks: [{ kind: 'Doc', scope: 'global', name: 'cli', score: 80, why: '入口文档' }],
    artifacts: [{ type: 'obj', kind: 'Doc', scope: 'global', name: 'plan', path: '' }],
  })
  const html = stageTabsHtml(model, 2)
  assert.match(html, /data-cc-stage-tab="1"[^>]*aria-selected="false"/, 'tab1 已完成可回看')
  assert.match(html, /data-cc-stage-tab="2"[^>]*aria-selected="true"/, 'tab2 当前')
  assert.match(html, /data-dockkit-tab/, 'dsh tab 锚')
  assert.match(html, /背景装配/)
  assert.match(html, /预算执行/)
  assert.match(html, /属性回整/)
  assert.match(html, /✓/, '完成标记')

  const tab1 = stageTabsHtml(model, 1)
  assert.match(tab1, /data-cc-stage-ref-name="cli"/, 'chunks 在 tab1 展开')
  assert.doesNotMatch(tab1, /data-cc-doc-name="plan"/, 'tab2 产物不串进 tab1')
  const tab2 = stageTabsHtml(model, 2)
  assert.match(tab2, /data-cc-doc-name="plan"/, '产物在 tab2')
  assert.doesNotMatch(tab2, /data-cc-stage-ref-name="cli"/, 'tab1 chunks 不串进 tab2')

  const empty = stageTabsHtml(stageTabModel({}), 3)
  assert.match(empty, /暂无/, '无数据=诚实空态不编造')
})
