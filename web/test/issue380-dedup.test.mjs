/* issue380-dedup.test.mjs —— #380 锚测：同内容提案去重（内容指纹合并审批卡）。
 * ① proposalFingerprintOf 与后端 approvaldiff.Fingerprint 跨端同词形（互证向量）；
 * ② proposalDupGroupsOf：同指纹（同目标对象键+同正文）待审 Proposal ≥2 才成组，异文不成组；
 * ③ proposalDupBarHtml：≥2 出「同类 N 条」badge + 同类批准/驳回（一次）入口 + 明细 chips；
 * ④ proposalDupDecision：首成员走 Apply 判定通路一次，其余同类本地收敛出队；失败不冒充；
 * ⑤ singlesHtml 源码锚：同指纹成员只出主卡（N 张 identical 卡不再占屏）；
 * ⑥ 后端减产锚：Runner.ProposalAppliedLookup 注入面 + guardProposalDedup 词形在 Go 侧
 *    （internal/approvaldiff/dedup380_test.go 逐条锚测——本文件只锚前端词形接线）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';

import { proposalFingerprintOf } from '../src/core/fingerprint.js';
import {
  proposalFpOf, proposalDupGroupsOf, proposalDupPrimaryOf,
} from '../src/screens/approvals-model.js';
import {
  proposalDupBarHtml, proposalDupDecision, pendingItems,
} from '../src/screens/approvals.js';
import { ignored } from '../src/screens/approvals-model.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const read = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');

/* ── 夹具 ── */
const BODY = 'apiVersion: core/v1\nkind: Proposal\nmetadata:\n  name: bind-friddle-x-380\nspec:\n  title: 同内容提案\n  summary: 同目标文档+同正文\n  status: submitted\n';
const propItem = (name, extra = {}) => ({
  kind: 'proposal', key: 'proposal|global|' + name,
  proposal: { name, scope: 'global', status: 'submitted', title: '同内容提案', summary: '同目标文档+同正文', content: BODY, ...extra },
});
function storeOf(items = []) {
  return {
    runs: () => [], events: () => [], drafts: () => [],
    proposals: () => items.filter((x) => x.kind === 'proposal').map((x) => x.proposal),
    inbox: () => null, objects: () => [],
  };
}
const ctxOf = (items) => ({ store: storeOf(items), params: {}, go() {} });

test('#380 ① 指纹跨端同词形：JS 侧向量与 Go approvaldiff.Fingerprint 互证', () => {
  const fp = proposalFingerprintOf('Proposal', 'global', 'bind-friddle-core_system_workservice-380',
    'apiVersion: core/v1\nkind: Proposal');
  assert.equal(fp, '0c9cf7a02cdf28e2', '与 Go 侧互证向量一致（同输入同 16 hex）');
  // 同输入同值；异输入异值。
  assert.equal(proposalFingerprintOf('Proposal', 'global', 'x', 'a'),
    proposalFingerprintOf('Proposal', 'global', 'x', 'a'));
  assert.notEqual(proposalFingerprintOf('Proposal', 'global', 'x', 'a'),
    proposalFingerprintOf('Proposal', 'global', 'x', 'b'));
});

test('#380 ② proposalDupGroupsOf：同指纹 ≥2 成组；异文不成组；非 Proposal 不进组', () => {
  const a = propItem('p-a'), b = propItem('p-b');
  const c = propItem('p-c', { summary: '别的内容', content: BODY.replace('同目标文档+同正文', '别的正文') });
  const groups = proposalDupGroupsOf([a, b, c]);
  assert.equal(groups.length, 1, '只有同指纹 2 条成组');
  assert.equal(groups[0].items.length, 2);
  assert.equal(groups[0].fingerprint, proposalFpOf(a));
  assert.equal(proposalDupGroupsOf([a]).length, 0, '单条不成组');
  assert.equal(proposalDupGroupsOf([{ kind: 'run', key: 'run|x', run: {} }]).length, 0, '非 Proposal 不进组');
  const prim = proposalDupPrimaryOf([a, b]);
  assert.equal(prim.primary, a, '主卡=清单原序首个');
  assert.equal(prim.duplicates.length, 1);
});

