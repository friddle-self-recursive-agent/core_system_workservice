// issue124-session-relayout.test.mjs —— #124 会话页三栏重排验收（零 DOM，纯函数 + 源码锚）。
// ①列表行标题+首句摘要+时间+深链复制（零匿名行/刷新稳定）；②资源默认收 chip、抽屉全文；
// ③三步徽章收一行状态条 + 运行命令人话摘要（终端原文藏展开态）；④正文首屏版面让位。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { firstSentence, sessionSummary, sessionRowTitle, sessionDeepLink } from '../src/core/session-lifecycle.js'
import { sessionRowHtml } from '../src/screens/chat.js'
import { commandRunSummary } from '../src/screens/chat-nodes.js'
import { stageTabsHtml, stageTabModel } from '../src/screens/chat-stage.js'
import { dockRailHtml, resourceListHtml, resourceCountOf } from '../src/screens/chat-dock.js'

const src = (p) => readFileSync(fileURLToPath(new URL(p, import.meta.url)), 'utf8')

test('firstSentence/sessionSummary：首句截断 + 显式摘要优先，无信号=空串不编造', () => {
  assert.equal(firstSentence('第一句。第二句。'), '第一句')
  assert.equal(firstSentence('a\nb'), 'a')
  assert.equal(firstSentence('   '), '')
  assert.equal(sessionSummary({ summary: 'LLM 小结。后文' }), 'LLM 小结')
  assert.equal(sessionSummary({ lastAction: '正在整理仓库' }), '正在整理仓库')
  assert.equal(sessionSummary({}), '')
})

test('sessionRowTitle/sessionDeepLink：LLM 名优先，缺席首句确定性兜底（零匿名行/刷新稳定）；深链可复制', () => {
  assert.equal(sessionRowTitle({ title: '修复登录问题' }), '修复登录问题')
  assert.equal(sessionRowTitle({ sessionId: 's-1', taskName: '对齐文档。第二段' }), '对齐文档')
  assert.equal(sessionRowTitle({ sessionId: 's-1' }), '会话 s-1', '#206：无上下文降级「会话 <id 后 6 位>」防全场同名')
  assert.equal(sessionDeepLink({ sessionId: 'a/b' }), '#/session/a%2Fb')
  assert.equal(sessionDeepLink({}), '')
})

test('sessionRowHtml：标题 + 首句摘要 + 时间 + 深链复制锚在场（标题稳定、零裸 uuid）', () => {
  const row = sessionRowHtml(
    { sessionId: 's-1', title: '找文档', summary: '先查入口。再查细节', updatedAt: Date.now() }, '', new Map(),
  )
  assert.match(row, /class="chat-sess-id">找文档</)
  assert.match(row, /class="chat-sess-sum">先查入口</)
  assert.match(row, /class="chat-sess-time"/)
  assert.match(row, /data-cc-sess-copy="#\/session\/s-1"/)
  assert.match(row, /chat-sess-link/)
  const stable = sessionRowHtml({ sessionId: 's-1', title: '找文档' }, '', new Map())
  assert.equal(/class="chat-sess-id">([^<]*)/.exec(stable)[1], '找文档', '刷新后标题稳定')
})

test('commandRunSummary：人话摘要「执行了 3 条命令，均已停止」，终端原文藏展开态', () => {
  const cmds = [
    { kind: 'tool', name: 'bash', state: 'stopped', summary: 'ls', result: 'file1\nfile2' },
    { kind: 'tool', name: 'bash', state: 'stopped', summary: 'sleep', result: 'part' },
    { kind: 'tool', name: 'pwsh', state: 'stopped', summary: 'echo', result: 'ok' },
  ]
  const s = commandRunSummary(cmds)
  assert.equal(s.count, 3)
  assert.equal(s.text, '执行了 3 条命令，均已停止')
  assert.match(s.rawHtml, /<details/)
  assert.match(s.rawHtml, /cmdgroup-io/)
  assert.match(s.rawHtml, /file1/)
  assert.equal(commandRunSummary([]).text, '', '无命令=空摘要')
})

test('stageTabsHtml：三步徽章收成一行状态条（默认「N 步完成 ✓」），点开才现 tab/过程', () => {
  const model = stageTabModel({ ctxReady: true, running: false, writebacks: [] })
  const html = stageTabsHtml(model, 1, { text: '执行了 3 条命令，均已停止', rawHtml: '<details class="cmdgroup-raw"></details>' })
  assert.match(html, /data-stage-bar/)
  assert.match(html, /1 步完成 ✓/)
  assert.match(html, /执行了 3 条命令，均已停止/)
  assert.match(html, /cmdgroup-raw/)
  assert.match(html, /data-cc-stage-tab="1"[^>]*aria-selected="true"/, '展开后 tab 仍在，既有委托零改')
  assert.match(html, /data-dockkit-tab/)
})

test('dockRailHtml/resourceCountOf/resourceListHtml(full)：资源收 chip、抽屉全文路径可读可点', () => {
  const rail = dockRailHtml()
  assert.match(rail, /data-cc-dock-drawer/)
  assert.match(rail, /data-cc-dock-count/)
  assert.match(rail, /data-cc-dock-drawer-holder/)
  assert.match(rail, /hidden/)
  const refs = { docs: [{ kind: 'Doc', scope: 'global', name: 'cli' }], files: [{ type: 'file', path: 'ConnectorOps/global/connectops-gh/very/long/path.md' }] }
  assert.equal(resourceCountOf(refs), 2)
  const full = resourceListHtml(refs, true)
  assert.match(full, /data-cc-dock-open="0"/)
  assert.match(full, /ConnectorOps\/global\/connectops-gh\/very\/long\/path.md/, '截断路径全文进抽屉')
  assert.match(full, /chat-dock-res-path/)
  const narrow = resourceListHtml(refs)
  assert.doesNotMatch(narrow, /chat-dock-res-path/, '常驻窄栏不铺全文')
})

test('#124 源码锚：右栏让版面给正文 + chip 点开走 #115 modal 口径', () => {
  const css = src('../styles/chat.css')
  assert.match(css, /\.chat-dockrail \{ width: auto/, '右栏不再常驻 320px')
  assert.match(css, /\.chat-stage-bar-text/)
  assert.match(css, /\.chat-sess-sum/)
  const dock = src('../src/screens/chat-dock.js')
  assert.match(dock, /htmlModal/)
  const chat = src('../src/screens/chat.js')
  assert.match(chat, /data-cc-dock-drawer/, 'chip 点击委托在册')
})
