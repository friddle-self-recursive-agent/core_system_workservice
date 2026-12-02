// session-lifecycle.test.mjs —— issue #67 会话生命周期一批机械验收：
// ① LLM 整理名（uuid 不裸示，仅详情元数据）/ ② 历史默认收起 / ③ 归档只读行 /
// ④ rootAgent.defaultTasks scheme 投影（对象缺席=内置三问兜底）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { isUuid, sessionTitle, sessionLabel, isArchived, sessionMetaHtml } from '../src/core/session-lifecycle.js'
import { sessionsHtml, sessionRowHtml } from '../src/screens/chat.js'
import { defaultTasksOf, heroComposerHtml } from '../src/screens/home.js'
import { FIO_QUESTIONS } from '../src/core/fio-intro.js'

const UUID = 'session-7a9b511d-498d-4a09-b1b7-df5c1b9e7e2a'

test('isUuid：裸 uuid（含 session- 前缀）判别，中文短名不是 uuid', () => {
  assert.equal(isUuid(UUID), true)
  assert.equal(isUuid('7a9b511d-498d-4a09-b1b7-df5c1b9e7e2a'), true)
  assert.equal(isUuid('找 core_design 的 rule 文档'), false)
  assert.equal(isUuid(''), false)
})

test('sessionTitle/sessionLabel：LLM 名优先，裸 uuid 降级为「会话」兜底', () => {
  assert.equal(sessionTitle({ title: '找 core_design 的 rule 文档' }), '找 core_design 的 rule 文档')
  assert.equal(sessionTitle({ title: UUID }), '', '裸 uuid 不认作标题')
  assert.equal(sessionLabel({ title: UUID }), '会话')
  assert.equal(sessionLabel({}), '会话')
})

test('isArchived：只认显式终态信号，无信号不猜（避免误锁活会话）', () => {
  assert.equal(isArchived({ state: 'ended' }), true)
  assert.equal(isArchived({ status: 'timeout' }), true)
  assert.equal(isArchived({ archived: true }), true)
  assert.equal(isArchived({ running: true }), false)
  assert.equal(isArchived({ running: false }), false, '仅 running=false 不足以判归档')
  assert.equal(isArchived(null), false)
})

test('sessionMetaHtml：uuid 只读进详情元数据 + 复制锚，注入转义', () => {
  const html = sessionMetaHtml({ sessionId: UUID })
  assert.match(html, /data-cc-meta-id="session-7a9b/)
  assert.match(html, /data-cc-copy-id/, '复制锚在册')
  assert.match(html, /会话 ID/, '元数据标注')
  assert.doesNotMatch(sessionMetaHtml({ sessionId: '<img src=x>' }), /<img src=x>/, '注入转义')
})

test('sessionRowHtml：清单行裸 uuid 不现，LLM 名在册；归档行带 data-archived', () => {
  const row = sessionRowHtml({ sessionId: 's-1', title: '找文档', running: true }, '', new Map())
  const shown = /class="chat-sess-id">([^<]*)</.exec(row)
  assert.ok(shown && shown[1].includes('找文档') && !shown[1].includes('s-1'), '行面文本出 LLM 名不出裸 id')
  assert.match(row, /chat-dot live/, '运行中词形保持')
  const fallback = sessionRowHtml({ sessionId: UUID, title: UUID }, '', new Map())
  assert.match(fallback, /会话/, '裸 uuid 行降级为「会话」')
  const idText = /class="chat-sess-id">([^<]*)</.exec(fallback)
  assert.ok(idText && !idText[1].includes('7a9b'), '行面文本不含裸 uuid（data 锚仍需 id，属功能性非展示）')
  const archived = sessionRowHtml({ sessionId: 's-2', title: '历史', state: 'ended' }, '', new Map())
  assert.match(archived, /data-archived="1"/)
  assert.match(archived, /已归档/)
})

test('sessionsHtml：已归档会话默认收起（details 无 open），进行中仍 today/earlier 分组', () => {
  /* #206：非运行中且超 24h 的死条目会清退，探针取固定时点 + 24h 内活跃行。 */
  const now = new Date('2026-12-02T12:00:00Z').getTime()
  const html = sessionsHtml([
    { sessionId: 'live-1', title: '进行中', running: true, updatedAt: now },
    { sessionId: 'today-1', title: '今天的', updatedAt: now - 3600 * 1000 },
    { sessionId: 'old-1', title: '更早的', updatedAt: now - 20 * 3600 * 1000 },
    { sessionId: 'arch-1', title: '历史一', state: 'ended', updatedAt: now - 2 * 24 * 3600 * 1000 },
    { sessionId: 'arch-2', title: '历史二', state: 'archived', updatedAt: now - 3 * 24 * 3600 * 1000 },
  ], '', new Map(), now)
  assert.match(html, /今天/)
  assert.match(html, /更早/)
  assert.match(html, /data-sess-pick="live-1"/)
  assert.match(html, /class="chat-history"/, '历史组在册')
  assert.doesNotMatch(html, /<details class="chat-history" open/, '默认收起（无 open）')
  assert.match(html, /已归档会话（2）/)
  assert.match(html, /data-sess-pick="arch-1" data-archived="1"/, '归档行带只读标记')
  assert.match(html, /data-sess-pick="arch-2" data-archived="1"/)
})

test('defaultTasksOf：rootAgent.defaultTasks scheme 投影，缺席/空=内置三问兜底', () => {
  const yaml = 'apiVersion: core/v1\nkind: Agent\nmetadata:\n  name: root-agent\nspec:\n  defaultTasks:\n    - "Fio 是啥？"\n    - "换个问法"\n'
  assert.deepEqual(defaultTasksOf(yaml), ['Fio 是啥？', '换个问法'])
  assert.deepEqual(defaultTasksOf('kind: Agent\nspec: {}\n'), FIO_QUESTIONS, 'defaultTasks 缺席=内置兜底')
  assert.deepEqual(defaultTasksOf('kind: Agent\nspec:\n  defaultTasks: []\n'), FIO_QUESTIONS, '空列表=内置兜底')
  assert.deepEqual(defaultTasksOf(null), FIO_QUESTIONS, '对象缺席=内置兜底')
})

test('heroComposerHtml：默认三问是 scheme 投影入参，更多示例折叠保留', () => {
  const html = heroComposerHtml(['甲？', '乙？', '丙？'])
  assert.match(html, /data-home-sample="甲？"/)
  assert.match(html, /data-home-sample="丙？"/)
  assert.equal((html.match(/data-home-sample=/g) || []).length, 7, '三问 + 更多示例四项')
  assert.match(html, /class="home-samples"/, 'scheme 注水容器在册')
})