test('#380 ③ proposalDupBarHtml：≥2 出同类 badge + 一次判定入口 + 明细 chips；单条不出条', () => {
  const groups = proposalDupGroupsOf([propItem('p-a'), propItem('p-b'), propItem('p-c')]);
  const bar = proposalDupBarHtml(groups);
  assert.match(bar, /同类 3 条/);
  assert.match(bar, /同类批准（一次）/);
  assert.match(bar, /同类驳回（一次）/);
  assert.match(bar, /data-ap-dup-approve="proposal\|global\|p-a\|\|proposal\|global\|p-b\|\|proposal\|global\|p-c"/,
    '组员 key 以 || 连接（复用 #318 词形）');
  assert.match(bar, /fp…/, '指纹尾字随条可见');
  assert.match(bar, /点开看 3 条明细/, '明细 chips 可展开');
  assert.equal(proposalDupBarHtml([{ key: 'k', fingerprint: 'x', items: [propItem('p-a')] }]), '', '单条不出组条');
});

test('#380 ④ proposalDupDecision：首成员走 Apply 一次，其余同类收敛；失败不冒充收敛', async () => {
  const a = propItem('p-a'), b = propItem('p-b');
  const applies = [];
  const okCtx = {
    store: storeOf([a, b]),
    params: {}, go() {},
    api: { apply: async (p) => { applies.push(p); return { ok: true, data: { rv: 1 } }; }, snapshot: async () => ({ ok: false }) },
  };
  const out = await proposalDupDecision(okCtx, 'proposal|global|p-a||proposal|global|p-b', true);
  assert.equal(applies.length, 1, '只对首个成员 Apply 一次');
  assert.equal(applies[0].fieldManager, 'console:approve', '批准走既有判定串通路');
  assert.equal(out.applied, 1);
  assert.equal(out.converged, 1, '其余同类本地收敛');
  // 失败路径：Apply 失败=failed=1，不冒充收敛（收敛计数仍如实——成员已出队是事实）。
  const failCtx = {
    store: storeOf([propItem('q-a'), propItem('q-b')]),
    params: {}, go() {},
    api: { apply: async () => ({ ok: false, status: 500, error: 'boom' }), snapshot: async () => ({ ok: false }) },
  };
  ignored.clear();
  const out2 = await proposalDupDecision(failCtx, 'proposal|global|q-a||proposal|global|q-b', false);
  assert.equal(out2.applied, 0);
  assert.equal(out2.failed, 1, '首成员失败=整体失败词形');
  ignored.clear();
});

test('#380 ⑤ singlesHtml/pendingItems 接线源码锚：同指纹只出主卡 + badge/组条词形在屏', () => {
  const src = read('screens/approvals.js');
  assert.match(src, /proposalDupGroupsOf\(items\)/, '组条由 pendingItems 行集驱动');
  assert.match(src, /dupSeen\.has\(fp\)/, '同指纹成员不再平铺（singlesHtml 收敛）');
  assert.match(src, /同类 '/, 'badge 词形在屏');
  assert.match(src, /data-ap-dup-approve/, '同类判定按钮接线');
  assert.match(src, /proposalDupDecision/, '组判定动作接线');
  // pendingItems 原样出全部成员（模型层不吞行——合并只发生在渲染层，行集与计数同源不翻倍）。
  const items = pendingItems(ctxOf([propItem('p-a'), propItem('p-b')]));
  assert.equal(items.length, 2, 'pendingItems 仍出全部成员（合并=渲染层收敛，计数域不缩水）');
});

test('#380 ⑥ 指纹单点在 model 层（core/fingerprint.js 唯一哈希面）+ 后端减产词形源码锚', () => {
  const modelSrc = read('screens/approvals-model.js');
  assert.match(modelSrc, /from '\.\.\/core\/fingerprint\.js'/, '指纹经 core/fingerprint.js 单点（不自造第二套哈希）');
  // 后端半边（Go 侧源码锚——同仓对账）。
  const goSrc = readFileSync(new URL('../../internal/approvaldiff/dedup380.go', import.meta.url), 'utf8');
  assert.match(goSrc, /func Fingerprint\(/, '后端指纹单点在案');
  assert.match(goSrc, /guardProposalDedup/, '源头减产闸在案');
  const wiring = readFileSync(new URL('../../internal/approvaldiff/runner.go', import.meta.url), 'utf8');
  assert.match(wiring, /guardProposalDedup\(ctx, items, r\.bindDrafts\(\), r\.planRepo\(\), r\.ProposalAppliedLookup, repo\)/,
    'judge 落稿前接线（guardBindFriddle 之前）');
  const cored = readFileSync(new URL('../../cmd/cored/proposal_dedup380.go', import.meta.url), 'utf8');
  assert.match(cored, /AppliedProposalNames/, '台账半边读面在案');
  // 端到端互证：同输入 JS 与 Go 侧（node 调 go 不现实——用互证向量二次锚定）。
  assert.equal(proposalFingerprintOf('Proposal', 'global', 'bind-friddle-core_system_workservice-380',
    'apiVersion: core/v1\nkind: Proposal'), '0c9cf7a02cdf28e2');
});
