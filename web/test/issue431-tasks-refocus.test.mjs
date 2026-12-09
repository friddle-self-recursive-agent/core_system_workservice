/* issue431-tasks-refocus.test.mjs —— #431 任务中心内容重整断言。
 *
 * 用户实证（#431）：#/tasks 页此前混进 workflow job 列表与对话 session 列表——
 * 页签语义漂移。#389 裁决原意：任务中心=任务与需求提案集中处理。
 * 本测试锁定重整后口径：
 *   ① 会话列表与 session 栏目零出现（sessionSecHtml/data-task-sess 退役）；
 *   ② workflow job 列表不进主体（域摘要卡=计数+跳转，不渲染 run 行列表）；
 *   ③ 主体=任务分组 + 提案维度（store.proposals 同源）+ 审批待办维度（store.inbox 同源）；
 *   ④ 域摘要卡链接到 #/workflows 与 #/chatlist。
 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import {
  taskDimCardHtml, proposalRow, approvalTodoRow, domainSummaryCardsHtml,
} from '../src/screens/tasks.js';

const TASKS_SRC = readFileSync(new URL('../src/screens/tasks.js', import.meta.url), 'utf8');

test('#431 会话列表栏目退役：sessionSecHtml/data-task-sess 词形零出现', () => {
  assert.ok(!/sessionSecHtml/.test(TASKS_SRC), '会话栏目装配函数已删');
  assert.ok(!/data-task-sess/.test(TASKS_SRC), '会话注水槽位已删');
  assert.ok(!/hydrateSessionSec/.test(TASKS_SRC), '会话异步注水函数已删');
});

test('#431 任务中心主体=任务/提案/审批待办三维度（装配点断言）', () => {
  assert.match(TASKS_SRC, /groupTasks\(tasks\)/, '任务分组维度在位');
  assert.match(TASKS_SRC, /store\.proposals\(\)/, '提案维度=「常用→提案」同源 store.proposals()');
  assert.match(TASKS_SRC, /store\.inbox\(\)/, '审批待办维度=「Agent 辅助」收件箱同源 store.inbox()');
  assert.match(TASKS_SRC, /domainSummaryCardsHtml\(ctx\)/, 'workflow/会话域摘要卡在位');
});

test('#431 域摘要卡=计数+跳转链接，不渲染 workflow job/session 列表主体', () => {
  const html = domainSummaryCardsHtml({
    store: {
      runs: () => [{ status: 'running' }, { status: 'done' }, { status: 'running' }],
      sessions: () => [{ sessionId: 's1' }, { sessionId: 's2' }],
    },
  });
  assert.match(html, /流程运行/, 'workflow 域摘要卡在位');
  assert.match(html, /data-go="workflows"/, 'workflow 域页链接在位');
  assert.match(html, /进行中 2 · 共 3 次运行/, 'running 计数如实投影');
  assert.match(html, /data-go="chatlist"/, '会话域页链接在位');
  assert.ok(!html.includes('session/s1'), '会话深链列表不进任务中心（只给域页入口）');
  assert.ok(!html.includes('wf/'), 'workflow run 深链列表不进任务中心');
});

test('#431 taskDimCardHtml：空态=显式词形；计数 chip 如实', () => {
  const withRows = taskDimCardHtml({ label: '提案', count: 2, rows: '<div>x</div>' });
  assert.match(withRows, /2 项/);
  const empty = taskDimCardHtml({ label: '审批待办', count: 0, empty: '零待办' });
  assert.match(empty, /零待办/);
});

test('#431 proposalRow：与提案页同源词形（标题+状态 chip+prop/:name 深链）', () => {
  const html = proposalRow({ name: 'prop-a', title: '改并发配置', status: 'submitted', summary: '把 maxConcurrent 调小' });
  assert.match(html, /改并发配置/);
  assert.match(html, /submitted/);
  assert.match(html, /#\/prop\/prop-a/, '行主区=提案详情真链接');
  assert.match(html, /把 maxConcurrent 调小/, '摘要行在位');
  const noName = proposalRow({ title: '无名提案' });
  assert.match(noName, /#\/proposals/, 'name 缺席=落提案清单页（不编造深链）');
});

test('#431 approvalTodoRow：收件箱行深链回审批操作面；无链接=纯文本不冒充', () => {
  const linked = approvalTodoRow({ class: 'ApprovalNeeded', digest: 'run 123 挂审批', link: 'approval/abc' });
  assert.match(linked, /run 123 挂审批/);
  assert.match(linked, /#\/approval\/abc/);
  assert.match(linked, /ApprovalNeeded/);
  const plain = approvalTodoRow({ digest: '失效待办' });
  assert.match(plain, /失效待办/);
  assert.ok(!plain.includes('href'), '无 link=不可点（不冒充链接）');
});
