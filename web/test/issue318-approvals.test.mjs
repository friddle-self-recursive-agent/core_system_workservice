/* issue318-approvals.test.mjs —— #318 console-approvals 检查收口锚测：
 * ① 已决记录时间倒序形态与口径行（最新判决首屏、计数=全集分母）；
 * ② escalate-Paused run 进审批待处理行集（升级停等卡：原因随卡、批准恢复/驳回终止闭环）；
 * ③ badge 与页内待处理计数同源 tooltip 形态；
 * ④ 批量判定分组（同批成组、按组批准/驳回、逐成员单链发布）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  groupKeyOf, approvalGroupsOf, pendingItems, batchDecision,
} from '../src/screens/approvals.js';
import {
  apHumanTitleOf, apKindLabelOf, batchBarHtml,
} from '../src/screens/approvals.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const read = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');

/* ── 夹具 ── */
const escRun = (no, wf, extra = {}) => ({
  run: no, workflow: wf, owner: 'global', status: 'suspended', phase: 'Paused',
  suspendWhy: 'escalate', involved: 'Workflow/global/' + wf, ...extra,
});
const gateRun = (no, wf, extra = {}) => ({
  run: no, workflow: wf, owner: 'global', status: 'suspended', phase: 'AwaitingApproval',
  involved: 'Workflow/global/' + wf, ...extra,
});

function storeOf(runs = [], events = []) {
  return {
    runs: () => runs, events: () => events, drafts: () => [], proposals: () => [],
    inbox: () => null, objects: () => [],
  };
}
const ctxOf = (store) => ({ store, params: {}, go() {} });

test('#318 ① groupKeyOf/approvalGroupsOf：同批（parentRun）成组、同锚退化成组、单件不成组', () => {
  const a = { kind: 'run', key: 'run|w#1', run: gateRun(1, 'w', { parentRun: 7 }) };
  const b = { kind: 'run', key: 'run|w#2', run: gateRun(2, 'w', { parentRun: 7 }) };
  const c = { kind: 'run', key: 'run|x#3', run: gateRun(3, 'x', { parentRun: 8 }) };
  const groups = approvalGroupsOf([a, b, c]);
  assert.equal(groups.length, 1, '只有同批 2 件成组');
  assert.equal(groups[0].items.length, 2);
  assert.match(groups[0].key, /Workflow\/global\/w#p7/);
  // 无 parentRun：同 workflow 锚退化同组。
  const d = { kind: 'run', key: 'run|y#4', run: gateRun(4, 'y') };
  const e = { kind: 'run', key: 'run|y#5', run: gateRun(5, 'y') };
  const g2 = approvalGroupsOf([d, e]);
  assert.equal(g2.length, 1);
  assert.equal(groupKeyOf(a), 'Workflow/global/w#p7');
  assert.equal(groupKeyOf(c), 'Workflow/global/x#p8');
});

test('#318 ② escalate-Paused run 进 pendingItems：出 run 卡且带升级形态；终态/已批出队', () => {
  const items = pendingItems({ store: storeOf([escRun(101, 'core-system-developer-loop')]) });
  const runs = items.filter((x) => x.kind === 'run');
  assert.equal(runs.length, 1, 'escalate 停等 run 应进待审清单');
  assert.equal(apHumanTitleOf(runs[0]), '升级停等 · core-system-developer-loop #101');
  assert.equal(apKindLabelOf(runs[0]), '升级停等');
  // 已终态出队。
  const done = pendingItems({ store: storeOf([{ ...escRun(102, 'w'), status: 'failed', phase: 'Failed' }]) });
  assert.equal(done.filter((x) => x.kind === 'run').length, 0, '终态 run 不挂待批');
});

test('#318 ③ 升级停等卡形态：原因随卡 + 批准恢复/驳回终止按钮 + 侧栏徽标口径 tooltip', () => {
  const src = read('screens/approvals.js');
  assert.match(src, /升级原因：/, '升级原因随卡展示');
  assert.match(src, /批准恢复/, '批准=恢复执行形态');
  assert.match(src, /驳回终止/, '驳回=终态形态');
  assert.match(src, /轨迹行未见升级原因/, '原因缺席=诚实注记不编造');
  const mainSrc = read('main.js');
  assert.match(mainSrc, /数字表示收件箱中的审批通知数，含待核对的历史记录/, '侧栏徽标说明计数范围（2026-12-17 人话形态）');
  assert.doesNotMatch(mainSrc, /数字不同=快照未刷新/);
});

test('提案仅在待审时显示一次，同名的其他范围通知不受影响', () => {
  const store = storeOf([], ['a', 'b'].map(scope => ({
    id: scope, type: 'ApprovalNeeded', involved: 'Proposal/' + scope + '/example',
  })));
  const proposal = { scope: 'a', name: 'example', status: 'submitted' };
  store.proposals = () => [proposal];
  assert.deepEqual(pendingItems({ store }).map(it => it.key), ['proposal|a|example', 'ev|b']);
  proposal.status = 'approved';
  assert.deepEqual(pendingItems({ store }).map(it => it.key), ['ev|b']);
});

test('#318 ④ batchBarHtml：≥2 件出按组按钮；readonly 不出按钮；单件不出条', () => {
  const groups = approvalGroupsOf([
    { kind: 'run', key: 'run|w#1', run: gateRun(1, 'w', { parentRun: 7 }) },
    { kind: 'run', key: 'run|w#2', run: gateRun(2, 'w', { parentRun: 7 }) },
  ]);
  const bar = batchBarHtml(groups);
  assert.match(bar, /按组批准 2 件/);
  assert.match(bar, /按组驳回/);
  assert.match(bar, /data-ap-batch-grant="run\|w#1\|\|run\|w#2"/, '组员 key 以 || 连接（key 自身含 |）');
  assert.equal(batchBarHtml([{ key: 'k', items: [{ kind: 'run', key: 'x', run: gateRun(1, 'w') }] }]), '', '单件不出组条');
});

test('#318 ⑤ batchDecision：逐成员发布定向 run 事件；已决/终态跳过', async () => {
  const pubbed = [];
  const store = storeOf([
    escRun(201, 'w'),
    gateRun(202, 'w', { parentRun: 9 }),
    { ...gateRun(203, 'w', { parentRun: 9 }), status: 'failed', phase: 'Failed' },
  ]);
  const ctx = { store, api: { eventPub: async (p) => { pubbed.push(p); return { ok: true }; }, snapshot: async () => ({ ok: false }) } };
  const out = await batchDecision(ctx, 'run|w#201||run|w#202||run|w#203||run|gone#999', true);
  assert.equal(out.granted, 2, '两件实际 run 各发一笔批准');
  assert.equal(out.skipped, 2, '终态成员 + 无键成员跳过');
  assert.deepEqual(pubbed.map((p) => p.run).sort(), [201, 202]);
  for (const p of pubbed) {
    assert.equal(p.type, 'ApprovalGranted');
    assert.equal(p.involved, 'Workflow/global/w');
    assert.match(p.dedupKey, /console-grant-run\d+/, 'dedupKey 逐成员稳定键');
  }
});

test('#318 ⑥ 合并多个来源后仅统计已载记录，保留判定主体筛选', () => {
  const src = read('screens/approvals.js');
  assert.match(src, /最新在前，当前筛选结果/);
  assert.match(src, /条已加载记录/);
  assert.match(src, /全部审批人/);
});
