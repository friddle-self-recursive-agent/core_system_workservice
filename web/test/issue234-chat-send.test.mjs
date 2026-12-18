/* issue234-chat-send.test.mjs —— #234 发送链路无反馈/草稿时序相反 + 会话行无复制深链。
 * 验收锚：① chat 门面真的 import 到 doSend/doStop（此前门面引用未导入符号=点击即 ReferenceError，
 * 这才是「按钮/回车均无反应」的根因）；② 空文本/未就绪 disabled+title；③ 失败草稿保留、
 * toast + 会话内可见系统消息；④ 成功才清空；⑤ list 行右上角复制链接纯图标。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { doSend, syncSendState, pendingNodes } from '../src/screens/chat-stream.js';
import { nodeHtml } from '../src/screens/chat-views.js';
import { sessionListRowHtml } from '../src/screens/chat.js';
import { CHAT } from '../src/screens/chat-state.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

function resetChat() {
  CHAT.sessionId = 's-1';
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
  const ta = { value: text, style: {}, dispatchEvent() {}, focus() {} };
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

test('#234 根因回归：chat 门面必须导入 doSend/doStop（否则点击/回车抛 ReferenceError=零请求）', () => {
  const src = readFileSync(new URL('../src/screens/chat.js', import.meta.url), 'utf8');
  assert.match(src, /refreshSessions, refreshTranscript, bindRetry, doSend, doStop/,
    '门面发送/停止符号有真实 import');
  assert.match(src, /doSend, doStop, autoGrow, syncSendState, probeChatReady \} from '\.\/chat-stream\.js'/,
    '输入框自适应 autoGrow 与按钮态 syncSendState 有真实 import');
  assert.match(src, /openSchemeModal, openApplyView,/s, 'apply 确认符号也有 import');
});

test('#234 发送前校验：空文本/未就绪 disabled + title 说明；有文本才可发', () => {
  resetChat();
  const a = fakeEl('');
  syncSendState(a.el);
  assert.equal(a.btn.disabled, true, '空文本=disabled');
  assert.equal(a.btn.title, '请输入内容后发送', 'title 说明为什么不能发');

  a.ta.value = '创建一个 workflow';
  syncSendState(a.el);
  assert.equal(a.btn.disabled, false, '有文本=可发');
  assert.equal(a.btn.title, '发送');

  a.btn.attrs['data-ready'] = '0';
  syncSendState(a.el);
  assert.equal(a.btn.disabled, true, '未就绪=disabled');
  assert.equal(a.btn.title, '对话功能未就绪——无法发送');

  a.btn.attrs['data-ready'] = '1';
  CHAT.readOnly = true;
  syncSendState(a.el);
  assert.equal(a.btn.disabled, true);
  assert.equal(a.btn.title, '已归档（只读）');
});

test('#234 失败有 toast（含 HTTP 状态/错误词），不只静默失败', () => {
  const src = readFileSync(new URL('../src/screens/chat-stream.js', import.meta.url), 'utf8');
  assert.match(src, /toast\(esc\(tr\('发送失败（'\)/, '失败分支调用 toast');
  assert.match(src, /——草稿已保留/, 'toast/note 说明草稿保留');
});

test('#234 发送中 loading + 失败草稿保留 + 原因写进会话（可不只 toast）', async () => {
  resetChat();
  const { el, ta, note, btn, spin, col } = fakeEl('创建一个 workflow：每日一次触发');
  const timers = [];
  const origST = globalThis.setTimeout;
  globalThis.setTimeout = (fn) => { timers.push(fn); return 0; };
  try {
    await doSend(el, { send: async () => ({ status: 500, data: { error: 'backend boom' } }) });
  } finally {
    globalThis.setTimeout = origST;
  }
  assert.equal(ta.value, '创建一个 workflow：每日一次触发', '失败草稿回填（#509：乐观清空后 fail 恢复，等价 dsh restore）');
  assert.match(note.textContent, /发送失败（500 · backend boom）/, 'note 含 HTTP 状态/错误词');
  assert.equal(CHAT.sending, false, '失败后退出 loading');
  assert.equal(btn.classList.contains('sending'), false, '按钮 loading 已收');
  assert.equal(spin.hidden, true, 'loading 圈收');
  assert.equal(CHAT.failed.length, 1, '失败进失败账');
  assert.match(col.html, /chat-sendfail/, '会话内出现可见失败系统消息');
  assert.match(col.html, /发送失败（500 · backend boom）/, '系统消息带原因');
  assert.match(col.html, /data-cc-retry=/, '系统消息带重试');
});

test('#509 点发送即乐观清空（不等 HTTP 返回）——pending 行即时展示', async () => {
  resetChat();
  const { el, ta } = fakeEl('  把这段整理成文档  ');
  let resolveSend;
  const origST = globalThis.setTimeout;
  globalThis.setTimeout = () => 0;
  const gate = new Promise((res) => { resolveSend = res; });
  try {
    const p = doSend(el, { send: async () => { await gate; return { status: 200, data: {} }; } });
    assert.equal(ta.value, '', '#509：send 尚未返回，composer 已乐观清空（同步段完成）');
    assert.equal(CHAT.pending.length, 1, 'pending 行已入账（即时展示源）');
    resolveSend();
    await p;
  } finally {
    globalThis.setTimeout = origST;
  }
  assert.equal(ta.value, '', '成功后仍为空');
});

test('#234 成功才清空输入框', async () => {
  resetChat();
  const { el, ta } = fakeEl('  把这段整理成文档  ');
  const origST = globalThis.setTimeout;
  globalThis.setTimeout = () => 0;
  try {
    await doSend(el, { send: async () => ({ status: 200, data: {} }) });
  } finally {
    globalThis.setTimeout = origST;
  }
  assert.equal(ta.value, '', '成功=清空输入框');
  assert.equal(CHAT.failed.length, 0, '成功不入失败账');
});

test('#234 pendingNodes 失败行→nodeHtml 系统消息（原因+重试）', () => {
  resetChat();
  CHAT.failed = [{ text: 'hi', requestId: 'cc-1', error: '503 · upstream' }];
  const rows = pendingNodes();
  assert.equal(rows[0].kind, 'sendfail');
  const html = nodeHtml(rows[0], null);
  assert.match(html, /chat-sendfail/);
  assert.match(html, /503 · upstream/);
  assert.match(html, /data-cc-retry="cc-1"/);
});

test('#234 会话列表行：右上角复制链接纯图标（#221 规范），行仍可打开详情', () => {
  const row = sessionListRowHtml({ sessionId: 's-9', title: '运行会话', running: true, updatedAt: Date.now() }, '');
  assert.match(row, /^<div class="chat-li/, '行容器=div（button 内不能再嵌复制 button）');
  assert.match(row, /data-cc-sess-open="s-9"/, '行仍可打开详情');
  assert.match(row, /role="link" tabindex="0"/, 'div 行保留键盘语义');
  assert.match(row, /class="btn btn-ghost sm copy-link chat-li-copy"[\s\S]*?data-copy-link="session\/s-9"/,
    '复制图标在行右上角（chat-li-copy）');
  assert.match(row, /复制链接/, '复制入口在行右上角（#307：⧉ tofu 退役改文字形态）');
  assert.doesNotMatch(row, /复制详情链接/, '不写文字按钮');
  assert.equal((row.match(/<button/g) || []).length, 1, '行内只有复制图标一个 button');
});

test('late workflow-authoring receipts only settle the matching send', async () => {
  resetChat();
  const { reconcileChatReceipts } = await import('../src/screens/chat-stream.js');
  const { el, ta, note } = fakeEl('纯聊天，核对结果');
  CHAT.lastNodes = [{seq:5}];
  let id;
  await doSend(el, { send: async (_sid, _text, _mode, key) => { id = key; return {status:504}; } });
  assert.ok(id);
  const message = (seq, requestId) => ({ seq, type:'user/message', data:{requestId, content:[{type:'text', text:'纯聊天，核对结果'}]} });
  reconcileChatReceipts(el, 'other', [message(7,id)]);
  reconcileChatReceipts(el, 's-1', [message(4), message(6,'other')]);
  assert.equal(CHAT.failed.length, 1);
  ta.value = '新草稿';
  reconcileChatReceipts(el, 's-1', [message(7,id)]);
  assert.equal(CHAT.failed.length, 0);
  assert.equal(ta.value, '新草稿');
  assert.match(note.textContent, /已送达/);
});

test('an acknowledged message stays delivered after the gateway times out', async () => {
  resetChat();
  const { reconcileChatReceipts } = await import('../src/screens/chat-stream.js');
  const { el, ta, note } = fakeEl('对话');
  await doSend(el, { send: async (sid, text, _mode, requestId) => {
    reconcileChatReceipts(el, sid, [{seq:6, type:'user/message', data:{requestId,content:[{type:'text',text}]}}]);
    return {status:504};
  }});
  assert.equal(CHAT.failed.length, 0);
  assert.equal(ta.value,'');
  assert.match(note.textContent, /已送达/);
});
