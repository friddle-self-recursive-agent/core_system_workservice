/* issue206-chat-list.test.mjs —— #206 会话清单清理 + 命名单一化：
 * ① 死条目清理（无 sessionId / 宿主声明 agentAvailable=false / 同 id 重复）在 sessionListRows 单点；
 * ② 清单按最近活动倒序、归档行只读分组（不作默认选中）；
 * ③ 清单渲染消费 sessionListRows，用户可见词形不再叫「会话清单/历史会话」；
 * ④ agent 询问读失败词形统一「会话读取失败」；EN 词条在场。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { sessionListRows, pruneDeadSessions, sessionRowTitle } from '../src/core/session-lifecycle.js';
import { sessionsHtml } from '../src/screens/chat-stream.js';

const root = new URL('../../', import.meta.url);
const read = (p) => readFileSync(new URL(p, root), 'utf8');
const strip = (s) => s.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');

test('#206 死条目清理：无 id / agent 不可用 / 重复行（保留最新）', () => {
  const { active, archived } = sessionListRows([
    { sessionId: '', title: '空 id 死条目', updatedAt: 9 },
    { sessionId: 's-dead', agentAvailable: false, title: 'agent 不可用', updatedAt: 8 },
    { sessionId: 's-1', title: '旧拍', updatedAt: 100 },
    { sessionId: 's-1', title: '新拍', updatedAt: 200 },
    { sessionId: 's-2', title: '归档', updatedAt: 150, state: 'archived' },
    { sessionId: 's-3', title: '活跃', updatedAt: 50 },
    null,
  ]);
  assert.deepEqual(active.map((s) => s.sessionId), ['s-1', 's-3'], '死条目清退+最新拍覆盖+倒序');
  assert.equal(active[0].title, '新拍', '同 id 重复保留 updatedAt 最新');
  assert.deepEqual(archived.map((s) => s.sessionId), ['s-2'], '归档行分组');
  assert.deepEqual(sessionListRows(null), { active: [], archived: [] }, '空入参不炸');
});

test('#206 存量清理：非运行中且超 24h 的死条目退场；运行中/归档不受年龄影响', () => {
  const now = Date.now();
  const items = [
    { sessionId: 's-dead', title: '25h 死条目', updatedAt: now - 25 * 3600 * 1000 },
    { sessionId: 's-running', title: '运行中', running: true, updatedAt: now - 72 * 3600 * 1000 },
    { sessionId: 's-arch', title: '归档', state: 'archived', updatedAt: now - 72 * 3600 * 1000 },
    { sessionId: 's-fresh', title: '刚结束', updatedAt: now - 11 * 3600 * 1000 },
  ];
  assert.deepEqual(pruneDeadSessions(items, now).map((s) => s.sessionId), ['s-running', 's-arch', 's-fresh'], '超 24h 死条目退场');
  assert.deepEqual(pruneDeadSessions(items, now + 25 * 3600 * 1000).map((s) => s.sessionId), ['s-running', 's-arch'], '时点推进后 11h 条目也过期退场；运行中/归档不受影响');
  assert.deepEqual(pruneDeadSessions(null, now), [], '空入参不炸');
});

test('#206 排序：运行中置顶，其余按 updatedAt 倒序', () => {
  const { active } = sessionListRows([
    { sessionId: 's-new', updatedAt: 300 },
    { sessionId: 's-live', running: true, updatedAt: 100 },
    { sessionId: 's-old', updatedAt: 200 },
  ]);
  assert.deepEqual(active.map((s) => s.sessionId), ['s-live', 's-new', 's-old'], '运行中置顶 + 最近活动倒序');
});

test('#206 chat 侧栏：24h 死条目退场，运行中长跑会话跨分组置顶并带徽标', () => {
  const now = new Date('2026-12-02T12:00:00Z').getTime();
  const html = sessionsHtml([
    { sessionId: 'dead', title: '11h 前死会话', updatedAt: now - 25 * 3600 * 1000 },
    { sessionId: 'live-old', title: '长跑会话', running: true, updatedAt: now - 3 * 24 * 3600 * 1000 },
    { sessionId: 'today', title: '今天的会话', updatedAt: now - 3600 * 1000 },
    { sessionId: 'earlier', title: '昨晚的会话', updatedAt: now - 20 * 3600 * 1000 },
  ], '', new Map(), now);
  assert.ok(!html.includes('11h 前死会话'), '超 24h 非运行中死条目不在侧栏');
  assert.ok(html.includes('长跑会话'), '运行中会话不受 24h 清理');
  assert.ok(html.includes('运行中'), '运行中分组头/徽标在场');
  const liveAt = html.indexOf('data-sess-pick="live-old"');
  assert.ok(liveAt >= 0 && liveAt < html.indexOf('今天的会话'), '运行中置顶（在「今天」之前）');
  assert.ok(html.indexOf('今天的会话') < html.indexOf('昨晚的会话'), '其余仍按最近活动倒序');
  assert.ok(html.includes('今天') && html.includes('更早'), 'today/earlier 分组保留');
});

test('#206 匿名行区分度：无上下文时降级「会话 <id 后 6 位>」而非全场同名「会话」', () => {
  assert.equal(sessionRowTitle({ sessionId: 'abcdefgh123456' }), '会话 123456');
  assert.equal(sessionRowTitle({ sessionId: 'session-7a9b511d-498d-4a09-b1b7-df5c1b9e7e2a' }),
    '会话 9e7e2a', '裸 uuid 只取末 6 位，不裸示');
  assert.equal(sessionRowTitle({}), '会话', '无 id 无信号=诚实「会话」');
  assert.equal(sessionRowTitle({ sessionId: 'x', taskName: 'gh-issue-trigger #594 · #194' }),
    'gh-issue-trigger #594 · #…', '有上下文优先上下文（行面 26 字宽收敛）');
});

test('#206 命名统一：清单渲染消费 sessionListRows，旧词形退场', () => {
  const stream = strip(read('web/src/screens/chat-stream.js'));
  assert.match(stream, /sessionListRows\(pruneDeadSessions\(items/, 'chat 侧栏同样消费 24h 死条目清理');
  assert.match(stream, /已归档会话（\{n\}）/, '归档分组词形统一');
  assert.ok(!stream.includes('会话清单'), '不再有「会话清单」词形');
  assert.ok(!stream.includes('历史会话'), '不再有「历史会话」词形');
  const aq = strip(read('web/src/screens/agent-questions.js'));
  assert.match(aq, /会话读取失败/, 'agent 询问读失败词形统一');
  assert.ok(!aq.includes('会话清单读取失败'), '旧错误词形退场');
  const en = JSON.parse(read('web/src/core/locales/en.json'));
  for (const k of ['已归档会话（{n}）', '还没有会话——点「新会话」开始。', '会话读取失败：']) {
    assert.ok(en[k], 'EN 词条在场: ' + k);
  }
});
