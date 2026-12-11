/* issue10-dock-visible.test.mjs —— #10 会话页引用点不开修复验收：
 * ① paintDock 写完内容必须翻转 tabs/body 的 hidden（旧实现只写 innerHTML、hidden 恒 true——
 *    对象 GET 200 抽屉也永不出）；② 纯资源占位 tab 不占常驻版面（#124 口径保持）；
 * ③ 错误 tab 正文带可见「重试」按钮，不再静默无响应。node 直测零浏览器依赖。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { dockRailHtml, paintDock, openDockRef, dockBodyHtml, RESOURCE_TAB_KEY } from '../src/screens/chat-dock.js';
import { CHAT } from '../src/screens/chat-state.js';

const dockSrc = readFileSync(new URL('../src/screens/chat-dock.js', import.meta.url), 'utf8');

function fakeEl() {
  const holder = documentStub();
  holder.innerHTML = dockRailHtml();
  return holder;
}
function documentStub() {
  const els = {};
  const q = (sel) => {
    if (!els[sel]) {
      els[sel] = {
        sel, hidden: true, innerHTML: '', textContent: '',
        querySelector: (s) => q(s),
        addEventListener: (_t, fn) => { els[sel]._on = fn; },
      };
    }
    return els[sel];
  };
  return { querySelector: q, _els: els };
}

const REF = { kind: 'Proposal', scope: 'global', name: 'proposal-7cdf139d' };

function reset() {
  CHAT.dockTabs = [];
  CHAT.dockActive = '';
  CHAT.refs = { docs: [], files: [], chunks: [] };
  CHAT.refsChunks = [];
  CHAT.builtin = false;
}

test('#10 点引用后 dock tabs/body 必须解除 hidden（旧病根：只写 innerHTML 不翻转 hidden）', () => {
  reset();
  const el = fakeEl();
  openDockRef(el, null, REF, '<div class="chat-dock-doc">正文</div>');
  const strip = el.querySelector('[data-cc-dock-tabs]');
  const body = el.querySelector('[data-cc-dock-body]');
  assert.equal(strip.hidden, false, '有真实引用 tab=tab 条必须可见');
  assert.equal(body.hidden, false, '激活 tab=正文必须可见');
  assert.match(strip.innerHTML, /data-cc-dock-tab/, 'tab 锚已渲染');
  assert.match(body.innerHTML, /proposal-7cdf139d|chat-dock-doc/, '正文已渲染');
});

test('#10 纯资源占位 tab 不占常驻版面（#124 口径保持：hidden 直到真实引用被打开）', () => {
  reset();
  const el = fakeEl();
  paintDock(el); // 只有 ensureDock 默认资源 tab=不展开
  assert.equal(el.querySelector('[data-cc-dock-tabs]').hidden, true);
  assert.equal(el.querySelector('[data-cc-dock-body]').hidden, true);
  const html = dockBodyHtml({ key: RESOURCE_TAB_KEY }, CHAT.refs);
  assert.ok(html.length > 0, '资源 tab 正文仍可进抽屉渲染');
});

test('#10 打不开=可见重试出口：错误 tab 正文带重试按钮，源码锚接线在场', () => {
  reset();
  const html = dockBodyHtml({ key: 'obj:Doc/global/x', error: '文档直读失败（网络）' }, CHAT.refs);
  assert.match(html, /data-cc-dock-retry/, '重试按钮在场');
  assert.match(html, /重试/);
  assert.match(html, /文档直读失败/, '错误词形可见');
  assert.match(dockSrc, /data-cc-dock-retry.*&gt;|data-cc-dock-retry/, '');
  assert.match(dockSrc, /loadDockTab\(el, c, active\)/, '重试按钮接线到 loadDockTab');
});

test('#10 源码锚：paintDock 翻转 strip/body hidden（真实引用 tab 存在才展开）', () => {
  assert.match(dockSrc, /strip\.hidden = !realTabs\.length/, 'tab 条 hidden 翻转条件');
  assert.match(dockSrc, /body\.hidden = !active \|\| active\.key === RESOURCE_TAB_KEY/, '正文 hidden 翻转条件');
});
