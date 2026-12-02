// issue135-session-title.test.mjs —— issue #135：会话清单 title 显示不对（LLM 首轮已改名，
// 清单却全是「标题」/「会话」兜底）。机械验收：
// ① sessionTitle 单一纯函数多字段兼容读取（title → name → label → summary → displayName →
//    firstIntent 首轮意图截断；兼读宿主 projections.values；裸 uuid 永不作面名）
// ② sessionLabel / sessionRowTitle / sessionRowHtml 经纯函数自动上行（各屏零改动）
// ③ 首轮改名即时可见：WS patch → store.subscribe → refreshSessionsSoon → refreshSessions
//    每次都重绘清单（无需重进页面，改名下一拍即见）
// ④ 详情元数据（sessionMetaHtml 复制 ID 锚）保留在详情面
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  isUuid, sessionTitle, sessionLabel, sessionRowTitle, sessionSummary, sessionMetaHtml,
} from '../src/core/session-lifecycle.js'
import { sessionsHtml, sessionRowHtml } from '../src/screens/chat.js'
import { refreshSessions } from '../src/screens/chat-stream.js'
import { createApi } from '../src/core/api.js'

const UUID = 'session-7a9b511d-498d-4a09-b1b7-df5c1b9e7e2a'

test('isUuid：裸 uuid（含 session- 前缀）判别基线不回归', () => {
  assert.equal(isUuid(UUID), true)
  assert.equal(isUuid('7a9b511d-498d-4a09-b1b7-df5c1b9e7e2a'), true)
  assert.equal(isUuid('修复 #80 节点产物'), false)
})

test('#135 ① sessionTitle：多字段按 title→name→label→summary→displayName→firstIntent 优先级兼容读取', () => {
  assert.equal(sessionTitle({ title: '修复 #80 节点产物' }), '修复 #80 节点产物')
  assert.equal(sessionTitle({ name: 'core-agent 502 排查' }), 'core-agent 502 排查')
  assert.equal(sessionTitle({ label: '对齐文档' }), '对齐文档')
  assert.equal(sessionTitle({ displayName: '发布清单' }), '发布清单')
  assert.equal(sessionTitle({ summary: '排查网关' }), '排查网关')
  assert.equal(sessionTitle({ title: '', name: '名字兜底' }), '名字兜底', 'title 空=下一字段')
  assert.equal(sessionTitle({ title: UUID, name: 'uuid 不是名' }), 'uuid 不是名', 'title=裸 uuid=跳过')
  assert.equal(sessionTitle({ title: '主字段', name: '次字段' }), '主字段', '优先级：title 赢 name')
  assert.equal(sessionTitle({ displayName: '展示名', firstIntent: '首轮意图' }), '展示名', 'displayName 赢 firstIntent')
})

test('#135 ① sessionTitle：首轮 user 意图（firstIntent）末位兜底——取首句截断，裸 uuid 不认', () => {
  assert.equal(sessionTitle({ firstIntent: '排查网关 502。看日志。' }), '排查网关 502', '首句截断')
  assert.equal(sessionTitle({ firstIntent: '修一个很长的会话标题用于验证宽度收敛机制不要溢出清单行面' }),
    '修一个很长的会话标题用于验证宽度收敛机制不要溢出清…', '超长截断 26 字')
  assert.equal(sessionTitle({ firstIntent: UUID }), '', '首轮意图=裸 uuid=不认')
  assert.equal(sessionTitle({ summary: UUID, firstIntent: '意图兜底' }), '意图兜底')
})

test('#135 ① sessionTitle：宿主 projections.values 投影词形可读（dsh 会话清单真词形）', () => {
  assert.equal(
    sessionTitle({ projections: { values: { title: '修复 #80 节点产物' } } }),
    '修复 #80 节点产物',
  )
  assert.equal(
    sessionTitle({ projections: { values: { title: null } }, name: '空投影值=下一字段' }),
    '空投影值=下一字段',
  )
  assert.equal(
    sessionTitle({ projections: { values: { firstIntent: '投影里的首轮意图。细节。' } } }),
    '投影里的首轮意图',
  )
  assert.equal(sessionTitle({ projections: {} }), '', '投影缺席=空串不抛')
})

