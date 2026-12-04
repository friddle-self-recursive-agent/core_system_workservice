/* proposal-submission-fields.test.mjs —— 审批卡「审什么」展示与正文回填（2026-12-04 用户令）：
 * ① 提交审批最小字段集缺项时卡片显式「缺 N 项 + 数据来源」，不拿空摘要糊过去；
 * ② 列表投影字段不全时现读 Proposal 正文回填，标题/摘要/验收/影响面/提出人肉眼可见；
 * ③ 七项（含 afterApproval/rollback）从正文解析进卡片。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  approvalFieldsOf, proposalMissingFields, proposalNeedsBody, proposalMissingHtml,
  hydrateProposalDetails, itemHtml, PROPOSAL_CARD_FIELDS, PROPOSAL_SUBMISSION_FIELDS,
} from '../src/screens/approvals.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const FULL_BODY = `---
apiVersion: core/v1
kind: Proposal
metadata:
  name: prop-full
  scope: global
spec:
  title: 审批卡必须能看出审什么
  summary: 审批项投影字段不全时从正文回填，避免空卡片
  acceptance:
    - 缺 summary 的 apply 返回 400 并点名
    - 卡片上标题/摘要/验收/影响面肉眼可见
  impact: console 审批屏（只读投影）
  priority: high
  proposer: console-operator
  afterApproval: 批准后 Apply 落地并派单 apply-workflow
  rollback: 回指 approval_log 的 rv 回滚对象
  status: submitted
---
正文散文。
`;

function storeWith(proposals) {
  return {
    drafts: () => [],
    runs: () => [],
    proposals: () => proposals,
    inbox: () => ({ items: [], stale: 0 }),
    events: () => [],
    objects: () => [],
  };
}

test('approvalFieldsOf：正文七项全解析（含 afterApproval/rollback）', () => {
  const f = approvalFieldsOf(FULL_BODY);
  assert.equal(f.title, '审批卡必须能看出审什么');
  assert.match(f.summary, /正文回填/);
  assert.deepEqual(f.acceptance, [
    '缺 summary 的 apply 返回 400 并点名',
    '卡片上标题/摘要/验收/影响面肉眼可见',
  ]);
  assert.match(f.impact, /console 审批屏/);
  assert.equal(f.proposer, 'console-operator');
  assert.match(f.afterApproval, /派单 apply-workflow/);
  assert.match(f.rollback, /approval_log/);
});

test('proposalMissingFields：按卡片五项 / 提交七项分别点缺', () => {
  const partial = { title: 't', summary: '', acceptance: [], impact: 'i', proposer: 'p' };
  assert.deepEqual(proposalMissingFields(partial), ['summary', 'acceptance']);
  assert.deepEqual(proposalMissingFields(partial, PROPOSAL_SUBMISSION_FIELDS),
    ['summary', 'acceptance', 'afterApproval', 'rollback']);
  assert.equal(proposalNeedsBody(partial), true);
  assert.equal(proposalNeedsBody(approvalFieldsOf(FULL_BODY)), false);
  assert.deepEqual(PROPOSAL_CARD_FIELDS, ['title', 'summary', 'acceptance', 'impact', 'proposer']);
});

test('proposalMissingHtml：正文真缺时显式「缺 N 项」并标数据来源', () => {
  const p = { title: 't', summary: '', acceptance: ['a'], impact: 'i', proposer: 'p' };
  const loaded = proposalMissingHtml(p, true, false);
  assert.match(loaded, /缺 1 项：摘要/);
  assert.match(loaded, /Proposal 正文回读（正文仍缺）/);
  const failed = proposalMissingHtml(p, false, true);
  assert.match(failed, /正文回读失败/);
  const pending = proposalMissingHtml(p, false, false);
  assert.match(pending, /正在回读 Proposal 正文/);
});

test('itemHtml：投影缺字段先显「缺 N 项 + 列表投影来源」，不显示空摘要占位冒充', () => {
  const it = {
    kind: 'proposal', key: 'proposal|global|prop-miss',
    proposal: { name: 'prop-miss', scope: 'global', title: '只带标题的提案', proposer: 'agent:x', status: 'submitted' },
  };
  const html = itemHtml({ store: storeWith([it.proposal]) }, it, 0, false, false);
  assert.match(html, /只带标题的提案/);
  assert.match(html, /缺 3 项：摘要、验收、影响面/);
  assert.match(html, /数据来源：列表投影/);
  assert.doesNotMatch(html, /（正文还没有摘要/, '不得用旧的空摘要占位');
});

test('hydrateProposalDetails：现读 Proposal 正文回填后，卡片七项肉眼可见', async () => {
  const row = {
    name: 'prop-hydrate', scope: 'global', title: '投影标题', status: 'submitted',
  };
  const ctx = {
    store: storeWith([row]),
    api: { object: async (kind, scope, name) => ({ ok: true, data: { content: FULL_BODY.replace('prop-full', name) } }) },
  };
  globalThis.document = {}; // 注水闸只认 document 存在；本测试不需要真实 DOM
  try {
    let done = 0;
    hydrateProposalDetails(ctx, { isConnected: true }, () => { done += 1; });
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(done, 1, '回读完成应触发一次重绘回调');
    const it = { kind: 'proposal', key: 'proposal|global|prop-hydrate', proposal: row };
    const html = itemHtml(ctx, it, 0, false, false);
    assert.match(html, /审批卡必须能看出审什么/, '标题从正文回填');
    assert.match(html, /正文回填/, '摘要从正文回填');
    assert.match(html, /验收：/);
    assert.match(html, /影响面：/);
    assert.match(html, /提出人：console-operator/);
    assert.match(html, /批准后：/);
    assert.match(html, /回退：/);
    assert.doesNotMatch(html, /缺 \d+ 项/, '正文七项齐备后不应再报缺项');
  } finally {
    delete globalThis.document;
  }
});
