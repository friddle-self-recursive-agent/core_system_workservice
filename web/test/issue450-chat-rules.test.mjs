/* issue450-chat-rules.test.mjs —— #450 G4 chat 规则记忆面源码侧单测锚。
 *
 * 背景（#450 G4）：dsh 有 skills（bug-gh-policy/doc-layering/chat-first-ops…），chat 无对应
 * 物——规则只在 prompt 注入时在场，chat 内查不到「当前生效规则」。本面：state 面扩 rules 投影
 * （后端 sessionchat.effectiveRulesView——现值直读 Session.Knowledge）+ chat 右栏规则卡
 * （chat-rules450.js 纯函数）。与 #443 scope 绑定同构：只投影本会话现值，不装卸不编辑。
 *
 * 覆盖：① 规则锚清单投影+深链锚；② 普通会话=显式未注入（不冒充「无规则」）；
 * ③ 装配失败 error 因由行；④ 动态文本全 esc；⑤ 空锚=诚实空态行；⑥ 挂载读失败=槽空。
 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { normalizeRulesView, rulesCardHtml } from '../src/screens/chat-rules450.js'

test('#450 G4 ① 规则锚清单投影：present+agent+逐条深链锚（#/obj/Rule 词形）', () => {
  const m = normalizeRulesView({
    present: true, agent: 'devops-core-agent', scope: 'devops',
    rules: ['rule/rule_eng', 'rule/rule_ux', 'rule/rule_ctx'],
    text: '[知识内核 · devops-core-agent] 域=devops',
  })
  const html = rulesCardHtml(m)
  assert.equal(m.present, true)
  assert.equal(m.rules.length, 3)
  assert.match(html, /data-chat-rules-card/)
  assert.match(html, /data-rules-present="true"/)
  assert.match(html, /data-rules-agent="devops-core-agent"/)
  assert.match(html, /obj\/Rule\/devops\/rule_eng/)
  assert.match(html, /rule\/rule_eng/)
  assert.match(html, /rule\/rule_ctx/)
})

test('#450 G4 ② 普通会话=显式未注入词形（present=false + reason），不冒充「无规则」', () => {
  const html = rulesCardHtml(normalizeRulesView({ present: false, reason: '普通会话（无 agent 知识内核——未注入任何规则）' }))
  assert.match(html, /data-rules-present="false"/)
  assert.match(html, /未注入/)
  assert.match(html, /普通会话/)
  const empty = rulesCardHtml(normalizeRulesView(null))
  assert.match(empty, /data-rules-present="false"/)
})

test('#450 G4 ③ 装配失败 error 因由随卡显式（不静默降级成无知识）', () => {
  const html = rulesCardHtml(normalizeRulesView({
    present: true, agent: 'x', error: 'Agent 声明不可读：boom',
  }))
  assert.match(html, /data-rules-error/)
  assert.match(html, /Agent 声明不可读：boom/)
})

test('#450 G4 ④ 动态文本全 esc（锚名/agent/error 不裸插）', () => {
  const html = rulesCardHtml(normalizeRulesView({
    present: true, agent: '<img src=x onerror=alert(1)>',
    rules: ['rule/<b>evil</b>'], error: '<script>x</script>',
  }))
  assert.ok(!html.includes('<img src=x'))
  assert.ok(!html.includes('<b>evil</b>'))
  assert.ok(!html.includes('<script>x</script>'))
  assert.match(html, /&lt;b&gt;evil/)
})

test('#450 G4 ⑤ 空锚=诚实空态行（不编造规则名）；坏载荷=普通会话词形', () => {
  const html = rulesCardHtml(normalizeRulesView({ present: true, agent: 'x', rules: [] }))
  assert.match(html, /data-rules-empty/)
  assert.match(html, /未注入规则锚/)
  const bad = normalizeRulesView('oops')
  assert.equal(bad.present, false)
  assert.deepEqual(bad.rules, [])
})

test('#450 G4 ⑥ 挂载：读失败=槽空；无 sessionId=槽空（不冒充任何词形）', async () => {
  const { mountRulesCard } = await import('../src/screens/chat-rules450.js')
  const mkBox = () => {
    const slot = { set innerHTML(v) { this._html = v }, get innerHTML() { return this._html || '' } }
    return { querySelector: (sel) => (sel === '[data-chat-rules-slot]' ? slot : null), _slot: slot }
  }
  const box = mkBox()
  await mountRulesCard(box, { request: async () => { throw new Error('net down') } }, '#/session/s1', 's1')
  assert.equal(box._slot.innerHTML, '')
  const box2 = mkBox()
  await mountRulesCard(box2, { request: async () => ({ ok: true }) }, '#/session/s1', '')
  assert.equal(box2._slot.innerHTML, '')
  // 正常回执：卡在槽（present=false 的普通会话也出显式词形卡）
  const box3 = mkBox()
  await mountRulesCard(box3, {
    request: async () => ({ ok: true, data: { sessionId: 's1', rules: { present: false, reason: '普通会话' } } }),
  }, '#/session/s1', 's1')
  assert.match(box3._slot.innerHTML, /data-rules-present="false"/)
})
