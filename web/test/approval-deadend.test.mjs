/* approval-deadend.test.mjs —— #57 审批死路双案回归：
 * 案 A fromDraft 草稿缺席→现势直写降级（flip spec.status+rv+console:approve/reject）；
 * 案 B run 终态挂起卡/归档行 join 现势出队（不再挂待批）；
 * 判定同错超 2 次转 NeedsHuman 上报（不静默 toast）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  pendingItems, isTerminalRunStatus, runTerminalIn, eventRunTerminal,
  flipProposalStatus, applyDecisionDirect, noteDecisionDeadEnd, clearDecisionDeadEnd,
} from '../src/screens/approvals.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const PROPOSAL_YAML = `apiVersion: core/v1
kind: Proposal
metadata: {name: p, scope: global}
spec:
  title: 提案 p
  status: submitted
`;

test('isTerminalRunStatus：终态闭合集，挂起/运行状态不冒充终态', () => {
  for (const st of ['converged', 'failed', 'done', 'canceled', 'ok', 'success']) {
    assert.equal(isTerminalRunStatus(st), true, st + ' 属终态');
  }
  for (const st of ['suspended', 'running', 'AwaitingApproval', '', undefined]) {
    assert.equal(isTerminalRunStatus(st), false, String(st) + ' 非终态');
  }
});

test('runTerminalIn：自身终态即命中；快照滞后时按 workflow/run# join 现势记录', () => {
  const store = { runs: () => [
    { workflow: 'wf-live', run: 7, status: 'suspended', phase: 'AwaitingApproval' },
    { workflow: 'wf-dead', run: 197, status: 'failed', phase: 'Analyzing' },
  ] };
  assert.equal(runTerminalIn(store, { workflow: 'wf-dead', run: 197, status: 'suspended' }), true, '滞后快照 join 现势 failed');
  assert.equal(runTerminalIn(store, { workflow: 'wf-dead', run: 197, status: 'failed' }), true, '自身终态直判');
  assert.equal(runTerminalIn(store, { workflow: 'wf-live', run: 7, status: 'suspended' }), false, '活体 run 不误杀');
  assert.equal(runTerminalIn(store, { workflow: 'wf-none', run: 1, status: 'suspended' }), false, '现势缺席保守不判终态');
});

test('eventRunTerminal：ApprovalNeeded 归档行关联 run 全终态→出队；有活体同名人保留', () => {
  const dead = { runs: () => [{ workflow: 'wf-dead', run: 197, status: 'failed' }] };
  const mixed = { runs: () => [
    { workflow: 'wf-dead', run: 197, status: 'failed' },
    { workflow: 'wf-dead', run: 198, status: 'suspended' },
  ] };
  const ev = { type: 'ApprovalNeeded', involved: 'Workflow/global/wf-dead,Goal/global/x' };
  assert.equal(eventRunTerminal(dead, ev), true);
  assert.equal(eventRunTerminal(mixed, ev), false, '还有活体 run 不误杀待批');
  assert.equal(eventRunTerminal(dead, { involved: 'Goal/global/x' }), false, '无 Workflow 锚保守保留');
});

test('pendingItems：终态 run 卡与关联归档行出队，活体待批恒在账', () => {
  const store = {
    drafts: () => [],
    runs: () => [
      { workflow: 'wf-live', run: 7, status: 'suspended' },
      { workflow: 'wf-dead', run: 197, status: 'failed', phase: 'AwaitingApproval' }, // 终态+挂起相位并存
    ],
    proposals: () => [],
    events: () => [
      { id: 'ev-dead', type: 'ApprovalNeeded', involved: 'Workflow/global/wf-dead' },
      { id: 'ev-live', type: 'ApprovalNeeded', involved: 'Workflow/global/wf-live' },
    ],
  };
  const keys = pendingItems({ store }).map((x) => x.key);
  assert.deepEqual(keys.sort(), ['ev|ev-live', 'run|wf-live#7'], '终态 run/归档行不再挂待批');
});

test('flipProposalStatus：仅翻 spec.status 行，散文/注释不动；零命中诚实失败', () => {
  const out = flipProposalStatus(PROPOSAL_YAML, 'submitted', 'approved');
  assert.match(out, /status: approved/);
  assert.match(out, /title: 提案 p/);
  assert.equal(flipProposalStatus(PROPOSAL_YAML, 'approved', 'approved'), null, '同词不翻');
  assert.equal(flipProposalStatus('spec:\n  status: draft\n', 'submitted', 'approved'), null, '非 submitted 零命中');
});

test('applyDecisionDirect：现读 content+rv，翻 status 后 console:approve 直写（无 fromDraft）', async () => {
  const calls = [];
  const ctx = { api: {
    object: async (kind, scope, name) => {
      calls.push(['object', kind, scope, name]);
      return { ok: true, data: { content: PROPOSAL_YAML, resourceVersion: 3 } };
    },
    apply: async (payload) => { calls.push(['apply', payload]); return { ok: true, data: { rv: 4 } }; },
  } };
  const r = await applyDecisionDirect(ctx, { kind: 'Proposal', scope: 'global', name: 'p' }, 'approve');
  assert.equal(r.ok, true);
  const apply = calls.find((c) => c[0] === 'apply')[1];
  assert.equal(apply.fromDraft, undefined, '降级直写不带 fromDraft');
  assert.equal(apply.resourceVersion, 3, '带现势 rv');
  assert.match(apply.content, /status: approved/);
  assert.equal(apply.fieldManager, 'console:approve');
});

test('applyDecisionDirect：现读失败/形态漂移=诚实失败，不盲写', async () => {
  const miss = { api: { object: async () => ({ ok: false, status: 404, error: '草稿不存在' }), apply: async () => { throw new Error('不应落库'); } } };
  const r1 = await applyDecisionDirect(miss, { kind: 'Proposal', scope: 'global', name: 'p' }, 'approve');
  assert.equal(r1.ok, false);
  const drift = { api: { object: async () => ({ ok: true, data: { content: 'spec:\n  status: draft\n', resourceVersion: 2 } }), apply: async () => { throw new Error('不应落库'); } } };
  const r2 = await applyDecisionDirect(drift, { kind: 'Proposal', scope: 'global', name: 'p' }, 'reject');
  assert.equal(r2.ok, false);
  assert.match(r2.error, /拒绝盲写/);
});

test('noteDecisionDeadEnd：同锚同错超 2 次才上报 NeedsHuman，且同错只上报一次', () => {
  const anchor = 'Proposal/global/p-deadend';
  const pubs = [];
  const ctx = { api: { eventPub: async (p) => { pubs.push(p); return { ok: true }; } } };
  assert.equal(noteDecisionDeadEnd(ctx, anchor, 'draft: 草稿不存在'), false);
  assert.equal(noteDecisionDeadEnd(ctx, anchor, 'draft: 草稿不存在'), false);
  assert.equal(noteDecisionDeadEnd(ctx, anchor, 'draft: 草稿不存在'), true, '第 3 次触发上报');
  noteDecisionDeadEnd(ctx, anchor, 'draft: 草稿不存在'); // 同错第 4 次——去重不重复风暴
  assert.equal(pubs.length, 1, '同错只发一条（dedupKey 防风暴）');
  assert.equal(pubs[0].type, 'NeedsHuman');
  assert.equal(pubs[0].involved, anchor);
  clearDecisionDeadEnd(anchor);
  assert.equal(noteDecisionDeadEnd(ctx, anchor, 'draft: 草稿不存在'), false, '清计数后重新起算');
});
