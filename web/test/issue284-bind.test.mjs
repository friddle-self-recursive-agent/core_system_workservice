/* issue284-bind.test.mjs —— issue #284 bind 项裁决入口：
 * ① isBindItem 判定词形（needs-friddle/judge: bind/@friddle——ParseRulePlanJSON 落稿词形）；
 * ② bindItemsOf：WorkflowPlan plan-run<N> 最新一份出 bind 卡，旧世代不翻账，已裁决出队；
 * ③ bind 判决卡渲染批准下发/驳回按钮，且携带 issue 锚；
 * ④ dedupKey 词形=console-bind-decision:<plan>:<key>:<decision>（事件账留痕同源）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  isBindItem, bindItemsOf, bindDecisionDedupKey, ignored,
} from '../src/screens/approvals-model.js';
import { itemHtml, sessionWriteCap } from '../src/screens/approvals.js';

const planYaml = (n, items) => 'apiVersion: core/v1\nkind: WorkflowPlan\nmetadata:\n  name: plan-run' + n + '\n  scope: global\nspec:\n  workflow: gh-issue-trigger\n  run: ' + n + '\n  decision: ignore\n  summary: x\n  items:\n' + items.map((it) => '    - ' + JSON.stringify(it) + '\n').join('');

test('isBindItem 判定词形（defer ∧ needs-friddle/judge: bind）', () => {
  assert.equal(isBindItem({ action: 'defer', reason: 'needs-friddle + @friddle 人工裁决（自动化面不动作）；judge: bind | 依据: 基础架构' }), true);
  assert.equal(isBindItem({ action: 'defer', reason: '已有修复链在跑' }), false);
  assert.equal(isBindItem({ action: 'fix', reason: 'needs-friddle' }), false);
});

test('bindItemsOf：最新一份 plan 出 bind 卡；旧世代不翻账；已裁决出队', () => {
  const bind = { key: '269', title: '镜像源基础架构', action: 'defer', reason: 'needs-friddle + @friddle 人工裁决；judge: bind | 依据: 基础架构', involved: 'Repository/global/core_system_workservice#269' };
  const plain = { key: '270', title: '普通 defer', action: 'defer', reason: '与上同根因' };
  const objects = [
    { kind: 'WorkflowPlan', scope: 'global', name: 'plan-run26578', content: planYaml(26578, [bind, plain]) },
    { kind: 'WorkflowPlan', scope: 'global', name: 'plan-run26597', content: planYaml(26597, [bind, plain]) },
  ];
  const items = bindItemsOf(objects, [], ignored);
  assert.equal(items.length, 1, '只出最新一份计划的 bind 项');
  assert.equal(items[0].bind.plan, 'plan-run26597');
  assert.equal(items[0].bind.run, 26597);
  assert.equal(items[0].bind.issue, '269');
  // 已裁决（事件账 dedupKey 在账）=出队，不再重复挂卡。
  const evs = [{ dedupKey: bindDecisionDedupKey('plan-run26597', '269', 'approve') }];
  assert.equal(bindItemsOf(objects, evs, ignored).length, 0);
});

test('bind 判决卡渲染批准下发/驳回按钮（携带 issue 号锚）', () => {
  sessionWriteCap.state = 'ok';
  const it = { kind: 'bind', key: 'bind|plan-run26597|269', bind: { plan: 'plan-run26597', run: 26597, issue: '269', title: '镜像源', reason: 'needs-friddle', involved: 'Repository/global/x#269', anchor: 'Workflow/global/gh-issue-trigger' } };
  const html = itemHtml({ store: { drafts: () => [], runs: () => [], proposals: () => [], events: () => [] } }, it, 0, false, true);
  assert.match(html, /data-ap-bind-decision="approve"/);
  assert.match(html, /批准下发/);
  assert.match(html, /needs-friddle/);
  // 只读会话：假按钮同样不出（#283 同口径）。
  sessionWriteCap.state = 'readonly';
  const ro = itemHtml({ store: { drafts: () => [], runs: () => [], proposals: () => [], events: () => [] } }, it, 0, false, true);
  assert.doesNotMatch(ro, /data-ap-bind/);
  assert.match(ro, /只读会话无批准权/);
  sessionWriteCap.state = 'unknown';
});

test('dedupKey 词形稳定（事件账留痕与发布同源）', () => {
  assert.equal(bindDecisionDedupKey('plan-run26597', '269', 'approve'), 'console-bind-decision:plan-run26597:269:approve');
});
