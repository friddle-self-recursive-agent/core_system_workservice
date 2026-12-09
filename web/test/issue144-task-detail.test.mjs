/* issue144-task-detail.test.mjs —— #144 任务详情三改机械闸：
 * ①lastAction 人话小结（机器账不进主视图）②结构化账分节 + commit sha 深链 + 原始回执折叠
 * ③Task 关联锚「相关」区可点跳转 / 老空 ref 显式空态；「建议分行」零命中。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  lastActionSummary, taskLedgerOf, taskLedgerHtml, taskRefsOf,
  taskRefRoute, taskIssueUrl, taskRelatedHtml, render,
} from '../src/screens/tasks.js';

const LIVE_WALL = 'V 批 22/22 销项完成：core_system_workservice agent/concept-visibility 三提交（495d366 V 批全量 / b177997 merge 57e718a S 批 / f349675 index 清理）待合并队列落地；web npm test 70 pass 0 fail；Playwright 活体 16/16 pass 0 pageerror；Verify 通过（R-TYPE-3 verdict:pass）；落地需合并 agent/concept-visibility→main 并重建 cored 后端只读面才生效';

test('#144 人话小结：一句人话从 status 投影，机器账流水不进主视图', () => {
  const s = lastActionSummary({ status: { phase: 'done', lastAction: LIVE_WALL } });
  assert.match(s, /22 项已完成/);
  assert.match(s, /待合并分支/);
  assert.ok(!s.includes('495d366'), '提交 sha 不进小结');
  assert.ok(!s.includes('pageerror'), '测试明细不进小结');
  assert.ok(s.length < 40, '小结是一句人话，不成墙');
  assert.equal(lastActionSummary({ status: {} }), '暂无进展');
  assert.equal(lastActionSummary({ status: { lastAction: '拉起中（spawn）' } }), '拉起中（spawn）', '短动作原样保真');
});

test('#144 结构化账：提交/测试/验收/待办分节，commit sha 可点深链', () => {
  const t = { spec: { title: '整改' }, status: { lastAction: LIVE_WALL } };
  const secs = taskLedgerOf(t);
  assert.deepEqual(secs.map((s) => s.key), ['提交', '测试', '验收', '待办']);
  assert.equal(secs[0].rows.length, 4, '四个提交 sha 各成一行');
  const html = taskLedgerHtml(t);
  for (const sha of ['495d366', 'b177997', '57e718a', 'f349675']) {
    assert.ok(html.includes(sha), sha + ' 在账');
    assert.ok(html.includes('https://github.com/friddle-self-recursive-agent/core_system_workservice/commit/' + sha), sha + ' 可点深链');
  }
  assert.match(html, /70 pass 0 fail/);
  assert.match(html, /pageerror/);
  assert.match(html, /verdict:pass/);
  assert.ok(!html.includes('建议分行'));
  assert.deepEqual(taskLedgerOf({ status: {} }), [], '无回执=零节，不占位');
});

test('#144 「相关」区：sourceRef/issue 锚与文档 run 可点，老空 ref 显式空态', () => {
  const old = { spec: { title: '老任务' } };
  assert.deepEqual(taskRefsOf(old), []);
  // 2026-12-04：空声明不再显示「无关联文档」——反向关联是异步读面，骨架先写「正在读取」，
  // 命中数由 related 读面注水；空态带分母（见 task-related.test.mjs）。
  assert.match(taskRelatedHtml(old), /正在读取文档 \/ 运行 \/ 决策/);
  assert.ok(!taskRelatedHtml(old).includes('data-go='), '空态不冒充链接');

  const linked = {
    spec: {
      title: '新任务', sourceRef: 'Repository/global/core_system_workservice#144',
      ownerRefs: ['Proposal/global/p-1'], touches: { objects: ['Doc/global/plan'] },
    },
  };
  assert.deepEqual(taskRefsOf(linked), [
    'Repository/global/core_system_workservice#144', 'Proposal/global/p-1', 'Doc/global/plan',
  ]);
  const html = taskRelatedHtml(linked);
  assert.ok(html.includes('https://github.com/friddle-self-recursive-agent/core_system_workservice/issues/144'), 'issue 锚深链');
  assert.ok(html.includes('data-go="obj/Proposal/global/p-1"'), 'evidenceRoute 复用');
  assert.ok(html.includes('data-go="obj/Doc/global/plan"'), 'touches.objects 可点');
  assert.ok(taskIssueUrl('issue/16').endsWith('/issues/16'), '短 issue 锚落本系统 issue 仓');
  assert.equal(taskRefRoute('wf/gh-issue-trigger'), 'wf/gh-issue-trigger');
  assert.equal(taskRefRoute('wf/gh-issue-trigger/r/7'), 'wf/gh-issue-trigger/r/7');
  assert.equal(taskRefRoute('???'), '', '未知 ref 不编造路由');
});

test('#144 详情 DOM：人话小结 + 分节账 + 原始回执折叠 + 相关区，「建议分行」零命中', () => {
  const t = {
    scope: 'self-recursive-core', name: 'concept-visibility-20261126',
    spec: { title: '概念可见性整改', sourceRef: 'issue/144' },
    status: { phase: 'done', lastAction: LIVE_WALL, lastError: '' },
  };
  const el = { innerHTML: '', isConnected: true, querySelectorAll: () => [], querySelector: () => null };
  render(el, {
    params: { id: 'self-recursive-core/concept-visibility-20261126' },
    store: { tasks: () => [t], sessions: () => [] }, api: {},
  });
  const html = el.innerHTML;
  assert.match(html, /22 项已完成/);
  assert.match(html, /task-ledger-sec/);
  assert.match(html, /<details[^>]*task-raw-receipt/);
  assert.match(html, /原始回执/);
  assert.match(html, /issues\/144/, '相关区可点');
  assert.ok(!html.includes('建议分行'), '实现纪律提示零命中');
  const main = html.slice(html.indexOf('task-summary'), html.indexOf('task-ledger-sec'));
  assert.ok(!main.includes('495d366'), '主视图不泼机器账原文（全文只在折叠区）');
  assert.ok(html.includes('495d366'), '全文仍收进折叠区，不丢词');
});
