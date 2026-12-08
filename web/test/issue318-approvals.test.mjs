/* issue318-approvals.test.mjs —— #318 console-approvals 走查收口锚测：
 * ① 已决记录时间倒序词形与口径行（最新判决首屏、计数=全集分母）；
 * ② escalate-Paused run 进审批待处理行集（升级停等卡：原因随卡、批准恢复/驳回终止闭环）；
 * ③ badge 与页内待处理计数同源 tooltip 词形；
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

test('#318 ② escalate-Paused run 进 pendingItems：出 run 卡且带升级词形；终态/已批出队', () => {
  const items = pendingItems({ store: storeOf([escRun(101, 'core-system-developer-loop')]) });
  const runs = items.filter((x) => x.kind === 'run');
  assert.equal(runs.length, 1, 'escalate 停等 run 应进待审清单');
  assert.equal(apHumanTitleOf(runs[0]), '升级停等 · core-system-developer-loop #101');
  assert.equal(apKindLabelOf(runs[0]), '升级停等');
  // 已终态出队。
  const done = pendingItems({ store: storeOf([{ ...escRun(102, 'w'), status: 'failed', phase: 'Failed' }]) });
  assert.equal(done.filter((x) => x.kind === 'run').length, 0, '终态 run 不挂待批');
});

test('#318 ③ 升级停等卡词形：原因随卡 + 批准恢复/驳回终止按钮 + 侧栏徽标口径 tooltip', () => {
  const src = read('screens/approvals.js');
  assert.match(src, /升级原因：/, '升级原因随卡上屏');
  assert.match(src, /批准恢复/, '批准=恢复执行词形');
  assert.match(src, /驳回终止/, '驳回=终态词形');
  assert.match(src, /轨迹行未见升级原因/, '原因缺席=诚实注记不编造');
  const mainSrc = read('main.js');
  assert.match(mainSrc, /数字不同=快照未刷新/, '侧栏徽标 tooltip 带口径词形');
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
  assert.equal(out.granted, 2, '两件活体 run 各发一笔批准');
  assert.equal(out.skipped, 2, '终态成员 + 无键成员跳过');
  assert.deepEqual(pubbed.map((p) => p.run).sort(), [201, 202]);
  for (const p of pubbed) {
    assert.equal(p.type, 'ApprovalGranted');
    assert.equal(p.involved, 'Workflow/global/w');
    assert.match(p.dedupKey, /console-grant-run\d+/, 'dedupKey 逐成员稳定键');
  }
});

test('#318 ⑥ 已决记录口径行与时间倒序词形（源码锚）', () => {
  const src = read('screens/approvals.js');
  assert.match(src, /按时刻倒序（最新判决在最前）/, '已决记录排序口径一行明示');
  assert.match(src, /仅统计已载 /, '降级窗词形（无 stats.by 时诚实注记）');
  assert.match(src, /与全集同源：各主体计数相加/, '全集口径 tooltip');
});
