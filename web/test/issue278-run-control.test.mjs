/* issue278-run-control.test.mjs —— #278 run 视图人工介入控制验收（#326 P0 重构后口径）：
 *  1. runRescueActionsOf：急救刀（skip/respawn）只在卡死/超时挂起态展开；常规等待态/审批闸/
 *     在途/终态=空集；
 *  2. manualControlCardHtml：常规等待态=一行「此刻发生了什么/你需不需要动手」说明，无急救按钮；
 *     卡死态=急救按钮 + 计划项/入参结构化表单（key/title/involved 分字段）+ run 号锚在位；
 *  3. fanout 零子记录才给 respawn（子流程在册不出重派——不重复执行）；
 *  4. 提交前 diff 预览：planItemPreviewWords / planItemPreviewHtml / nodeParamsPreviewWords；
 *  5. run-trace 介入点词表收录 manual-resume / manual-respawn / manual-plan-edit。
 */
import test from 'node:test';
import assert from 'node:assert/strict';
import {
  manualControlCardHtml,
  planItemFromForm, planItemPreviewWords, planItemPreviewHtml, nodeParamsPreviewWords,
} from '../src/screens/run-control.js';
import { waitSummaryOf, isRunStuck, runRescueActionsOf } from '../src/screens/run-status.js';
import { runInterventionsOf } from '../src/screens/run-trace.js';

const waitingService = { run: 26916, status: 'suspended', phase: 'Executing', suspendWhy: 'service' }; // 常规等待态（无悬挂投影）
const stuckService = { ...waitingService, suspendedFor: '2h13m' };

