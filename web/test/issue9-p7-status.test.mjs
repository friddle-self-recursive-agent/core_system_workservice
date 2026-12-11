// issue9-p7-status.test.mjs —— #9 P1-7 状态语义：彩色状态徽章（非按钮）+ 停止词形可见文字。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { stateChipsHtml } from '../src/screens/chat-stream.js';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
// composerHtmlInner 不入门面导出面（w5chat ② 导出面精确一致=40 项锚）——源码锚直测。
const chatSrc = readFileSync(fileURLToPath(new URL('../src/screens/chat.js', import.meta.url)), 'utf8');
const streamSrc = readFileSync(fileURLToPath(new URL('../src/screens/chat-stream.js', import.meta.url)), 'utf8');

test('#9 P1-7 运行中=彩色 run 徽章（span role=status，非按钮不冒充动作）', () => {
  const html = stateChipsHtml({ running: true });
  assert.match(html, /chat-status-badge run/);
  assert.match(html, /data-cc-run-state="running"/);
  assert.match(html, /运行中/);
  assert.ok(!/<button/.test(html), '状态徽章不是按钮');
  assert.match(html, /role="status"/);
});

test('#9 P1-7 空闲=灰点 idle 徽章（不是 mute chip 弱语义）', () => {
  const html = stateChipsHtml({ running: false });
  assert.match(html, /chat-status-badge idle/);
  assert.match(html, /空闲/);
  assert.ok(!html.includes('chip mute'), '不再用「像按钮」的 chip 词形');
});

test('#9 P1-7 排队=queue 徽章随行；无排队不出', () => {
  assert.match(stateChipsHtml({ running: false, queueDepth: 2 }), /chat-status-badge queue/);
  assert.match(stateChipsHtml({ running: false, queueDepth: 2 }), /排队 2/);
  assert.ok(!stateChipsHtml({ running: true }).includes('queue'));
});

test('#9 P1-7 composer 发送按钮带可见「停止」词槽（运行态可见，静默态隐藏）', () => {
  assert.ok(chatSrc.includes("'<span class=\"chat-send-word\" data-cc-send-word' + (running ? '' : ' hidden')"),
    '发送按钮含停止词槽（运行态不带 hidden）');
  assert.match(chatSrc, /data-cc-send-word/, '停止词稳定锚');
  assert.ok(streamSrc.includes("word.textContent = tr('停止'); word.hidden = !running;"),
    'paintState 随态切停止词');
});
