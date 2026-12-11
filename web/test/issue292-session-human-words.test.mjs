/* issue292-session-human-words.test.mjs —— #292 会话页人话规则批量复发机械验收（纯函数 node 直测）：
 * ① 消息正文 `status: DISPATCH_PACKAGE_READY` 裸枚举行 → 人话要素行（键转中文标签、值过 human-words）；
 * ② 右下 ContextPack 摘要 tokens=0/缺席 → 出「—」不出 0 假值；候选 kind 出人话（Proposal→提案）；
 * ③ 引用条按类型分组（标题+数量入组头、chip 出类型人话），内部对象路径不占版面；
 * ④ 目标对象词形走 human-words（Doc/global · 待命名 → 文档/全局 · 待命名）；
 * ⑤ 顶栏登录槽首帧隐藏（登录态探测有果才亮——已登录不再闪「登录」按钮）。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'

import { humanWord, humanScope } from '../src/core/human-words.js'
import { humanizeEnumLines } from '../src/screens/chat-views.js'
import { ctxSummaryHtml } from '../src/screens/chat-dock.js'
import { refsStripHtml } from '../src/screens/chat-refs.js'
import { targetDisplayLabel } from '../src/screens/chat-target.js'
import { readFileSync } from 'node:fs'

test('#292 词典：机读枚举与 scope 入表，未登记原样回退（零编造）', () => {
  assert.equal(humanWord('DISPATCH_PACKAGE_READY'), '分发包已就绪')
  assert.equal(humanWord('BLOCKED_BY_EXECUTION_ACCESS'), '被执行权限阻塞')
  assert.equal(humanScope('global'), '全局')
  assert.equal(humanWord('NOT_IN_TABLE_XYZ'), 'NOT_IN_TABLE_XYZ', '未登记=原样返回')
})

test('#292 ①消息正文：裸键值枚举行转人话要素行，普通行零改动', () => {
  const out = humanizeEnumLines('status: DISPATCH_PACKAGE_READY\nexecutionStatus: BLOCKED_BY_EXECUTION_ACCESS')
  assert.match(out, /\*\*状态\*\*：分发包已就绪（DISPATCH_PACKAGE_READY）/)
  assert.match(out, /\*\*执行状态\*\*：被执行权限阻塞（BLOCKED_BY_EXECUTION_ACCESS）/)
  assert.ok(!/\nstatus: DISPATCH_PACKAGE_READY/.test(out), '裸键值行退役')
  const plain = humanizeEnumLines('status: 一切正常\n今天写了三行代码')
  assert.equal(plain, 'status: 一切正常\n今天写了三行代码', '非枚举值/普通文本行不动')
  const unknown = humanizeEnumLines('mood: VERY_CHILL')
  assert.match(unknown, /\*\*mood\*\*：VERY_CHILL/, '未登记键保留原名，值过词典原样回退')
})

test('#292 ②摘要卡：tokens 0/缺席出「—」不出 0；候选 kind 出人话', () => {
  const html = ctxSummaryHtml({
    query: { text: '怎么部署', tags: [] },
    tokens: 0,
    chunks: [{ kind: 'Proposal', scope: 'global', name: 'proposal-7cdf1', score: 0.5, why: '命中' }],
  })
  assert.ok(!/tokens/.test(html), '#9 P1-5：tokens 未统计=整段不出（「—」也是噪音）')
  assert.doesNotMatch(html, /约 0 tokens/, '不再冒充 0 tokens')
  assert.match(html, /提案/, '候选 kind 人话（Proposal→提案）')
  assert.ok(!/>Proposal</.test(html), '机读 kind 不直出')
})

test('#292 ③引用条：类型分组标题+数量入组头，chip 出类型人话+名称', () => {
  const html = refsStripHtml({
    docs: [
      { type: 'obj', kind: 'Proposal', scope: 'global', name: 'proposal-7cdf1', label: 'Proposal/global/proposal-7cdf1' },
      { type: 'obj', kind: 'ConnectorOps', scope: 'global', name: 'core-system-de', label: 'ConnectorOps/global/core-system-de' },
    ],
    files: [],
    chunks: [],
  })
  assert.match(html, /提案（1）/, '按 kind 分组+数量入组头')
  assert.match(html, /外部连接（1）/, 'ConnectorOps→外部连接')
  assert.ok(!/>Proposal\/global\//.test(html) && !/>ConnectorOps\/global\//.test(html), '内部对象路径不占版面（title 可查全路径）')
  assert.match(html, /proposal-7cdf1/, '名称保留可读')
})

test('#292 ④目标词形：人话面出「文档/全局 · 待命名」类', () => {
  assert.equal(targetDisplayLabel({ kind: 'Doc', scope: 'global', name: '' }), '文档/全局 · 待命名')
  assert.equal(targetDisplayLabel({ kind: 'Doc', scope: 'global', name: 'cli' }), '文档/全局/cli')
  assert.equal(targetDisplayLabel(null), '')
})

test('#292 ⑤顶栏登录槽：首帧 hidden，探测注水才亮（源码锚）', () => {
  const main = readFileSync(new URL('../src/main.js', import.meta.url), 'utf8')
  assert.match(main, /data-auth-slot hidden/, '首帧登录槽隐藏')
  const login = readFileSync(new URL('../src/screens/login.js', import.meta.url), 'utf8')
  assert.match(login, /slot\.hidden = false/, '探测有果才亮槽位')
})
