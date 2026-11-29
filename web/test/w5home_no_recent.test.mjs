/* w5home_no_recent.test.mjs —— 批次5 / #105（分配头误标 #77）机械验收：
 * 首页「最近会话」区块整体退场：home.js 无 recentSessionsHtml/loadRecent/home-recent 死代码，
 * render() DOM 零 recent 节点 / 零「最近会话·全部会话」字样 / 不再请求 chatFaces.sessions()；
 * hero composer（含示例 chips、图片附加、圆形发送）仍在，#/welcome 复用面不受影响。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { render, heroComposerHtml } from '../src/screens/home.js'

const HOME_SRC = new URL('../src/screens/home.js', import.meta.url)

/** 最小 DOM 桩：只满足 bindHeroComposer / autoGrow 所需，不引入 jsdom。 */
function homeEl() {
  const ta = { value: '', scrollHeight: 0, style: {}, addEventListener() {}, focus() {} }
  const btn = { addEventListener() {} }
  return {
    innerHTML: '', isConnected: true,
    querySelector(sel) {
      if (sel === '[data-home-text]') return ta
      if (sel === '[data-home-send]') return btn
      return null
    },
    querySelectorAll() { return [] },
    addEventListener() {},
  }
}

test('w5home：home.js 会话清单死代码清零（导出/注水/容器/无用 import）', () => {
  const src = readFileSync(HOME_SRC, 'utf8')
  for (const token of ['recentSessionsHtml', 'loadRecent', 'home-recent', 'data-home-recent', 'f.sessions(', 'sessionLabel', 'relAge', 'trunc']) {
    assert.equal(src.includes(token), false, `home.js 残留死代码：${token}`)
  }
})

test('w5home：render() DOM 零 recent 节点 / 零「最近会话·全部会话」字样，composer 仍在', () => {
  const el = homeEl()
  render(el, {})
  assert.equal(el.innerHTML.includes('home-recent'), false, 'DOM 无 .home-recent 容器/子节点')
  assert.equal(/最近会话|全部会话|打开会话/.test(el.innerHTML), false, 'DOM 无会话清单字样')
  assert.doesNotMatch(el.innerHTML, /data-go="session\//, '无最近会话 chips 路由')
  // 对话引导 + hero composer 完整保留（#/welcome 复用同一 heroComposerHtml）
  assert.match(el.innerHTML, /class="home-title"/)
  assert.match(el.innerHTML, /data-home-text/, '输入区在册')
  assert.match(el.innerHTML, /data-home-send/, '圆形发送在册')
  assert.match(el.innerHTML, /data-home-samples/, '示例 chips 容器在册')
  assert.match(el.innerHTML, /data-home-sample=/, '引导问题 chips 在册')
  assert.doesNotMatch(el.innerHTML, /data-home-img/, '首页无孤立图片按钮（#77 入口收敛到 session composer）')
  assert.equal(heroComposerHtml().includes('home-recent'), false, 'welcome 复用面同样无 recent')
})

test('w5home：首页加载不再请求会话清单（chatFaces.sessions 零调用）', async () => {
  let calls = 0
  globalThis.window = { __CC: { chatFaces: {
    sessions: async () => { calls++; return { status: 200, data: { items: [{ sessionId: 's-1', updatedAt: Date.now() }] } } },
  } } }
  try {
    const el = homeEl()
    render(el, {})
    await Promise.resolve() // 冲刷既有 loadDefaultTasks 微任务，确认无 sessions 注水
    assert.equal(calls, 0, '首页不再调 chatFaces.sessions()')
    assert.equal(el.innerHTML.includes('s-1'), false, '即便注入样例会话也不渲染清单')
  } finally {
    delete globalThis.window
  }
})
