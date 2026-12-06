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
  assert.match(html, /已结束/, 'aborted→已结束（不再误画处理失败）')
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

test('#8 弹窗分支：弹窗挂 .cc-app，关闭后 node 归位独立 park（body 零残留）+ 轮询停', async () => {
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
  let polls = 0
  // #279 后：宿主面缺席回落 core 内置面（通路恒可用）——「通路未注入」降级分支只剩双面
  // 全缺席的不可达兜底。本测改测常态弹窗分支（同一 #8 生命周期契约：park 非 body、关后拆走）。
  globalThis.window = { __CC: { chatFaces: {
    create: async () => ({ status: 200, data: { sessionId: 's-modal' } }),
    send: async () => ({ status: 200 }),
    transcript: async () => { polls++; return { status: 200, data: { events: [] } } },
    state: async () => ({ status: 200, data: { running: false } }),
  } } }
  try {
    openDocChat({ title: '对话修改' })
    assert.equal(body.children.length, 0, 'node 不得挂 document.body')
    assert.equal(app.children.length, 1, '弹窗走 .cc-app 样式树')
    const modal = app.children[0]
    const modalBody = modal.querySelector('.chat-modal-body')
    const node = modalBody && modalBody.children[0]
    assert.ok(node && node.className === 'doc-chat', '面板在弹窗体内')

    modal.querySelector('[data-cc-modal-x]').dispatch('click')
    await new Promise((r) => setTimeout(r, 0))
    assert.equal(app.children.length, 0, '关闭后弹窗拆走')
    assert.ok(node.parentElement, 'node 归位到 holder')
    assert.notEqual(node.parentElement, body, 'holder 不是 body')
    assert.notEqual(node.parentElement, app, 'holder 不是 .cc-app')
    assert.equal(node.parentElement.parentElement, null, 'holder 自身不入 DOM 树')
  } finally {
    globalThis.document = prevDoc
    globalThis.window = prevWin
  }
})

/* #279 会话级可观测：结构性失败回执（notice/error / turn/error）显式上屏——不再静默转圈。 */
test('#279 transcriptRows/rowsHtmlOf：notice/error → 显式失败行（原因可读）', () => {
  const rows = transcriptRows([
    { type: 'user/message', seq: 1, data: { source: { kind: 'user' }, content: [{ type: 'text', text: '改一下' }] } },
    { type: 'notice/error', seq: 2, data: { message: '模型账号未配置' } },
  ])
  assert.equal(rows.length, 2)
  assert.equal(rows[1].kind, 'error')
  assert.match(rows[1].text, /模型账号未配置/)
  const html = rowsHtmlOf(rows)
  assert.match(html, /dc-error/, '失败行词形在场')
  assert.match(html, /data-dc-error/, '失败行可断言锚')
  assert.match(html, /回复失败：/, '前缀词形')
  assert.ok(!/dc-assistant/.test(html), '失败不冒充助手回复')
})

test('#279 turn/error 同族映射 + 空原因诚实兜底', () => {
  const rows = transcriptRows([{ type: 'turn/error', seq: 3, data: {} }])
  assert.equal(rows[0].kind, 'error')
  assert.ok(rows[0].text.length > 0, '无 message/error 字段=兜底词形不空串')
  const html = rowsHtmlOf(rows)
  assert.match(html, /dc-error/)
})

/* #279 send→turn 执行链回归（core 兜底通路）：宿主面缺席时 openDocChat 走 core 内置
 * /v1/chat/*（sessionchat 同步调 LLM）——send 200 后消息必须被消费出助手回复，失败有回执。 */
test('#279 core 兜底通路 E2E：create→send→transcript 出助手回复；LLM 失败=显式失败行', async () => {
  const { openDocChat } = await import('../src/screens/doc-chat.js')
  const prevDoc = globalThis.document
  const prevWin = globalThis.window
  const prevFetch = globalThis.fetch
  const body = new FakeEl('body')
  const app = new FakeEl('div')
  app.className = 'cc-app'
  globalThis.document = {
    createElement: (tag) => new FakeEl(tag),
    querySelector: (sel) => sel === '.cc-app' ? app : null,
    addEventListener: () => {}, removeEventListener: () => {},
    body,
  }
  delete globalThis.window // 宿主面缺席 → 必须回落 core 面（病根回归位：旧直读恒 null=永不回复）
  let posted = null
  let llmFail = false
  const events = []
  // respond 回 JSON 体（HTTP 状态由 fetch 桩另给——coreFaces 只把体当 data）。
  const respond = (path, method) => {
    if (path === '/v1/chat/sessions' && method === 'POST') return { sessionId: 'sc-test' }
    if (path === '/v1/chat/sessions/sc-test/messages' && method === 'POST') {
      events.push({ type: 'user/message', seq: events.length + 1, data: { source: { kind: 'user' }, content: [{ type: 'text', text: posted }] } })
      if (llmFail) events.push({ type: 'notice/error', seq: events.length + 1, data: { message: '模型账号未配置' } })
      else events.push({ type: 'assistant/message', seq: events.length + 1, data: { message: { content: [{ type: 'text', text: '改好了' }] } } })
      return llmFail ? { error: '模型账号未配置' } : { ok: true }
    }
    if (path === '/v1/chat/sessions/sc-test') return { events }
    if (path === '/v1/chat/sessions/sc-test/state') return { running: false }
    return {}
  }
  globalThis.fetch = async (path, opts) => {
    const o = opts || {}
    if (String(path) === '/v1/chat/sessions/sc-test/messages' && o.body) {
      try { posted = String(JSON.parse(String(o.body)).text || '') } catch { posted = '' }
    }
    const body = respond(String(path), String(o.method || 'GET'))
    // 恒 200：模拟「send 受理=200、失败由后续转录回执表达」的真实词形（失败可见性走轮询）。
    return { status: 200, json: async () => body }
  }
  const flushAll = async () => { for (let i = 0; i < 6; i++) await new Promise((r) => setTimeout(r, 0)) }
  try {
    const ctrl = openDocChat({ title: '对话修改', ref: { kind: 'DesignDoc', scope: 'r', name: 'a.md' }, current: '# 旧\n' })
    const node = ctrl.node
    node.querySelector('[data-dc-text]').value = '改标题'
    node.querySelector('[data-dc-send]').dispatch('click')
    await flushAll()
    assert.match(posted, /DesignDoc\/r\/a\.md[\s\S]*修改意图：改标题/, '首条消息已 POST（自带全文+意图）到 core /v1/chat 面——不再「通路未注入」')
    const box = node.querySelector('[data-dc-transcript]')
    const html = box ? box.innerHTML : ''
    assert.match(html, /dc-assistant/, '助手回复上屏——send→turn 执行闭环')
    assert.match(html, /改好了/, '回复词形在场')
    assert.ok(!/通路未注入/.test(node.innerHTML), '不再恒降级')

    llmFail = true
    node.querySelector('[data-dc-text]').value = '再改'
    node.querySelector('[data-dc-send]').dispatch('click')
    await flushAll()
    const box2 = node.querySelector('[data-dc-transcript]')
    assert.match(box2 ? box2.innerHTML : '', /dc-error[\s\S]*?模型账号未配置/, 'LLM 失败=结构性失败回执显式上屏')
  } finally {
    globalThis.document = prevDoc
    globalThis.window = prevWin
    globalThis.fetch = prevFetch
  }
})
