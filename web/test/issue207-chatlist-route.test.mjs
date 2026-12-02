/* issue207-chatlist-route.test.mjs —— #207 追补（2026-12-02 用户令）：
 * list 与详情路由分家：#/chatlist[/:agent] = list（canonical），#/session/:id = 详情；
 * agent 词形入口只做过滤上下文，不被当成会话名或详情页。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { listAgentOf, filterByAgent, chatListShellHtml } from '../src/screens/chat.js'

test('#207 listAgentOf：只有 chatlist 路由带 agent 词，其它路由一律空串', () => {
  assert.equal(listAgentOf('chatlist', { agent: 'core-headless' }), 'core-headless')
  assert.equal(listAgentOf('chatlist', {}), '')
  assert.equal(listAgentOf('chat', { agent: 'core-headless' }), '', '#/chat 是旧词形，不算 list 入口')
  assert.equal(listAgentOf('session', { id: 'abc' }), '', '详情路由不是 list')
  assert.equal(listAgentOf('', null), '')
})

test('#207 filterByAgent：有 agent 字段才过滤；无字段=列全部（不给假空清单）', () => {
  const scopedItems = [
    { sessionId: 's1', agent: 'core-headless', title: 'A' },
    { sessionId: 's2', agent: 'other', title: 'B' },
  ]
  const a = filterByAgent(scopedItems, 'core-headless')
  assert.equal(a.scoped, true)
  assert.deepEqual(a.items.map((x) => x.sessionId), ['s1'])

  const unscoped = [{ sessionId: 's1', title: 'A' }, { sessionId: 's2', title: 'B' }]
  const b = filterByAgent(unscoped, 'core-headless')
  assert.equal(b.scoped, false, '数据面无 agent 字段=不过滤')
  assert.equal(b.items.length, 2, '宁可列全部也不给假空清单')

  const c = filterByAgent(scopedItems, '')
  assert.equal(c.scoped, false)
  assert.equal(c.items.length, 2)
})

test('#207 chatListShellHtml：agent 入口写明是谁的会话 + 回「全部会话」出口，且不把 agent 当会话名', () => {
  const plain = chatListShellHtml()
  assert.match(plain, /data-cc-list/, 'list 清单槽在册')
  assert.match(plain, /选择一个会话继续/, '默认副标题=人话')
  assert.doesNotMatch(plain, /全部会话/, '无 agent 上下文时不出现「全部会话」返回出口')

  const scoped = chatListShellHtml('core-headless')
  assert.match(scoped, /core-headless 的会话（点条目进详情）/, '副标题说清 agent 语境')
  assert.match(scoped, /data-go="chatlist"/, '有回「全部会话」的出口')
  assert.match(scoped, /data-cc-list/, '仍是 list 骨架')
  assert.doesNotMatch(scoped, /data-cc-tr|data-cc-text|data-cc-sessions/, 'list 页无转录/composer/侧栏')
})
