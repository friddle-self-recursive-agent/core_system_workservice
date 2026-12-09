/* issue207-chat-list-paint.test.mjs —— #207 会话 list 全屏页注水（数据面 #206 清理口径消费）：
 * 死条目不上屏、归档收折叠组、条目点击=详情深链、读失败=显式词形不冒充空清单。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { paintSessionList } from '../src/screens/chat.js';

test('#206 list 页注水：死条目不上屏，归档收折叠组，条目点击=详情深链', async () => {
  const box = { innerHTML: '', querySelectorAll: () => [] };
  const el = { isConnected: true, querySelector: (sel) => (sel === '[data-cc-list]' ? box : null) };
  const now = Date.now();
  const f = { sessions: async () => ({ status: 200, data: { items: [
    { sessionId: 's-live', title: '进行中的会话', updatedAt: now - 1000 },
    { sessionId: 's-dead', title: '死条目', agentAvailable: false, updatedAt: now - 2000 },
    { sessionId: '', title: '无 id 条目', updatedAt: now - 3000 },
    { sessionId: 's-arch', title: '归档的会话', updatedAt: now - 4000, state: 'archived' },
    { sessionId: 's-stale', title: '24h 前的死条目', updatedAt: now - 25 * 3600 * 1000 },
  ] } }) };
  await paintSessionList(el, f);
  assert.ok(!box.innerHTML.includes('死条目'), 'agent 不可用条目不上屏');
  assert.ok(!box.innerHTML.includes('无 id 条目'), '无 id 条目不屏');
  assert.ok(!box.innerHTML.includes('24h 前的死条目'), '超 24h 死条目不屏');
  assert.match(box.innerHTML, /进行中的会话/, '活会话在册');
  assert.match(box.innerHTML, /已归档会话（1）/, '归档收折叠组');
  assert.match(box.innerHTML, /data-cc-sess-open="s-live"/, '条目点击=打开会话');
  const bad = { isConnected: true, querySelector: () => box };
  await paintSessionList(bad, { sessions: async () => ({ status: 500, data: {} }) });
  assert.match(box.innerHTML, /会话暂不可读（500）/, '读失败=显式词形不冒充空清单');
});


test('#207 两级路由：list 条目深链 + 默认 list 骨架 + 详情页无侧栏清单', async () => {
  const { sessionOpenRoute, chatListShellHtml, sessionListRowHtml } = await import('../src/screens/chat.js');
  assert.equal(sessionOpenRoute('s-1'), 'session/s-1', '条目点击=详情路由词形');
  assert.equal(sessionOpenRoute(''), '', '无 id 不造死链');
  const shell = chatListShellHtml();
  assert.match(shell, /data-cc-list/, 'list 全屏页有清单槽');
  assert.match(shell, /data-cc-new/, '新会话=主按钮');
  assert.doesNotMatch(shell, /data-cc-tr|data-cc-text|data-cc-sessions/, 'list 页无转录/composer/侧栏清单');
  const row = sessionListRowHtml({ sessionId: 's-9', title: '运行会话', running: true, updatedAt: Date.now() }, '');
  assert.match(row, /data-cc-sess-open="s-9"/, '条目可点开详情');
  assert.match(row, /运行中/, '运行徽标');
  const src = readFileSync(new URL('../src/screens/chat.js', import.meta.url), 'utf8');
  assert.match(src, /data-cc-back-list[^\n]*← [^\n]*会话列表/, '详情页返回锚=← 会话列表');
  assert.match(src, /sessionListRows\(pruneDeadSessions\(items, Date\.now\(\)\)\)/, 'list 页先做 #206 存量死条目清理');
  assert.match(src, /#207 侧栏形态退场/, '侧栏退场有落地注记');
});
