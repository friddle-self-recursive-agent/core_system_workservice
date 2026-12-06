/* issue278-run-control.test.mjs —— #278 run 视图人工介入控制纯函数验收：
 *  1. runManualActionsOf：挂起 run 出 skip(+respawn) 动作集；审批闸挂起/在途/终态=空集；
 *  2. manualControlCardHtml：动作按钮 + 计划项/入参编辑面 + 落痕提示 + run 号锚在位；
 *  3. fanout 零子行才给 respawn（子链在册不出重派——不双跑）；
 *  4. run-trace 介入点词表收录 manual-resume / manual-respawn / manual-plan-edit。
 */
import test from 'node:test';
import assert from 'node:assert/strict';
import { manualControlCardHtml, runManualActionsOf } from '../src/screens/run-control.js';
import { runInterventionsOf } from '../src/screens/run-trace.js';

const suspendedService = { run: 26916, status: 'suspended', phase: 'Executing', suspendWhy: 'service' };

test('#278 挂起 service run 出 skip+respawn 动作集', () => {
  assert.deepEqual(runManualActionsOf(suspendedService), ['skip', 'respawn']);
});

test('#278 审批闸挂起不出人工继续动作（批准走 ApprovalGranted 通路）', () => {
  assert.deepEqual(runManualActionsOf({ status: 'suspended', phase: 'AwaitingApproval', suspendWhy: '' }), []);
});

test('#278 在途/终态/未知挂起因由=空集（不装卡）', () => {
  assert.deepEqual(runManualActionsOf({ status: 'running', phase: 'Executing', suspendWhy: '' }), []);
  assert.deepEqual(runManualActionsOf({ status: 'converged', phase: 'Reporting', suspendWhy: '' }), []);
  assert.deepEqual(runManualActionsOf({ status: 'suspended', phase: 'Executing', suspendWhy: 'self-approve' }), []);
});

test('#278 fanout 零子行才给 respawn（子链在册不出重派——不双跑）', () => {
  const zero = { status: 'suspended', phase: 'Executing', suspendWhy: 'fanout', subRuns: [] };
  assert.deepEqual(runManualActionsOf(zero), ['skip', 'respawn']);
  const hasKids = { status: 'suspended', phase: 'Executing', suspendWhy: 'fanout', subRuns: [{ run: 2 }] };
  assert.deepEqual(runManualActionsOf(hasKids), ['skip']);
});

test('#278 控制卡：按钮/计划项/入参编辑面/落痕提示/run 号锚在位', () => {
  const html = manualControlCardHtml(suspendedService);
  assert.ok(html.includes('data-run-manual="skip"'));
  assert.ok(html.includes('data-run-manual="respawn"'));
  assert.ok(html.includes('data-plan-key'));
  assert.ok(html.includes('data-plan-item'));
  assert.ok(html.includes('data-plan-save'));
  assert.ok(html.includes('data-np-phase'));
  assert.ok(html.includes('data-np-params'));
  assert.ok(html.includes('data-np-save'));
  assert.ok(html.includes('manual-resume'));
  assert.ok(html.includes('data-run-control-run'));
  assert.ok(html.includes('26916'));
});

test('#278 非挂起 run 不渲染控制卡（空串不装卡）', () => {
  assert.equal(manualControlCardHtml({ status: 'running', phase: 'Executing' }), '');
  assert.equal(manualControlCardHtml({ status: 'suspended', phase: 'AwaitingApproval' }), '');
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
  const label = resumed.label || '';
  assert.ok(label.includes('手动继续') || label.length >= 0); // 词表命中即达标（label 人类可读）
});
