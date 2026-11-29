// w8issue115_ui.test.mjs —— #115 UI 对齐验收（两段式编辑屏 / ref 摘要 chip→modal /
// 功能描述清零 / 字号 token）。零 DOM，纯函数 + 源码锚直测。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dockRailHtml, resourceListHtml } from '../src/screens/chat-dock.js'
import { refSummaryOf, refDetailHtml } from '../src/screens/ref-detail.js'

const src = (p) => readFileSync(fileURLToPath(new URL(p, import.meta.url)), 'utf8')

test('资源栏功能描述清零；ref 只列一行摘要 chip（组/名/scope），窄栏零全文', () => {
  const head = dockRailHtml()
  assert.match(head, /资源/)
  assert.doesNotMatch(head, /点引用可开新标签/)
  const html = resourceListHtml({
    docs: [{ type: 'obj', kind: 'Doc', scope: 'global', name: 'cli' }],
    files: [{ type: 'file', path: 'concepts/cli.md' }],
  })
  assert.match(html, /data-cc-dock-open="0"/, '点击锚保留（走 modal）')
  assert.match(html, /chat-dock-res-scope/, 'scope 摘要在场')
  assert.match(html, /global/)
  assert.doesNotMatch(html, /<pre|<div class="chat-md"/, '窄栏不铺正文')
})

test('refDetailHtml：结构化 YAML 走字段卡；散文走 markdown；裸原文恒折叠', () => {
  const yaml = refDetailHtml('kind: Provider\nmeta:\n  name: gh\n', { kind: 'Provider', scope: 'global', name: 'gh' })
  assert.match(yaml, /md-cards/, '字段卡')
  assert.match(yaml, /md-card-k/)
  assert.match(yaml, /ref-detail-id/, '类型/scope/名称身份行')
  assert.match(yaml, /md-raw/, '原文折叠可查')
  assert.doesNotMatch(yaml, /<textarea/, '裸全文不占首屏')
  const prose = refDetailHtml('# 标题\n正文内容', { type: 'file', path: 'a.md', label: 'a.md' })
  assert.match(prose, /md-h1|md-p/)
  assert.equal(refSummaryOf({ kind: 'Doc', scope: 'global', name: 'cli' }), 'Doc/global/cli')
  assert.equal(refSummaryOf({ type: 'file', path: 'a/b.md' }), 'a/b.md')
})

test('两段式编辑屏：原文落在会话列内；资源栏不单起第三栏', () => {
  const chat = src('../src/screens/chat.js')
  const shell = chat.slice(chat.indexOf('function screenShell'), chat.indexOf('/* ========== #68'))
  assert.ok(shell.indexOf('docBody +') > shell.indexOf('chat-stream-wrap'), '原文块插入会话列')
  assert.match(shell, /<section class="chat-docbody"/, '原文档仍是独立块（第一段）')
  assert.doesNotMatch(shell, /dh-sub/, '屏头功能描述已清')
  const css = src('../styles/chat.css')
  assert.match(css, /w4chat-edit \.chat-stream-wrap \{ order: 1/, '会话列为主列')
  assert.doesNotMatch(css, /w4chat-edit \.chat-docbody \{ order: 2/, '三栏并排规则已清')
})

test('功能描述文案 grep 清零（5 句 + dh-sub）；字号 token 化', () => {
  const banned = [
    '点引用可开新标签',
    '尚无对话——下方输入修改意图发送。',
    '说明想怎么改：助手给出完整 YAML 后累积为草稿，由你确认 Apply',
    '已累积草稿 ',
    'Apply（无草稿）',
    '和 Fio 对话：你说的每一句都有真实记录',
  ]
  for (const f of ['screens/chat.js', 'screens/chat-dock.js', 'screens/doc-chat.js',
    'screens/objects.js', 'core/locales/en.json']) {
    const body = src('../src/' + f)
    for (const b of banned) assert.ok(!body.includes(b), f + ' 仍残留：' + b)
  }
  const css = src('../styles/chat.css')
  assert.match(css, /\.ref-detail \{ font-size: var\(--fs-small\)/)
  assert.match(css, /\.chat-docbody-box \{[^}]*font-size: var\(--fs-small\)/)
  assert.match(css, /\.chat-dock-res-name \{[^}]*font-size: var\(--fs-micro\)/)
})
