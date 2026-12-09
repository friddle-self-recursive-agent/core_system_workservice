/* issue146-approval-loop.test.mjs —— #146 三脱节验收（前端可判定面）：
 * ① 生产判决误隔离=结构化判据（w5appr_probe_isolation 已锁，此处补 run 卡同拍）；
 * ② 已批后 run 卡不再显示「待审批/批准继续」——ApprovalGranted 在账即出队（新→旧最新判定优先）；
 * ③ run 视图 doc-apply/report 产物锚经在册校验可点回（w5run_node_click 已锁，此处补源码接线）；
 * ④ 引擎闭环（ApprovalGranted→扇出父 run 续行）为既有真实投影，源码锚防回退。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { runGrantedInLedger, pendingItems } from '../src/screens/approvals.js';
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

test('#146 已批判定：定向 run 号命中 ApprovalGranted=true；别号/最新重挂/终态同拍不误判', () => {
  assert.equal(runGrantedInLedger(storeOf([granted]), run), true);
  assert.equal(runGrantedInLedger(storeOf([{ ...granted, run: 999 }]), run), false, '别号事件不冒充本 run');
  assert.equal(runGrantedInLedger(storeOf([needed, granted]), run), false, 'events 新→旧：重挂 ApprovalNeeded 覆盖旧 Granted');
  assert.equal(runGrantedInLedger(storeOf([{ ...granted, run: null, involved: 'Workflow/global/gh-issue-trigger' }]), run), true,
    '缺 run 号的老事件=同锚唯一在册时保守命中');
});

test('#146 审批待审清单：已批 run 同拍出队；未批仍在账', () => {
  const grantedItems = pendingItems({ store: storeOf([granted]) });
  assert.equal(grantedItems.filter((x) => x.kind === 'run').length, 0, '已批不再挂待审批');
  const pending = pendingItems({ store: storeOf([]) });
  assert.equal(pending.filter((x) => x.kind === 'run').length, 1);
});

test('#146 run 屏源码锚：已批=canGate 关闭 + 显式等待续跑词形（不再显示批准/驳回/去审批）', () => {
  const src = read('screens/workflows.js');
  assert.match(src, /runGrantedInLedger\(ctx\.store, run\)/, 'run 卡读审批账');
  assert.match(src, /canGate = isApprovalGate\(run\) && !grantedInLedger/, '已批关闭批闸动作');
  assert.match(src, /已批准（ApprovalGranted 在账）——等待引擎续跑/, '已批状态显式上屏');
  assert.match(src, /已批准（ApprovalGranted 在账）——不再显示待审批动作，等待引擎续跑。/, '当前相位卡不再冒充待审');
  assert.match(src, /const canGate = isApprovalGate\(run\) && !grantedInLedger|canGate = isApprovalGate\(run\) && !grantedInLedger/);
});

test('#146 引擎闭环源码锚：ApprovalGranted 定向扇出父 run 驱动子链续行（幂等）', () => {
  const src = read('../../internal/workflow/run_signal.go');
  assert.match(src, /case "resume"/);
  assert.match(src, /run\.SuspendWhy == SuspendFanout/);
  assert.match(src, /resumeFanoutApprovalsLocked\(run\)/);
  const t = read('../../internal/workflow/approval_fanout_resume_test.go');
  assert.match(t, /TestApprovalGrantedResumesFanoutChildren/);
  assert.match(t, /重复批准应零动作（幂等）/);
});
