// issue136-chat-batch.test.mjs —— #136 会话屏一批机械验收（零 DOM，纯函数 + 源码锚）。
// ①已结束词形三处一致+EN；②图片入口/绑定/样式/词条清零；③字阶降档；
// ④引用条常驻右栏第三栏；⑤会话列表默认收起零占位（overlay+把手+localStorage）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { turnTailOf, noticeTitle, triggerOf } from '../src/screens/chat-nodes.js'
import { toolHtml } from '../src/screens/chat-views.js'
import { defaultSideOpen } from '../src/screens/chat.js'

const src = (p) => readFileSync(new URL(p, import.meta.url), 'utf8')
const en = () => JSON.parse(src('../src/core/locales/en.json'))

test('① 中断词形：转录行/工具行/停止提示/子任务全改「已结束」，EN 同步 Ended', () => {
  assert.equal(turnTailOf('interrupted').word, '已结束')
  assert.equal(turnTailOf({ kind: 'aborted', reason: { kind: 'disposed' } }).cls, 'stopped', 'class 语义保留')
  assert.equal(noticeTitle(triggerOf({ kind: 'subagent-settled', stopReason: 'aborted' })), '子智能体任务已结束')
  assert.match(toolHtml({ kind: 'tool', seq: 1, state: 'stopped', name: 'bash', title: '运行命令' }), /chat-tool-stop[^>]*>已结束|chat-tool-stop">已结束/)
  assert.match(src('../src/screens/chat-stream.js'), /对话记录中会显示已结束/)
  const dict = en()
  assert.equal(dict['已结束'], 'Ended')
  assert.equal(dict['子智能体任务已结束'], 'Subagent task ended')
  assert.equal(dict['已停止'], undefined, '旧词不留在册')
})

test('② 会话屏 composer 图片框整段退役：DOM/绑定/样式/词条清零', () => {
  const chat = src('../src/screens/chat.js')
  const stream = src('../src/screens/chat-stream.js')
  const css = src('../styles/chat.css') + src('../styles/components.css')
  const dict = en()
  assert.doesNotMatch(chat, /cc-img|data-cc-img|附加图片|type="file"/)
  assert.doesNotMatch(stream, /bindImageUpload|data-cc-img|uploadImage|图片上传/)
  assert.doesNotMatch(css, /\.cc-img-/)
  for (const k of ['图片', '图片上传中…', '图片上传失败', '图片上传通路未注入',
    '图片已附加（随消息发送）', '图片超过 8MB 上限', '附加图片（≤8MB）']) {
    assert.equal(dict[k], undefined, k + ' 残键')
  }
})

test('③ 全局默认字阶降一档，small/micro 不动', () => {
  const base = src('../styles/base.css')
  assert.match(base, /--fs-title: 20px;/)
  assert.match(base, /--fs-h2: 18px;/)
  assert.match(base, /--fs-body: 14px;/)
  assert.match(base, /--fs-small: 13px;/)
  assert.match(base, /--fs-micro: 12px;/)
})

test('④ 引用条常驻右栏第三栏：composer 区无槽，零引用空槽不占高', () => {
  const chat = src('../src/screens/chat.js')
  const shell = chat.slice(chat.indexOf('function screenShell'), chat.indexOf('/* ========== #68'))
  const dockPos = shell.indexOf('<div class="chat-dock">')
  const railPos = shell.indexOf('chat-right chat-dockrail')
  const refsPos = shell.indexOf('data-cc-refs')
  assert.ok(dockPos > 0 && railPos > dockPos, 'composer 区在前，右栏在后')
  assert.equal((shell.match(/data-cc-refs/g) || []).length, 1, '引用槽仅一份')
  assert.ok(refsPos > railPos, '引用槽落在右栏而非 composer 区')
  const css = src('../styles/chat.css')
  assert.match(css, /\.chat-refs-slot:empty \{ display: none; \}/)
  assert.match(css, /\.chat-right\.has-refs \{ width: 300px; \}/)
})

test('⑤ 会话列表默认收起零占位：overlay + 左缘把手 + localStorage 记忆', () => {
  assert.equal(defaultSideOpen('session-x'), false, '具体会话深链=收起')
  assert.equal(defaultSideOpen(''), false, 'agent 入口=收起')
  assert.equal(defaultSideOpen('', '1'), true, '记忆为开=展开')
  const chat = src('../src/screens/chat.js')
  assert.match(chat, /localStorage\.getItem\('cc\.chatSideOpen'\)/)
  assert.match(chat, /localStorage\.setItem\('cc\.chatSideOpen'/)
  assert.match(chat, /data-cc-side-handle/)
  const css = src('../styles/chat.css')
  assert.match(css, /\.chat-side \{[\s\S]*?position: absolute/)
  assert.match(css, /\.chat-main\.side-open \.chat-side \{ transform: none; \}/)
  assert.match(css, /\.chat-main\.side-open \.chat-side-handle \{ display: none; \}/)
})