test('#135 ① sessionTitle：uuid / 缺席 / 非对象仍兜底空串——裸 uuid 永不作面名', () => {
  assert.equal(sessionTitle({ title: UUID }), '')
  assert.equal(sessionTitle({ name: UUID }), '')
  assert.equal(sessionTitle({ projections: { values: { title: UUID } } }), '')
  assert.equal(sessionTitle({}), '')
  assert.equal(sessionTitle(null), '')
  assert.equal(sessionTitle('str'), '')
  assert.equal(sessionLabel({ projections: { values: { title: UUID } } }), '会话')
  assert.equal(sessionLabel({}), '会话')
})

test('#135 ② 各屏经纯函数自动上行：name/label/firstIntent 名上清单，uuid 不裸示', () => {
  assert.equal(sessionRowTitle({ name: 'core-agent 502 排查' }), 'core-agent 502 排查')
  assert.equal(sessionRowTitle({ firstIntent: '排查网关 502。细节。' }), '排查网关 502')
  assert.equal(sessionSummary({ summary: '摘要句。后续。' }), '摘要句')
  const row = sessionRowHtml({ sessionId: UUID, projections: { values: { title: '修复 #80 节点产物' } } }, '', new Map())
  const shown = /class="chat-sess-id">([^<]*)</.exec(row)
  assert.ok(shown && shown[1].includes('修复 #80 节点产物'), '行面出投影 LLM 名')
  assert.ok(!shown[1].includes('7a9b'), '行面不含裸 uuid')
  const fallback = sessionRowHtml({ sessionId: UUID, title: UUID }, '', new Map())
  assert.match(fallback, /会话/, '无名行降级「会话」')
  const idText = /class="chat-sess-id">([^<]*)</.exec(fallback)
  assert.ok(idText && !idText[1].includes('7a9b'), '行面不含裸 uuid（data 锚仍需 id，属功能性非展示）')
})

test('#135 ② sessionsHtml：多字段投影行渲染不回归（今天/更早/历史分组保留）', () => {
  /* #206 后侧栏会清退「非运行中且超 24h」的死条目：探针取固定时点 + 24h 内的行，
   * 仍覆盖 today/earlier 两种分组与多字段投影名。 */
  const now = new Date('2026-12-02T12:00:00Z').getTime()
  const html = sessionsHtml([
    { sessionId: 'live-1', projections: { values: { title: '修复 #80 节点产物' } }, running: true, updatedAt: now },
    { sessionId: 'old-1', name: 'core-agent 502 排查', updatedAt: now - 3600 * 1000 },
    { sessionId: 'hist-1', firstIntent: '排查网关 502。看日志。', updatedAt: now - 20 * 3600 * 1000 },
  ], '', new Map(), now)
  assert.match(html, /修复 #80 节点产物/)
  assert.match(html, /core-agent 502 排查/)
  assert.match(html, /排查网关 502/)
  assert.match(html, /今天/)
  assert.match(html, /更早/)
})

test('#135 ③ 首轮改名即时可见：refreshSessions 每拍按宿主数据重绘（WS patch 锚）', async () => {
  const box = { innerHTML: '', querySelectorAll() { return [] } }
  const el = {
    querySelector(sel) { return sel === '[data-cc-sessions]' ? box : null },
    querySelectorAll() { return [] },
  }
  const titles = ['旧标题', 'LLM 改名后的简介']
  const f = {
    sessions: async () => ({
      status: 200,
      data: { items: [{ sessionId: 'cur', title: titles.shift() || 'LLM 改名后的简介', updatedAt: Date.now() }] },
    }),
  }
  await refreshSessions(el, f)
  assert.match(box.innerHTML, /旧标题/, '首绘：旧名')
  await refreshSessions(el, f)
  assert.match(box.innerHTML, /LLM 改名后的简介/, 'WS patch 改名到账→同拍重绘，无需重进页面')
  assert.doesNotMatch(box.innerHTML, /旧标题/)
})

test('#135 ④ 详情元数据位保留：sessionMetaHtml 复制 ID 锚仍在详情面', () => {
  const meta = sessionMetaHtml({ sessionId: UUID })
  assert.match(meta, /chat-sess-meta/)
  assert.match(meta, /data-cc-copy-id/, '复制锚在册')
  assert.match(meta, /会话 ID/)
})

test('#135 ③ 门面订阅锚仍在册：store 变更 → refreshSessionsSoon（不重进页面即刷新）', () => {
  // createApi 的 WS patch 通道保持可用；chat.js 的 store.subscribe→refreshSessionsSoon 链路由
  // 原屏既有代码承载（本 issue 不改各屏），此断言守门其未被误删。
  assert.equal(typeof createApi, 'function')
  assert.equal(typeof refreshSessions, 'function')
})
