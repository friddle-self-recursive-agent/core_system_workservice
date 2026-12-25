/* issue146-approval-loop.test.mjs —— #146 三脱节验收（前端可判定面）：
 * ① 生产判决误隔离=结构化判据（w5appr_probe_isolation 已锁，此处补 run 卡同轮）；
 * ② 已批后 run 卡不再显示「待审批/批准继续」——ApprovalGranted 在账即出队（新→旧最新判定优先）；
 * ③ run 视图 doc-apply/report 产物锚经在册校验可点回（w5run_node_click 已锁，此处补源码接线）；
 * ④ 引擎闭环（ApprovalGranted→派发父 run 续行）为既有真实投影，源码锚防回退。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { runGrantedInLedger, pendingItems } from '../src/screens/approvals.js';
import { btn } from '../src/ui/kit.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const read = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');

const run = { run: 412, workflow: 'gh-issue-trigger', owner: 'global', status: 'suspended', phase: 'AwaitingApproval' };
const granted = { type: 'ApprovalGranted', run: 412, involved: 'Workflow/global/gh-issue-trigger' };
const needed = { type: 'ApprovalNeeded', run: 412, involved: 'Workflow/global/gh-issue-trigger' };

function storeOf(events, runs = [run]) {
  return {
    events: () => events, runs: () => runs, drafts: () => [], proposals: () => [],
    inbox: () => null,
  };
}

test('#146 已批判定：定向 run 号命中 ApprovalGranted=true；别号/最新重挂/终态同轮不误判', () => {
  assert.equal(runGrantedInLedger(storeOf([granted]), run), true);
  assert.equal(runGrantedInLedger(storeOf([{ ...granted, run: 999 }]), run), false, '别号事件');
  assert.equal(runGrantedInLedger(storeOf([needed, granted]), run), false, 'events 新→旧：重挂 ApprovalNeeded 覆盖旧 Granted');
  assert.equal(runGrantedInLedger(storeOf([{ ...granted, run: null, involved: 'Workflow/global/gh-issue-trigger' }]), run), true,
    '缺 run 号的老事件=同锚唯一在册时保守命中');
});

test('#146 审批待审清单：已批 run 同轮出队；未批仍在账', () => {
  const grantedItems = pendingItems({ store: storeOf([granted]) });
  assert.equal(grantedItems.filter((x) => x.kind === 'run').length, 0, '已批不再挂待审批');
  const pending = pendingItems({ store: storeOf([]) });
  assert.equal(pending.filter((x) => x.kind === 'run').length, 1);
});


test('#146 已批准时运行详情显示等待续行并隐藏审批动作', () => {
  const src = read('screens/workflows.js');
  const body = src.slice(src.indexOf('  function approvalActions()'), src.indexOf('  function paint()'));
  const approvalActions = (granted) => new Function('run', 'ctx', 'runNo', 'tr', 'esc', 'btn', 'isApprovalGate', 'runGrantedInLedger',
    body + '\nreturn approvalActions();')(run, { store: {} }, run.run, (x) => x, (x) => x, btn, () => true, () => granted);
  const granted = approvalActions(true);
  assert.match(granted, /已批准，等待引擎继续执行/);
  assert.doesNotMatch(granted, /data-gate-act/);
  assert.match(approvalActions(false), /data-gate-act="grant"/);
  assert.match(approvalActions(false), /href="#\/approvals\/\d+" class="btn btn-secondary sm"/);
});


test('#146 引擎闭环源码锚：ApprovalGranted 定向派发父 run 驱动子流程续行（幂等）', () => {
  const src = read('../../internal/workflow/run_signal.go');
  assert.match(src, /case "resume"/);
  assert.match(src, /run\.SuspendWhy == SuspendFanout/);
  assert.match(src, /resumeFanoutApprovalsLocked\(run\)/);
  const t = read('../../internal/workflow/approval_fanout_resume_test.go');
  assert.match(t, /TestApprovalGrantedResumesFanoutChildren/);
  assert.match(t, /重复批准应零动作（幂等）/);
});
