/* issue256-chat-send.test.mjs —— #256 发送消息零请求/草稿不清/状态恒空闲的失败链回归。
 *
 * 现场（旧部署）：点发送/回车零网络请求、草稿留在输入框、状态仍「空闲」。
 * 契约：①新会话发送=create+send 各一次，成功才清草稿且转录出现 user 气泡；
 * ②失败显式报错（状态+原因）并保留草稿，绝不静默；③发送面缺席/会话面不可达时
 * 输入前即禁用发送并给出原因文案（title 与注记同源）。
 * 本测试零真实网络、零内网地址/凭据词形。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { doSend, syncSendState, probeChatReady, markChatNotReady } from '../src/screens/chat-stream.js';
import { CHAT } from '../src/screens/chat-state.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

function resetChat() {
  CHAT.sessionId = '';
  CHAT.readOnly = false;
  CHAT.pending = [];
  CHAT.failed = [];
  CHAT.sending = false;
  CHAT.state = null;
  CHAT.lastSeq = 0;
  CHAT.painted = new Set();
  CHAT.lastNodes = [];
  CHAT.refs = {};
  CHAT.paintRefs = null;
  CHAT.ctx = null;
  CHAT.builtin = true;
  CHAT.target = null;
  CHAT.artifact = null;
}

function fakeEl(text = '') {
  const cls = new Set();
  const spin = { hidden: true };
  const ico = { textContent: '↑' };
  const btn = {
    dataset: { mode: 'queue' }, disabled: false, title: '', attrs: {},
    classList: {
      toggle(c, on) { if (on) cls.add(c); else cls.delete(c); },
      add(c) { cls.add(c); }, remove(c) { cls.delete(c); }, contains(c) { return cls.has(c); },
    },
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : (k === 'data-ready' ? '1' : null); },
    setAttribute(k, v) { this.attrs[k] = String(v); },
    querySelector(sel) { return sel === '[data-cc-send-spin]' ? spin : null; },
  };
  const ta = { value: text, style: {}, dispatchEvent() {}, focus() {}, readOnly: false, placeholder: '' };
  const note = { textContent: '' };
  const col = {
    innerHTML: '', html: '', querySelectorAll: () => [], querySelector: () => null,
    insertAdjacentHTML(_pos, html) { this.html += html; },
  };
  const box = { querySelector: (sel) => (sel === '[data-cc-col]' ? col : null), scrollHeight: 100, scrollTop: 100, clientHeight: 100 };
  const el = {
    isConnected: true,
    querySelector(sel) {
      return {
        '[data-cc-text]': ta, '[data-cc-send]': btn, '[data-cc-note]': note, '[data-cc-tr]': box,
      }[sel] || null;
    },
  };
  return { el, ta, btn, note, spin, col };
}

function quietTimers() {
  const orig = globalThis.setTimeout;
  globalThis.setTimeout = () => 0;
  return () => { globalThis.setTimeout = orig; };
}

test('#256 新会话发送：create+send 各一次，成功才清草稿且 user 气泡上屏', async () => {
  resetChat();
  const { el, ta, note, btn, col } = fakeEl('ping');
  const calls = [];
  const f = {
    sessions: async () => ({ status: 200, data: { items: [] } }),
    create: async () => { calls.push('create'); return { status: 200, data: { sessionId: 's-256' } }; },
    send: async (sid, text) => { calls.push('send:' + sid + ':' + text); return { status: 200, data: { ok: true } }; },
  };
  const restore = quietTimers();
  try {
    await doSend(el, f);
  } finally { restore(); }
  assert.deepEqual(calls, ['create', 'send:s-256:ping'], '发送=一次建档+一次 send 请求');
  assert.equal(ta.value, '', '成功后才清空草稿');
  assert.equal(note.textContent, '已发送。');
  assert.equal(CHAT.sessionId, 's-256');
  assert.equal(CHAT.sending, false);
  assert.match(col.html, /ping/, '转录立即出现 user 待达气泡（agent 未回也可见）');
});

test('#256 发送失败：显式报错（状态+原因）且保留草稿，按钮退出 loading', async () => {
  resetChat();
  CHAT.sessionId = 's-256';
  const { el, ta, note, btn } = fakeEl('写一个巡检流程');
  const restore = quietTimers();
  try {
    await doSend(el, { send: async () => ({ status: 503, data: { error: '模型账号未配置' } }) });
  } finally { restore(); }
  assert.equal(ta.value, '写一个巡检流程', '失败保留草稿可重试');
  assert.match(note.textContent, /发送失败（503 · 模型账号未配置）/, '原因含 HTTP 状态与后端错误词');
  assert.equal(btn.disabled, false, '失败后按钮可重试');
  assert.equal(CHAT.sending, false);
  assert.equal(CHAT.failed.length, 1);
});

test('#256 发送面缺席：输入前禁用 + title/注记同源原因（不静默返回）', async () => {
  resetChat();
  const live = fakeEl('ping');
  const okLive = await probeChatReady(live.el, {
    sessions: async () => ({ status: 200, data: {} }), send: async () => ({ status: 200 }),
  });
  assert.equal(okLive, true, '发送面在时会话面可达=就绪');
  assert.equal(live.btn.disabled, false, '发送面在时不禁用');

  const { el, btn, note } = fakeEl('ping');
  const ok = await probeChatReady(el, { sessions: async () => ({ status: 200, data: {} }) });
  assert.equal(ok, false);
  assert.equal(btn.disabled, true);
  assert.match(btn.title, /发送面缺席/);
  assert.equal(note.textContent, btn.title, '注记与 title 同一句原因');

  resetChat();
  const b = fakeEl('ping');
  await doSend(b.el, { sessions: async () => ({ status: 200, data: {} }) });
  assert.equal(b.btn.disabled, true);
  assert.match(b.btn.title, /发送面缺席/);
  assert.equal(b.ta.value, 'ping', '未接线时不丢草稿');
});

test('#256 会话面不可达（404）：探活即禁用并显示状态码', async () => {
  resetChat();
  const { el, btn } = fakeEl('ping');
  const ok = await probeChatReady(el, { send: async () => ({ status: 200 }), sessions: async () => ({ status: 404, data: {} }) });
  assert.equal(ok, false);
  assert.equal(btn.disabled, true);
  assert.match(btn.title, /会话面不可达（404）/);
});

test('#256 markChatNotReady 的原因不被 syncSendState 泛化覆盖', () => {
  resetChat();
  const { el, ta, btn } = fakeEl('ping');
  markChatNotReady(el, '宿主未连接——无法发送');
  syncSendState(el);
  assert.equal(btn.disabled, true);
  assert.equal(btn.title, '宿主未连接——无法发送');
});
