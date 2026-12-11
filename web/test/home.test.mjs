// home.test.mjs —— 首页=对话（2026-11-27 DeepSeek chat 模式）机械验收：
// ① 大 composer 词形：真实示例 chips/图片附加/圆形发送；无旧版 session select/方块发送/假 toggle；
// ② 首页零「最近会话」区块：会话清单 chips / 注水通路全部退场（用户裁定：直接删除）；
// ③ 发送路由：sessionRoute 单段编码。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { heroComposerHtml, sessionRoute, submitHome } from '../src/screens/home.js'

test('heroComposerHtml：DeepSeek 版大 composer（示例 chips/图片/圆形发送；无旧 select）', () => {
  const html = heroComposerHtml()
  assert.match(html, /class="home-box"/)
  assert.match(html, /data-home-text/)
  assert.match(html, /data-home-send/)
  assert.doesNotMatch(html, /data-home-img/, '图片按钮已随 #77 入口收敛退役')
  assert.match(html, /data-home-sample=/, '真实示例 chips 在册')
  // 默认三问（scheme 投影/内置兜底）+「更多示例」折叠四项 = 7 枚；默认态只露前三。
  const beforeMore = html.split('<details class="home-more"')[0]
  assert.equal((beforeMore.match(/data-home-sample=/g) || []).length, 3, '默认三问三枚')
  assert.equal((html.match(/data-home-sample=/g) || []).length, 7, '含更多示例共七枚')
  assert.match(html, /class="home-samples"/, 'scheme 注水容器在册')
  assert.doesNotMatch(html, /cc-sess|root 会话（默认）/, '旧版 session select 退场（宿主发 id）')
  assert.doesNotMatch(html, /DeepThink|Search/, '不摆 DeepSeek 能力位假 toggle（本系统无对应真通路）')
})

test('sessionRoute：单段编码（#/session/<id>）', () => {
  assert.equal(sessionRoute('abc'), 'session/abc')
  assert.equal(sessionRoute('a/b c'), 'session/a%2Fb%20c')
})

test('submitHome：create→send(queue)→进入 #/session/<id>（宿主发 id，零手填）', async () => {
  const calls = []
  const notes = []
  const el = {
    querySelector(sel) {
      if (sel === '[data-home-text]') return { value: '帮我看一下文档差距' }
      if (sel === '[data-home-send]') return { disabled: false }
      if (sel === '[data-home-note]') return { set textContent(v) { notes.push(String(v)) }, get textContent() { return notes[notes.length - 1] || '' } }
      return null
    },
  }
  globalThis.window = { __CC: { chatFaces: {
    create: async () => { calls.push(['create']); return { status: 200, data: { sessionId: 's-new' } } },
    send: async (sid, text) => { calls.push(['send', sid, text]); return { status: 200 } },
  } } }
  let nav = ''
  try {
    const ok = await submitHome(el, { go: (p) => { nav = p } })
    assert.equal(ok, true)
    assert.deepEqual(calls, [['create'], ['send', 's-new', '帮我看一下文档差距']], 'create 先行、send 落同一会话（默认 queue）')
    assert.equal(nav, 'session/s-new', '发送成功=进入真实会话屏')
    assert.ok(notes.some((n) => n.includes('正在发送')), '过程词形在册')
  } finally {
    delete globalThis.window
  }
})

test('submitHome：通路缺席=显式缺席词形，', async () => {
  const notes = []
  const el = {
    querySelector(sel) {
      if (sel === '[data-home-text]') return { value: 'hello' }
      if (sel === '[data-home-send]') return { disabled: false }
      if (sel === '[data-home-note]') return { set textContent(v) { notes.push(String(v)) }, get textContent() { return notes[notes.length - 1] || '' } }
      return null
    },
  }
  let navigated = false
  try {
    const ok = await submitHome(el, { go: () => { navigated = true } })
    assert.equal(ok, false)
    assert.equal(navigated, false)
    assert.ok(notes.some((n) => n.includes('对话通路未注入')), '显式缺席词形')
  } finally {
    delete globalThis.window
  }
})

test('submitHome：正在创建时，重复按 Enter 不会再建会话', async () => {
  const textarea = { value: '查询文档' }
  const button = { disabled: false }
  const nodes = { '[data-home-text]': textarea, '[data-home-send]': button }
  const el = { querySelector: (selector) => nodes[selector] }
  let finish
  let created = 0
  globalThis.window = { __CC: { chatFaces: {
    create: () => { created++; return new Promise((resolve) => { finish = resolve }) },
    send: async () => ({ status: 200 }),
  } } }
  const ctx = { go() {} }
  try {
    const pending = submitHome(el, ctx)
    assert.equal(await submitHome(el, ctx), false)
    assert.equal(created, 1)
    textarea.value = '随后输入的下一条'
    finish({ status: 200, data: { sessionId: 's1' } })
    assert.equal(await pending, true)
    assert.equal(textarea.value, '随后输入的下一条')
  } finally {
    delete globalThis.window
  }
})