test('变更计划管理的阶段仅由计划恢复，不展示跳过或重派入口', () => {
  for (const binding of [{ planManaged: true }, { runRequest: { stage: 'bootstrap' } }]) {
    const run = { ...stuckService, involved: 'ChangePlan/example/change-a', ...binding };
    assert.match(manualControlCardHtml(run), /#\/concepts\?tab=plans&amp;system=example/);
    assert.deepEqual(runRescueActionsOf(run), []);
    assert.doesNotMatch(manualControlCardHtml(run), /data-run-manual|data-np-save|data-plan-save/);
  }
  assert.deepEqual(runRescueActionsOf({ ...stuckService, runRequest: { intent: 'review' } }), ['skip', 'respawn']);
});

test('#278/#326 常规等待态不出急救刀（卡死/超时才展开）', () => {
  assert.deepEqual(runRescueActionsOf(waitingService), []);
  assert.equal(isRunStuck(waitingService), false);
  assert.deepEqual(runRescueActionsOf(stuckService), ['skip', 'respawn']);
  assert.equal(isRunStuck(stuckService), true);
});

test('#326 会话已死/悬挂关注=卡死态', () => {
  assert.equal(isRunStuck({ ...waitingService, sessionDead: true }), true);
  assert.equal(isRunStuck({ ...waitingService, sessionState: 'disposed' }), true);
  assert.equal(isRunStuck({ ...waitingService, attentionReasons: ['悬挂 65m0s'] }), true);
  assert.equal(isRunStuck({ ...waitingService, suspendedFor: '31m' }), false);
});

test('#326 审批闸挂起/在途/终态/未知挂起原因=空集（不装卡）', () => {
  assert.deepEqual(runRescueActionsOf({ status: 'suspended', phase: 'AwaitingApproval', suspendWhy: '' }), []);
  assert.deepEqual(runRescueActionsOf({ status: 'running', phase: 'Executing', suspendWhy: 'service' }), []);
  assert.deepEqual(runRescueActionsOf({ status: 'converged', phase: 'Reporting', suspendWhy: 'service' }), []);
  assert.deepEqual(runRescueActionsOf({ status: 'suspended', phase: 'Executing', suspendWhy: 'self-approve' }), []);
});

test('#326 fanout 零子记录才给 respawn（子流程在册不出重派——不重复执行）', () => {
  const zero = { status: 'suspended', phase: 'Executing', suspendWhy: 'fanout', subRuns: [], suspendedFor: '3h' };
  assert.deepEqual(runRescueActionsOf(zero), ['skip', 'respawn']);
  assert.match(manualControlCardHtml(zero), /重新派发子任务/);
  const hasKids = { ...zero, subRuns: [{ run: 2 }] };
  assert.deepEqual(runRescueActionsOf(hasKids), ['skip']);
  assert.doesNotMatch(manualControlCardHtml(hasKids), /重新派发子任务/);
});

test('#326 常规等待态控制卡=一行说明（此刻发生了什么/无需操作），零急救按钮零 JSON textarea', () => {
  const html = manualControlCardHtml(waitingService);
  assert.ok(html.includes('data-run-wait-summary'), '等待说明行在位');
  assert.ok(html.includes('无需操作'), '人话说明：无需操作');
  assert.ok(html.includes('此刻发生了什么'), '卡头=此刻发生了什么');
  assert.ok(!html.includes('data-run-manual'), '常规等待态不出急救按钮');
  assert.ok(!html.includes('data-plan-item'), '裸 JSON textarea 退役');
  assert.ok(html.includes('data-run-control-run'));
  assert.ok(html.includes('26916'));
});

test('#326 卡死态控制卡=急救按钮+结构化表单（key/title/involved 分字段）', () => {
  const html = manualControlCardHtml(stuckService);
  assert.ok(html.includes('data-run-manual="skip"'));
  assert.ok(html.includes('data-run-manual="respawn"'));
  assert.ok(html.includes('data-plan-key'));
  assert.ok(html.includes('data-plan-title'), '标题分字段（schema 结构化）');
  assert.ok(html.includes('data-plan-involved'), '涉及对象分字段');
  assert.ok(html.includes('data-plan-save'));
  assert.ok(html.includes('data-np-phase'));
  assert.ok(html.includes('data-np-params'));
  assert.ok(html.includes('data-np-save'));
  assert.ok(html.includes('变更预览'), '提交前 diff 预览提示在位');
  assert.ok(html.includes('data-run-control-run'));
  assert.ok(html.includes('26916'));
});

test('#326 非挂起 run 不渲染控制卡（空串不装卡）', () => {
  assert.equal(manualControlCardHtml({ status: 'running', phase: 'Executing' }), '');
  assert.equal(manualControlCardHtml({ status: 'suspended', phase: 'AwaitingApproval' }), '');
});

test('#326 等待态说明：service=等待回执无需操作；approval=需要动手', () => {
  const s = waitSummaryOf(waitingService);
  assert.equal(s.needAction, false);
  assert.ok(s.text.includes('无需操作'));
  const a = waitSummaryOf({ status: 'suspended', phase: 'AwaitingApproval', suspendWhy: '' });
  assert.equal(a.needAction, true);
  assert.ok(a.text.includes('需要你动手'));
});

test('#326 diff 预览：计划项分字段收集+预览词+空差异不装确认', () => {
  const fakeRoot = {
    querySelector: (s) => {
      const vals = { '[data-plan-key]': { value: '12' }, '[data-plan-title]': { value: '修审批页' }, '[data-plan-involved]': { value: 'Repository/org/repo#12' } };
      return vals[s] || null;
    },
  };
  const { key, item } = planItemFromForm(fakeRoot);
  assert.equal(key, '12');
  assert.deepEqual(item, { key: '12', title: '修审批页', involved: 'Repository/org/repo#12' });
  const rows = planItemPreviewWords({ key: '12', title: '旧标题', involved: '' }, item);
  assert.ok(rows.some((r) => r.includes('标题')), 'diff 逐字段');
  assert.ok(rows.some((r) => r.includes('涉及对象')));
  assert.equal(planItemPreviewWords({ key: '12', title: '修审批页', involved: 'Repository/org/repo#12' }, item), null, '无差异=不装确认');
  const html = planItemPreviewHtml(rows);
  assert.ok(html.includes('data-plan-preview'));
});

test('#326 diff 预览：节点入参（阶段必填+人话行）', () => {
  const ok = nodeParamsPreviewWords('Executing', { briefNote: '补充说明' });
  assert.equal(ok.error, '');
  assert.ok(ok.rows.some((r) => r.includes('Executing')));
  assert.ok(ok.rows.some((r) => r.includes('人工补充说明')));
  const bad = nodeParamsPreviewWords('', {});
  assert.ok(bad.error, '阶段名未填=显式报错');
});

test('#278 run-trace 介入点词表收录 manual-* 三词（history 回填+显式介入点元数据）', () => {
  const run = {
    run: 1, status: 'running', phase: 'Executing',
    history: [
      { from: 'Executing', to: 'Executing', on: 'manual-resume', at: '2026-12-06T10:00:00Z', actor: 'console-operator:alice', note: '跳过等待' },
      { from: 'Executing', to: 'Executing', on: 'manual-plan-edit', at: '2026-12-06T09:59:00Z', actor: 'console-operator:bob', note: '入参 A → B' },
    ],
    interventions: [
      { id: 'iv-1', kind: 'manual-respawn', at: '2026-12-06T10:01:00Z', actor: 'console-operator:alice', decision: '手动重派节点', content: '重派 developer-system' },
    ],
  };
  const ivs = runInterventionsOf(run, null, null);
  const kinds = ivs.map((x) => x.kind);
  assert.ok(kinds.includes('manual-resume'));
  assert.ok(kinds.includes('manual-plan-edit'));
  assert.ok(kinds.includes('manual-respawn'));
  const resumed = ivs.find((x) => x.kind === 'manual-resume');
  assert.equal(resumed.actor, 'console-operator:alice');
});
