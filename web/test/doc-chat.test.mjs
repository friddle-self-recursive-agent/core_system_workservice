// doc-chat.test.mjs —— 原地对话修改面板纯函数（2026-11-28 用户裁决：对象工作台「对话修改」
// 不跳转——直接嵌入相应流程进行修改；提取 yaml 块→diff→人审 Apply）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { extractYamlBlock, buildEditPrompt, transcriptRows, rowsHtmlOf } from '../src/screens/doc-chat.js'

test('extractYamlBlock：取最后一个含 apiVersion/kind 的 ```yaml 块', () => {
  const reply = '解释文字在前。\n```yaml\nkind: Provider\nmetadata:\n  name: a\n```\n中间说明。\n```yaml\napiVersion: core/v1\nkind: Workflow\nmetadata:\n  name: b\n```\n尾部。'
  const got = extractYamlBlock(reply)
  assert.match(got, /kind: Workflow/, '取最后一个合法声明块')
  assert.equal(extractYamlBlock('没有代码块'), '', '无块=空串诚实')
  assert.equal(extractYamlBlock('```\nfoo: 1\n```'), '', '非声明块不收')
})

test('buildEditPrompt：自带当前 YAML 全文+意图+输出要求', () => {
  const p = buildEditPrompt({ kind: 'Provider', scope: 'global', name: 'gh' }, 'kind: Provider\n', '换模型')
  assert.match(p, /Provider\/global\/gh/)
  assert.match(p, /修改意图：换模型/)
  assert.match(p, /```yaml\nkind: Provider/, '当前声明在场')
  assert.match(p, /```yaml 代码块/, '输出要求在场')
})

test('transcriptRows/rowsHtmlOf：user 气泡右、assistant 文本+思考折叠、turn 尾词形归一', () => {
  const rows = transcriptRows([
    { type: 'user/message', seq: 1, data: { content: [{ type: 'text', text: '改一下' }], source: { kind: 'user' } } },
    { type: 'assistant/message', seq: 2, data: { message: { content: [{ type: 'reasoning', text: '想想' }, { type: 'text', text: '改好了\n```yaml\nkind: X\n```' }] } } },
    { type: 'turn/end', seq: 3, data: { reason: { kind: 'completed' } } },
    { type: 'turn/end', seq: 4, data: { reason: { kind: 'aborted', reason: { kind: 'disposed' } } } },
  ])
  assert.equal(rows.length, 4)
  const html = rowsHtmlOf(rows)
  assert.match(html, /dc-user/, '用户气泡')
  assert.match(html, /改好了/, '助手文本')
  assert.match(html, /思考/, 'reasoning 折叠')
  assert.match(html, /已停止/, 'aborted→已停止（不再误画处理失败）')
  assert.ok(!/处理失败/.test(html), '嵌套 reason 零误判')
})

/* #8 降级分支弹窗：holder 必须是独立 park div，不能挂 document.body（样式裸奔+关后残留）。 */
class FakeEl {
  constructor(tag) {
    this.tagName = String(tag || 'div').toUpperCase()
    this.children = []
    this.parentElement = null
    this.className = ''
    this.attrs = {}
    this.listeners = {}
    this.hidden = false
    this._html = ''
    this._lookup = []
  }
  setAttribute(k, v) { this.attrs[k] = v }
  // modal.js 只按 class / data-* 查直接子元素——扁平索引足够，不引入 jsdom 依赖
  set innerHTML(v) {
    this._html = String(v == null ? '' : v)
    this._lookup = []
    for (const m of this._html.matchAll(/<([a-zA-Z]+)([^>]*)>/g)) {
      const el = new FakeEl(m[1])
      const attr = m[2] || ''
      const cls = /class\s*=\s*"([^"]*)"/.exec(attr)
      if (cls) el.className = cls[1]
      for (const a of attr.matchAll(/(data-[\w-]+)(?:=\s*"([^"]*)")?/g)) el.attrs[a[1]] = a[2] ?? ''
      this._lookup.push(el)
    }
  }
  get innerHTML() { return this._html }
  querySelector(sel) {
    if (sel.startsWith('.')) return this._lookup.find((el) => el.className.split(/\s+/).includes(sel.slice(1))) || null
    const m = /^\[(data-[\w-]+)\]$/.exec(sel)
    return m ? (this._lookup.find((el) => Object.hasOwn(el.attrs, m[1])) || null) : null
  }
  addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn) }
  dispatch(t, ev) { (this.listeners[t] || []).forEach((fn) => fn(ev || {})) }
  appendChild(c) {
    if (c.parentElement) {
      const i = c.parentElement.children.indexOf(c)
      if (i >= 0) c.parentElement.children.splice(i, 1)
    }
    c.parentElement = this
    this.children.push(c)
    return c
  }
  remove() {
    if (this.parentElement) {
      const i = this.parentElement.children.indexOf(this)
      if (i >= 0) this.parentElement.children.splice(i, 1)
      this.parentElement = null
    }
    this.children.forEach((c) => { c.parentElement = null })
    this.children = []
  }
  focus() {}
}

test('#8 降级分支：弹窗挂 .cc-app，关闭后 node 归位独立 park 并重藏（body 零残留）', async () => {
  const { openDocChat } = await import('../src/screens/doc-chat.js')
  const prevDoc = globalThis.document
  const prevWin = globalThis.window
  const body = new FakeEl('body')
  const app = new FakeEl('div')
  app.className = 'cc-app'
  globalThis.document = {
    createElement: (tag) => new FakeEl(tag),
    querySelector: (sel) => sel === '.cc-app' ? app : null,
    addEventListener: () => {}, removeEventListener: () => {},
    body,
  }
  globalThis.window = {} // 无 chatFaces → 走降级分支
  try {
    openDocChat({ title: '降级对话' })
    assert.equal(body.children.length, 0, 'node 不得挂 document.body')
    assert.equal(app.children.length, 1, '弹窗走 .cc-app 样式树')
    const modal = app.children[0]
    const modalBody = modal.querySelector('.chat-modal-body')
    const node = modalBody && modalBody.children[0]
    assert.ok(node && node.className === 'doc-chat', '降级内容在弹窗体内')

    modal.querySelector('[data-cc-modal-x]').dispatch('click')
    await Promise.resolve()
    assert.equal(app.children.length, 0, '关闭后弹窗拆走')
    assert.ok(node.parentElement, 'node 归位到 holder')
    assert.notEqual(node.parentElement, body, 'holder 不是 body')
    assert.notEqual(node.parentElement, app, 'holder 不是 .cc-app')
    assert.equal(node.parentElement.parentElement, null, 'holder 自身不入 DOM 树')
    assert.equal(node.hidden, true, '关闭后重藏')
  } finally {
    globalThis.document = prevDoc
    globalThis.window = prevWin
  }
})
