/* chat-transcript-retry.test.mjs —— 转录读面 503/超时自动重试并保留既有内容。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';

const flush = async () => { for (let i = 0; i < 8; i += 1) await Promise.resolve(); };

test('转录瞬时 503：保留已有消息、挂自动重试提示并按退避再次读取', async (t) => {
  const { window } = consoleDom(t);
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const { CHAT } = await import('../src/screens/chat-state.js');
  const { refreshTranscript } = await import('../src/screens/chat-stream.js');
  const { resetRetry } = await import('../src/screens/chat-transcript-retry.js');
  const { setLocale } = await import('../src/core/i18n.js');
  const saved = { ...CHAT, pending: [...CHAT.pending] };
  t.after(() => {
    resetRetry(CHAT.sessionId);
    Object.assign(CHAT, saved);
    t.mock.timers.reset();
  });
  setLocale('zh');
  CHAT.sessionId = 's-503';
  CHAT.transcriptCache = null;
  CHAT.lastNodes = [{ seq: 1, kind: 'user', text: 'existing' }];
  CHAT.lastSeq = 1;
  CHAT.painted = new Set(['1']);
  const el = window.document.createElement('div');
  const box = window.document.createElement('div');
  box.setAttribute('data-cc-tr', '');
  box.innerHTML = '<div class="chat-col" data-cc-col><div class="existing">已有消息</div></div>';
  el.append(box);
  window.document.body.append(el);
  let calls = 0;
  const f = {
    transcriptSince: async () => {
      calls += 1;
      return { status: 503, data: { error: 'upstream unavailable' } };
    },
  };
  await refreshTranscript(el, f);
  await flush();
  assert.equal(calls, 1);
  assert.ok(box.querySelector('.existing'), '瞬时失败不得清掉已渲染转录');
  const note = box.querySelector('[data-cc-transient]');
  assert.ok(note, '应显示瞬时失败提示');
  assert.match(note.textContent, /503/);
  assert.match(note.textContent, /保留当前内容/);
  assert.match(note.textContent, /1 秒后自动重试/);
  assert.ok(note.querySelector('[data-cc-retry="transcript"]'));
  assert.equal(CHAT.lastSeq, 1, '瞬时失败不清空读游标');
  assert.equal(CHAT.painted.has('1'), true);
  t.mock.timers.tick(1000);
  await flush();
  assert.equal(calls, 2, '到期后自动重试');
  assert.match(box.querySelector('[data-cc-transient]').textContent, /2 秒后自动重试/);
  assert.ok(box.querySelector('.existing'), '重试仍失败时继续保留已有消息');
});

test('转录硬失败 404：不自动重试，显式显示不可读并清空游标', async (t) => {
  const { window } = consoleDom(t);
  t.mock.timers.enable({ apis: ['setTimeout'] });
  t.after(() => t.mock.timers.reset());
  const { CHAT } = await import('../src/screens/chat-state.js');
  const { refreshTranscript } = await import('../src/screens/chat-stream.js');
  const { resetRetry } = await import('../src/screens/chat-transcript-retry.js');
  const { setLocale } = await import('../src/core/i18n.js');
  const saved = { ...CHAT, pending: [...CHAT.pending] };
  t.after(() => {
    resetRetry(CHAT.sessionId);
    Object.assign(CHAT, saved);
  });
  setLocale('zh');
  CHAT.sessionId = 's-404';
  CHAT.transcriptCache = null;
  CHAT.lastNodes = [{ seq: 1, kind: 'user', text: 'existing' }];
  CHAT.lastSeq = 1;
  CHAT.painted = new Set(['1']);
  const el = window.document.createElement('div');
  const box = window.document.createElement('div');
  box.setAttribute('data-cc-tr', '');
  box.innerHTML = '<div class="chat-col" data-cc-col><div class="existing">已有消息</div></div>';
  el.append(box);
  let calls = 0;
  const f = {
    transcriptSince: async () => {
      calls += 1;
      return { status: 404, data: { error: 'session not found' } };
    },
  };
  await refreshTranscript(el, f);
  await flush();
  assert.equal(calls, 1);
  assert.match(box.textContent, /转录暂不可读（404 · session not found）/);
  assert.equal(box.querySelector('[data-cc-transient]'), null);
  assert.ok(box.querySelector('[data-cc-retry="transcript"]'));
  assert.equal(CHAT.lastSeq, 0);
  assert.equal(CHAT.painted.size, 0);
});
