/* w7home_no_image.test.mjs —— 批次7 / #77「#/home 删除孤立的图片按钮」机械验收
 * （分配头误标为 #96：GitHub #96 实为拆仓/submodule，#77 才是本需求；已按内容实施）。
 * ① home.js 源码零 data-home-img / home-img / bindImage / file input 代码词形；
 * ② render() 与 welcome 复用的 heroComposerHtml() DOM 零图片按钮，示例 chips + 发送仍在；
 * ③ home.css 零 .home-img 死样式；.home-tool 仍服务示例 chips（不是死样式，不得误删）；
 * ④ #136 会话屏 composer 图片入口退役后，en.json 共用残键同步清零（#77 时保留的会话键此时已无消耗）。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { render, heroComposerHtml } from '../src/screens/home.js'

const srcOf = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8')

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

test('w7home：home.js 图片按钮 DOM/事件/绑定词形清零', () => {
  const src = srcOf('../src/screens/home.js')
  for (const token of ['data-home-img', 'home-img', 'bindImage', 'type="file"', 'accept="image/']) {
    assert.equal(src.includes(token), false, `home.js 残留图片入口代码：${token}`)
  }
  // 正常对话引导仍在（误删防护）
  for (const token of ['data-home-sample=', 'data-home-send', 'data-home-text', 'bindHeroComposer']) {
    assert.equal(src.includes(token), true, `home.js 对话主叙事缺件：${token}`)
  }
})

test('w7home：首页与 welcome 复用 composer 均无图片按钮（#107 composer 仅留在独立会话版型）', () => {
  const el = homeEl()
  render(el, {})
  for (const html of [el.innerHTML, heroComposerHtml()]) {
    assert.doesNotMatch(html, /data-home-img|home-img|<input|图片/, '孤立图片按钮/隐藏 file input 已退役')
  }
  // #107：首页主体=业务入口卡；大 composer 只作为独立版型由会话屏复用。
  const composer = heroComposerHtml()
  assert.match(composer, /class="home-box"/, 'hero composer 在册')
  assert.match(composer, /data-home-sample=/, '示例 chips 在册')
  assert.match(composer, /data-home-send/, '发送按钮在册')
  assert.match(el.innerHTML, /data-home-entries/, '首页业务入口卡在册')
})

test('w7home：home.css 清 .home-img 死样式，保留仍被示例 chips 使用的 .home-tool', () => {
  const css = srcOf('../styles/home.css')
  assert.equal(/\.home-img\b/.test(css), false, 'home.css 残留 .home-img 死样式')
  assert.match(css, /\.cc-app \.home-tool\b/, '.home-tool 仍服务示例 chips，非死样式')
  assert.match(css, /\.cc-app \.home-samples\b/, '注水容器样式在册')
})

test('w7home+#136：会话屏图片入口全退役，共用残键同步清零', () => {
  const dict = JSON.parse(srcOf('../src/core/locales/en.json'))
  const chat = srcOf('../src/screens/chat.js')
  const stream = srcOf('../src/screens/chat-stream.js')
  assert.equal(dict['附加图片（≤8MB）'], undefined, '会话 composer 退役后残键不留在册')
  assert.doesNotMatch(chat, /附加图片（≤8MB）|data-cc-img|cc-img/, '会话 composer 无图片入口')
  assert.doesNotMatch(stream, /data-cc-img|uploadImage/, '会话屏上传绑定整段清零')
})
