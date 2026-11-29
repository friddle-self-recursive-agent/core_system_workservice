// w4chat_dock.test.mjs —— #68 ②③ 资源 tab 组 / 文档编辑会话识别（纯函数锚，零 DOM）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  RESOURCE_TAB_KEY, dockKeyOf, dockLabelOf, dockTabsHtml, resourceListHtml,
  dockBodyHtml, editTargetOf, editTargetFromWindow, editDocBodyHtml,
} from '../src/screens/chat.js'

test('dockKeyOf/dockLabelOf：一 ref 一键（对象三段词 / 文件路径），同名不同源不混', () => {
  assert.equal(dockKeyOf({ type: 'obj', kind: 'Doc', scope: 'global', name: 'cli' }), 'obj:Doc/global/cli')
  assert.equal(dockKeyOf({ type: 'file', path: 'concepts/cli.md' }), 'file:concepts/cli.md')
  assert.equal(dockKeyOf({ type: 'file', path: 'concepts/cli.md' }), dockKeyOf({ path: 'concepts/cli.md' }))
  assert.notEqual(dockKeyOf({ kind: 'Doc', scope: 'global', name: 'cli' }), dockKeyOf({ kind: 'Rule', scope: 'global', name: 'cli' }))
  assert.equal(dockLabelOf({ type: 'file', path: 'a/b.md' }), 'a/b.md')
})

test('dockTabsHtml：多 tab 并存 + 单关 × + 全部关闭 + dsh 右栏锚', () => {
  const tabs = [
    { key: RESOURCE_TAB_KEY, label: '相关资源' },
    { key: 'obj:Doc/global/cli', label: 'Doc/global/cli' },
    { key: 'file:concepts/cli.md', label: 'concepts/cli.md' },
  ]
  const html = dockTabsHtml(tabs, tabs[1].key)
  assert.match(html, /data-cc-dock-tab="obj:Doc\/global\/cli"[^>]*data-dockkit-tab data-sidebar-right-tab/)
  assert.match(html, /aria-selected="true"/)
  assert.match(html, /data-cc-dock-close="file:concepts\/cli.md"/, '单关锚')
  assert.match(html, /data-cc-dock-closeall/, '一键全关')
  assert.equal((html.match(/data-cc-dock-close="/g) || []).length, 3)
  assert.equal(dockTabsHtml([], ''), '<div class="chat-dock-tabs" data-cc-dock-tabs></div>')
})

test('resourceListHtml/dockBodyHtml：只用真实 refs/chunks；零引用=诚实空态', () => {
  assert.equal(resourceListHtml(null).includes('暂无'), true)
  assert.equal(resourceListHtml({}).includes('data-cc-dock-open'), false)
  const html = resourceListHtml({
    docs: [{ type: 'obj', kind: 'Doc', scope: 'global', name: 'cli' }],
    files: [{ type: 'file', path: 'concepts/cli.md' }],
    chunks: [{ kind: 'Doc', scope: 'global', name: 'z', score: 61 }],
  })
  assert.match(html, /data-cc-dock-open="0"/)
  assert.match(html, /concepts\/cli\.md/)
  assert.match(html, /上下文/)
  assert.match(dockBodyHtml(null, {}), /全部关闭/)
  assert.match(dockBodyHtml({ key: RESOURCE_TAB_KEY, html: '' }, {}), /暂无/)
  assert.equal(dockBodyHtml({ key: 'x', html: '<b>正文</b>' }, {}), '<b>正文</b>')
  assert.match(dockBodyHtml({ key: 'x', error: '读取失败' }, {}), /读取失败/)
})

test('editTargetOf/FromWindow：只认真编辑目标，缺席一律降级普通会话', () => {
  assert.equal(editTargetOf(null), null)
  assert.equal(editTargetOf({}), null)
  assert.equal(editTargetFromWindow(null), null)
  assert.equal(editTargetFromWindow({}), null)
  const t = editTargetFromWindow({ __CC_CHAT_EDIT_TARGET__: {
    kind: 'Doc', scope: 'global', name: 'cli', repo: 'core_design', path: 'concepts/cli.md',
  } })
  assert.equal(t.kind, 'Doc')
  assert.equal(t.repo, 'core_design')
  assert.equal(t.path, 'concepts/cli.md')
  assert.equal(t.label, 'Doc/global/cli')
  const alias = editTargetFromWindow({ __CC_CHAT_EDIT__: { name: 'x', content: '实给正文' } })
  assert.equal(alias.kind, 'DesignDoc', '缺省 kind 诚实')
  assert.equal(alias.content, '实给正文')
})

test('editDocBodyHtml：frontmatter 不进正文；无正文=空态不冒充', () => {
  const html = editDocBodyHtml('---\nkind: Doc\nname: cli\n---\n# 标题\n\n正文', { kind: 'Doc', scope: 'global', name: 'cli' })
  assert.match(html, /data-cc-edit-md/)
  assert.match(html, /标题/)
  assert.match(html, /原文/)
  assert.doesNotMatch(html, /^---/, 'frontmatter 原文只在折叠 details 中')
  assert.match(editDocBodyHtml('', null), /暂不可读/)
})
