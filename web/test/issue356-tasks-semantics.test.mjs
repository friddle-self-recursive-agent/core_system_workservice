/* issue356-tasks-semantics.test.mjs —— #356 任务中心语义分账锚测（用户裁决三项）：
 *   ① 会话不进任务状态列：任务分组只按 Task.status.phase 投影（groupOf 零 session 词形）；
 *      本页单独「会话」栏目（sessionsOf 去重投影 + sessionRowHtml 行态=活性账原词）。
 *   ② run 行一等公民且主标题=run 任务名：runTitleOf 用 #339 title，缺席回退
 *      workflow@#run；`run<N> · <wf>` 机械记账词形退役（源侧 runTaskRows + 前端双锚）。
 *   ③ dist 换版自愈：boot 启动器与屏 chunk 加载失败 404 → 自动强刷一次取新壳
 *      （sessionStorage 哨兵防循环——源码锚 + 纯函数词形直测）。
 * 零 DOM 直测口径（concept-visibility/h6同族）：纯函数断言 + 源码词形锚。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import {
  groupOf, groupTasks, GROUPS, taskRow, runTitleOf, sessionsOf, sessionRowHtml,
} from '../src/screens/tasks.js';

const TASKS_SRC = readFileSync(new URL('../src/screens/tasks.js', import.meta.url), 'utf8');
const ESBUILD_SRC = readFileSync(new URL('../esbuild.mjs', import.meta.url), 'utf8');
const MAIN_SRC = readFileSync(new URL('../src/main.js', import.meta.url), 'utf8');

/* ---------- ① 会话≠任务：不进任务状态列，单独「会话」栏目 ---------- */

test('#356 groupOf 只按 phase 投影——session 活性词形不落任务组（不冒充 running/done）', () => {
  // 会话行态词形不进「正在做/完成」组——任务状态列只按 Task.status.phase 词形投影
  for (const st of ['live', 'ended', 'long-task', 'healed', 'suspected-stall', 'escalated']) {
    const g = groupOf({ status: { phase: st } });
    assert.notEqual(g, 'doing', '会话词形不得计入「正在做」');
    assert.notEqual(g, 'done', '会话词形不得计入「完成」——session 不是任务完成判据');
  }
  // 任务完成判据仍=phase done（run 状态投影），session 在场不抬「完成」计数
  const tasks = [
    { scope: 'g', name: 't-done', status: { phase: 'done' } },
    { scope: 'g', name: 't-run', status: { phase: 'running' } },
  ];
  const g = groupTasks(tasks);
  assert.equal(g.done.length, 1);
  assert.equal(g.doing.length, 1);
  assert.ok(GROUPS.every((x) => !/会话|session/i.test(x.label)), '任务分组词形无会话混入');
});

test('#356 sessionsOf：store.sessions 直读投影 + sessionId 主键去重（零自建状态）', () => {
  const rows = [
    { sessionId: 'session-a', state: 'long-task', taskName: 'developer-system' },
    { sessionId: 'session-a', state: 'long-task' }, // 重复锚（翻窗两见）——去重
    { sessionId: 'pid:1648695', state: 'long-task', taskName: 'verify' },
    { state: 'live' }, // 无 id=不投影（不编造行）
  ];
  const out = sessionsOf({ sessions: () => rows });
  assert.equal(out.length, 2);
  assert.deepEqual(out.map((x) => x.sessionId), ['session-a', 'pid:1648695']);
  assert.equal(sessionsOf(null).length, 0, 'store 缺席=空投影不抛');
  assert.equal(sessionsOf({ sessions: () => [] }).length, 0);
  assert.equal(sessionsOf({}).length, 0, 'sessions 读面缺席=空投影');
});

test('#356 sessionRowHtml：行态=活性账原词 chip，ended 不冒充任务「完成」；深链真链接', () => {
  const html = sessionRowHtml({ sessionId: 'session-a', state: 'escalated', taskName: 'developer-system', lastBeat: new Date().toISOString() });
  assert.match(html, /developer-system/, 'taskName 作行主标题');
  assert.match(html, /escalated/, 'state 原词上屏（不译成任务词形）');
  assert.match(html, /href="#\/session\/session-a"/, '真实会话深链');
  assert.match(html, /class="task-row"/, '与会话行同卡片词形');
  // pid 降级锚=纯文本主区（不冒充会话深链——sessionTargetOf 对非 session-* 词形不路由）
  const pid = sessionRowHtml({ sessionId: 'pid:99', state: 'long-task' });
  assert.match(pid, /pid:99/);
  assert.ok(!/href="#\/session\/pid:99"/.test(pid), 'pid 降级锚不冒充会话深链');
  assert.equal(sessionRowHtml({ sessionId: '' }), '', '无 id=零行不占位');
});

