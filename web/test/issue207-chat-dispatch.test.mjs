/* issue207-chat-dispatch.test.mjs —— #207 路由级回归：同一门面按 ctx.route 分派——
 * chatlist（含 agent 过滤入口）落 list 全屏骨架，不带转录/composer/侧栏；
 * 默认入口 #/chat 由 main.js 归并到 chatlist（路由表约束，源码断言）。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { render } from '../src/screens/chat.js';

function screenEl() {
  const box = { innerHTML: '', querySelectorAll: () => [] };
  const el = {
    innerHTML: '',
    isConnected: true,
    classList: { add() {}, remove() {}, toggle() {} },
    addEventListener() {},
    querySelector: (sel) => (sel === '[data-cc-list]' ? box : null),
    querySelectorAll: () => [],
  };
  return { el, box };
}

test('#207 render(chatlist)：落 list 全屏骨架（无转录/composer/侧栏清单）', async () => {
  const { el, box } = screenEl();
  const previous = globalThis.window;
  let complete;
  globalThis.window = { __CC: { chatFaces: { sessions: () => new Promise((resolve) => { complete = resolve; }) } } };
  try {
    render(el, { route: 'chatlist', params: {}, go() {} });
  } finally {
    if (previous === undefined) delete globalThis.window;
    else globalThis.window = previous;
  }
  complete({ status: 200, data: { items: [] } });
  assert.match(el.innerHTML, /chat-screen chat-list/, 'list 屏骨架');
  assert.match(el.innerHTML, /data-cc-list/, '清单槽在册');
  assert.match(el.innerHTML, /data-cc-new/, '新会话主按钮在册');
  assert.doesNotMatch(el.innerHTML, /data-cc-tr|data-cc-text|data-cc-sessions/, 'list 无转录/composer/旧侧栏');
  assert.match(el.innerHTML, /会话现读中/, '清单槽进入现读态');
  assert.equal(box.innerHTML, '', '异步注水未到账前不伪造条目');
  await new Promise((resolve) => setImmediate(resolve));
});

test('#207 render(chatlist/:agent)：agent 入口仍是 list，写清语境并可回全部会话', () => {
  const { el } = screenEl();
  render(el, { route: 'chatlist', params: { agent: 'core-headless' }, go() {} });
  assert.match(el.innerHTML, /core-headless 的会话/, 'agent 语境上屏');
  assert.match(el.innerHTML, /data-go="chatlist"/, '回全部会话出口');
  assert.doesNotMatch(el.innerHTML, /data-cc-tr|data-cc-text/, '不被当成详情页');
});

test('#207 main.js 路由表：#/chat 归并 chatlist；旧 #/chat/<uuid> 仍进详情', () => {
  const src = readFileSync(new URL('../src/main.js', import.meta.url), 'utf8');
  assert.match(src, /\.route\('chat', \(\) => router\.go\('chatlist'\)\)/, '#/chat 默认归并 list');
  assert.match(src, /isUuid\(a\)\) return lazyScreen\('chat'\)\(el, params\)/, '旧 uuid 深链保留详情');
  assert.match(src, /router\.go\(a \? 'chatlist\/' \+ encodeURIComponent\(a\) : 'chatlist'\)/, 'agent 词形归并 list/:agent');
});
