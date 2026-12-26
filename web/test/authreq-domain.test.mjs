/* authreq-domain.test.mjs —— 2026-12-17 用户令：权限审批与工作流决策分域 + AgentAuthReq
 * 独立判定链（agent 对 agent 的申请，不与文档 proposal 复用同一条链）。
 * 2026-12-26 用户令：文档/对象提案（draft/proposal）不是权限审批，单独立提案域/tab。
 * 纯模型直测：pendingItems 出独立 authreq 卡、domainOf 三分域、指纹分组不混、objKind 不再伪装 proposal 形。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { pendingItems, domainOf, proposalDupGroupsOf, proposalFpOf } from '../src/screens/approvals-model.js';

function storeOf(objects = []) {
  return {
    drafts: () => [], runs: () => [], proposals: () => [], events: () => [],
    inbox: () => null, objects: () => objects,
  };
}
const ignoredRef = () => []; // ignored 是 Set（模块内）——本测不注入忽略集

test('① AgentAuthReq 出独立 authreq 卡（非 proposal 形）', () => {
  const store = storeOf([
    { kind: 'AgentAuthReq', scope: 'global', name: 'auth-req-1', status: 'submitted',
      applicant: 'agent-a', grantee: 'agent-b', permission: 'ops:restart', reason: '需要重启权' },
  ]);
  const items = pendingItems({ store });
  const hit = items.find((x) => x.kind === 'authreq');
  assert.ok(hit, 'authreq 卡在册');
  assert.equal(hit.authreq.name, 'auth-req-1');
  assert.equal(hit.authreq.applicant, 'agent-a');
  assert.equal(hit.authreq.grantee, 'agent-b');
  assert.equal(hit.authreq.permission, 'ops:restart');
  assert.ok(!items.some((x) => x.kind === 'proposal' && x.proposal && x.proposal.objKind === 'AgentAuthReq'),
    '不再伪装 proposal 形（2026-12-17 二次澄清）');
});

test('② domainOf：authreq 归权限审批域；draft/proposal 归提案域；run 仍归工作流决策域', () => {
  assert.equal(domainOf({ kind: 'authreq', authreq: {} }), 'permission');
  assert.equal(domainOf({ kind: 'proposal', proposal: {} }), 'proposal');
  assert.equal(domainOf({ kind: 'draft', draft: {} }), 'proposal');
  assert.equal(domainOf({ kind: 'run', run: {} }), 'workflow');
  assert.equal(domainOf({ kind: 'event', ev: {} }), 'workflow');
  assert.equal(domainOf({ kind: 'bind', bind: {} }), 'workflow');
  // #543 key 词形同域：attention 占位行与真详情行同判（提案稿不再落权限审批）。
  assert.equal(domainOf({ kind: 'attention', key: 'draft|DesignDoc|friddle|systems/a/docs/x.md' }), 'proposal');
  assert.equal(domainOf({ kind: 'attention', key: 'proposal|global|p1' }), 'proposal');
  assert.equal(domainOf({ kind: 'attention', key: 'authreq|global|a1' }), 'permission');
  assert.equal(domainOf({ kind: 'attention', key: 'run|wf-a#1' }), 'workflow');
});

test('③ 授权申请不进 proposal 同内容指纹分组（两链不混）', () => {
  const authItem = { kind: 'authreq', key: 'authreq|global|a1', authreq: { scope: 'global', name: 'a1', content: 'x' } };
  assert.equal(proposalFpOf(authItem), '', 'authreq 不产 proposal 指纹');
  const groups = proposalDupGroupsOf([authItem, authItem]);
  assert.equal(groups.length, 0, '指纹分组不含 authreq');
});