test('#356 任务中心源码锚（#431 重整后口径）：会话栏目退役、会话投影与纯函数保留；任务分账注记在位', () => {
  assert.ok(!/sessionSecHtml|data-task-sess/.test(TASKS_SRC), '#431：会话列表栏目已退役（会话清单在 #/chatlist 域页）');
  assert.match(TASKS_SRC, /sessionsOf/, '会话投影入口在位（域摘要卡计数复用同源）');
  assert.match(TASKS_SRC, /domainSummaryCardsHtml/, '#431：workflow/会话域摘要卡在位');
  assert.ok(!/separated|sessionGroup/.test(TASKS_SRC), '零自造词形');
});

/* ---------- ② run 行一等公民：主标题=run 任务名（#339 title） ---------- */

test('#356 runTitleOf：#339 title 优先；记账词形/缺席回退 workflow@#run', () => {
  assert.equal(
    runTitleOf({ title: '#356 bug(tasks): 任务中心语义混算', name: 'run29651', scope: 'gh-issue-trigger', run: 29651 }),
    '#356 bug(tasks): 任务中心语义混算',
  );
  assert.equal(runTitleOf({ name: 'run29650', scope: 'gh-issue-trigger', run: 29650 }), 'gh-issue-trigger@#29650');
  assert.equal(runTitleOf({ name: 'x', scope: 'wf', run: 1 }), 'wf@#1');
  assert.equal(runTitleOf({ name: 'plain-task', scope: 'global' }), '', '非 run 行=零接管（taskTitle 主路径不变）');
});

test('#356 taskRow：run 源行主标题=run 任务名；机械词形 `run<N> · <wf>` 退役', () => {
  const named = taskRow({ source: 'run', scope: 'gh-issue-trigger', name: 'run29651', run: 29651,
    title: '#356 bug(tasks): 任务中心语义混算', phase: 'running', spec: {} });
  assert.match(named, /#356 bug\(tasks\): 任务中心语义混算/, '#339 title 上屏');
  assert.ok(!named.includes('run29651 · gh-issue-trigger'), '机械记账词形退役');
  const fallback = taskRow({ source: 'run', scope: 'gh-issue-trigger', name: 'run29650', run: 29650,
    title: 'run29650 · gh-issue-trigger', phase: 'running', spec: {} });
  assert.match(fallback, /gh-issue-trigger@#29650/, '记账词形视同无名——回退 workflow@#run');
  // Task 对象行零翻转：taskTitle 主路径仍 name/title
  const task = taskRow({ scope: 'g', name: 't1', spec: { title: '概念整改' }, status: { phase: 'running' } });
  assert.match(task, /概念整改/);
});

/* ---------- ③ dist 换版自愈：boot/chunk 404 → 自动强刷一次 ---------- */

test('#356 boot 启动器自愈：fail() 强刷一次取新 index，sessionStorage 哨兵防循环', () => {
  assert.match(ESBUILD_SRC, /__ccBootHardReload/, 'boot 哨兵键在位');
  assert.match(ESBUILD_SRC, /sessionStorage\.setItem\(k/, '刷新前落哨兵');
  assert.match(ESBUILD_SRC, /sessionStorage\.removeItem\(k\)/, '二次失败清哨兵落错误盒');
  assert.match(ESBUILD_SRC, /location\.reload\(\)/, '自动强刷在位');
});

test('#356 屏 chunk 加载 404 自愈：懒加载失败强刷一次，仍失败落手动重试面板', () => {
  assert.match(MAIN_SRC, /__ccChunkHardReload/, 'chunk 哨兵键在位');
  assert.match(MAIN_SRC, /location\.reload\(\)/, '懒加载失败强刷在位');
  assert.match(MAIN_SRC, /重试本屏|data-retry-screen/, '手动重试面板保留（真坏=显式词形）');
});
