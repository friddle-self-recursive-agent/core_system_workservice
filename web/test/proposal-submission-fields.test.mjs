/* proposal-submission-fields.test.mjs —— 审批卡「审什么」展示与正文回填（2026-12-04 用户令）：
 * ① 提交审批最小字段集缺项时卡片显式「缺 N 项 + 数据来源」，不拿空摘要糊过去；
 * ② 列表/事件投影字段不全时现读 Proposal 正文回填，标题/摘要/验收/影响面/提出人肉眼可见；
 * ③ 七项（含 afterApproval/rollback）从正文解析进卡片；
 * ④ 事件行（ApprovalNeeded involved=Proposal/...）同样回填；同锚提案行存在时事件行去重；
 * ⑤ 缓存键含 scope、含 rv：跨 scope 同名不串正文，提案修订后重新回读。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  approvalFieldsOf, proposalMissingFields, proposalNeedsBody, proposalMissingHtml,
  hydrateProposalDetails, itemHtml, pendingItems,
  PROPOSAL_CARD_FIELDS, PROPOSAL_SUBMISSION_FIELDS,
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

function bodyFor(name, scope, overrides = {}) {
  return FULL_BODY
    .replace('name: prop-full', 'name: ' + name)
    .replace('scope: global', 'scope: ' + scope)
    .replace('title: 审批卡必须能看出审什么', 'title: ' + (overrides.title || '标题 ' + scope + '/' + name))
    .replace('summary: 审批项投影字段不全时从正文回填，避免空卡片', 'summary: ' + (overrides.summary || ('摘要 ' + scope + '/' + name)));
}

function ctxWith(proposals, opts = {}) {
  const bodies = opts.bodies || {};
  return {
    store: {
      drafts: () => [],
      runs: () => [],
      proposals: () => proposals,
      inbox: () => ({ items: opts.inboxItems || [], stale: 0 }),
      events: () => opts.events || [],
      objects: () => [],
    },
    api: {
      object: async (kind, scope, name) => {
        if (opts.failObject) return { ok: false, status: 404 };
        const key = scope + '/' + name;
        return { ok: true, data: { content: bodies[key] || bodyFor(name, scope) } };
      },
    },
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

test('proposalMissingFields：默认按提交七项点缺；卡片五项可显式收窄', () => {
  const partial = { title: 't', summary: '', acceptance: [], impact: 'i', proposer: 'p' };
  assert.deepEqual(proposalMissingFields(partial), ['summary', 'acceptance', 'afterApproval', 'rollback']);
  assert.deepEqual(proposalMissingFields(partial, PROPOSAL_CARD_FIELDS), ['summary', 'acceptance']);
  assert.equal(proposalNeedsBody(partial), true);
  assert.equal(proposalNeedsBody(approvalFieldsOf(FULL_BODY)), false);
  assert.deepEqual(PROPOSAL_SUBMISSION_FIELDS,
    ['title', 'summary', 'acceptance', 'impact', 'proposer', 'afterApproval', 'rollback']);
});

test('proposalMissingHtml：正文真缺时显式「缺 N 项」并标数据来源', () => {
  const p = { title: 't', summary: '', acceptance: ['a'], impact: 'i', proposer: 'p' };
  const loaded = proposalMissingHtml(p, true, false);
  assert.match(loaded, /缺 3 项：摘要、批准后、回退方式/);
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
  const html = itemHtml({ store: ctxWith([it.proposal]).store }, it, 0, false, false);
  assert.match(html, /只带标题的提案/);
  assert.match(html, /缺 5 项：摘要、验收、影响面、批准后、回退方式/);
  assert.match(html, /数据来源：列表投影/);
  assert.doesNotMatch(html, /（正文还没有摘要/, '不得用旧的空摘要占位');
});

test('hydrateProposalDetails：现读 Proposal 正文回填后，卡片七项肉眼可见', async () => {
  const row = {
    name: 'prop-hydrate', scope: 'global', title: '投影标题', status: 'submitted', resourceVersion: 1,
  };
  const ctx = ctxWith([row], { bodies: { 'global/prop-hydrate': FULL_BODY.replace('prop-full', 'prop-hydrate') } });
  globalThis.document = {};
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

test('事件投影（ApprovalNeeded involved=Proposal/...）同样回填正文，不再是只显示 involved 的死卡', async () => {
  const ev = { type: 'ApprovalNeeded', id: 7001, involved: 'Proposal/global/prop-ev', level: 'warn' };
  const ctx = ctxWith([], {
    events: [ev],
    inboxItems: [{ class: 'ApprovalNeeded', eventId: 7001 }],
    bodies: { 'global/prop-ev': bodyFor('prop-ev', 'global', { title: '事件提案标题' }) },
  });
  globalThis.document = {};
  try {
    const items = pendingItems(ctx);
    assert.equal(items.length, 1);
    assert.equal(items[0].kind, 'event');
    const html0 = itemHtml(ctx, items[0], 0, false, false);
    assert.match(html0, /提案正文回读中/);
    let done = 0;
    hydrateProposalDetails(ctx, { isConnected: true }, () => { done += 1; });
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(done, 1);
    const html = itemHtml(ctx, items[0], 0, false, false);
    assert.match(html, /事件提案标题/, '标题从 Proposal 正文回填');
    assert.match(html, /验收：/);
    assert.match(html, /影响面：/);
    assert.match(html, /提出人：/);
    assert.match(html, /批准后：/);
    assert.match(html, /回退：/);
  } finally {
    delete globalThis.document;
  }
});

test('事件正文不可读：显式「缺 N 项 + 回读失败」，不停在回读中只剩 involved', async () => {
  const ev = { type: 'ApprovalNeeded', id: 7003, involved: 'Proposal/global/prop-ev-404', level: 'warn' };
  const ctx = ctxWith([], {
    events: [ev],
    inboxItems: [{ class: 'ApprovalNeeded', eventId: 7003 }],
    failObject: true,
  });
  globalThis.document = {};
  try {
    const items = pendingItems(ctx);
    hydrateProposalDetails(ctx, { isConnected: true }, () => {});
    await new Promise((r) => setTimeout(r, 10));
    const html = itemHtml(ctx, items[0], 0, false, false);
    assert.match(html, /缺 7 项：/);
    assert.match(html, /正文回读失败/);
    assert.doesNotMatch(html, /提案正文回读中/, '失败不得永久停在回读中');
  } finally {
    delete globalThis.document;
  }
});

test('事件 rv=0 缓存不得毒化后续提案行 rv=N（rv 漂移必须重读）', async () => {
  const name = 'prop-poison';
  const ev = { type: 'ApprovalNeeded', id: 7004, involved: 'Proposal/global/' + name };
  const ctx1 = ctxWith([], {
    events: [ev],
    inboxItems: [{ class: 'ApprovalNeeded', eventId: 7004 }],
    bodies: { [('global/' + name)]: bodyFor(name, 'global', { title: '事件旧正文' }) },
  });
  globalThis.document = {};
  try {
    hydrateProposalDetails(ctx1, { isConnected: true }, () => {});
    await new Promise((r) => setTimeout(r, 10));
    const row2 = { name, scope: 'global', title: '投影新标题', status: 'submitted', resourceVersion: 2 };
    const ctx2 = ctxWith([row2], { bodies: { [('global/' + name)]: bodyFor(name, 'global', { title: '提案新正文' }) } });
    let done = 0;
    hydrateProposalDetails(ctx2, { isConnected: true }, () => { done += 1; });
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(done, 1, 'rv=0 事件缓存遇 rv=2 提案行必须失效重读');
    const html = itemHtml(ctx2, { kind: 'proposal', key: 'proposal|global|' + name, proposal: row2 }, 0, false, false);
    assert.match(html, /提案新正文/);
    assert.doesNotMatch(html, /事件旧正文/);
  } finally {
    delete globalThis.document;
  }
});

test('投影 rv=1 / 正文响应 rv=2：只重读一次，不因响应 rv 更新无限重读', async () => {
  let calls = 0;
  const row = { name: 'prop-lag', scope: 'global', title: '投影滞后', status: 'submitted', resourceVersion: 1 };
  const ctx = {
    store: {
      drafts: () => [], runs: () => [], proposals: () => [row],
      inbox: () => ({ items: [], stale: 0 }), events: () => [], objects: () => [],
    },
    api: {
      object: async () => {
        calls += 1;
        return { ok: true, data: { content: bodyFor('prop-lag', 'global', { title: '正文新标题' }), resourceVersion: 2 } };
      },
    },
  };
  globalThis.document = {};
  try {
    hydrateProposalDetails(ctx, { isConnected: true }, () => {});
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(calls, 1);
    // 同一投影行 rv 未变：不得因缓存/响应 rv 不一致再次重读（否则每次渲染都打正文面）。
    hydrateProposalDetails(ctx, { isConnected: true }, () => {});
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(calls, 1, '响应 rv 更新但投影 rv 未变时不得无限重读');
    const html = itemHtml(ctx, { kind: 'proposal', key: 'proposal|global|prop-lag', proposal: row }, 0, false, false);
    assert.match(html, /正文新标题/);
  } finally {
    delete globalThis.document;
  }
});

test('同锚提案行存在时 ApprovalNeeded 事件行出队（不重复出死卡）', () => {
  const p = { name: 'prop-dedup', scope: 'global', title: '有提案行', status: 'submitted' };
  const ev = { type: 'ApprovalNeeded', id: 7002, involved: 'Proposal/global/prop-dedup' };
  const ctx = ctxWith([p], { events: [ev], inboxItems: [{ class: 'ApprovalNeeded', eventId: 7002 }] });
  const items = pendingItems(ctx);
  assert.equal(items.filter((x) => x.kind === 'proposal').length, 1);
  assert.equal(items.filter((x) => x.kind === 'event').length, 0);
});

test('缓存键含 scope：同名跨 scope 提案回填各自正文，不串', async () => {
  const rows = [
    { name: 'same-name', scope: 'global', title: 'global 投影', status: 'submitted', resourceVersion: 1 },
    { name: 'same-name', scope: 'sys', title: 'sys 投影', status: 'submitted', resourceVersion: 1 },
  ];
  const ctx = ctxWith(rows, {
    bodies: {
      'global/same-name': bodyFor('same-name', 'global', { title: 'GLOBAL 标题' }),
      'sys/same-name': bodyFor('same-name', 'sys', { title: 'SYS 标题' }),
    },
  });
  globalThis.document = {};
  try {
    hydrateProposalDetails(ctx, { isConnected: true }, () => {});
    await new Promise((r) => setTimeout(r, 10));
    const g = itemHtml(ctx, { kind: 'proposal', key: 'proposal|global|same-name', proposal: rows[0] }, 0, false, false);
    const s = itemHtml(ctx, { kind: 'proposal', key: 'proposal|sys|same-name', proposal: rows[1] }, 0, false, false);
    assert.match(g, /GLOBAL 标题/);
    assert.doesNotMatch(g, /SYS 标题/);
    assert.match(s, /SYS 标题/);
    assert.doesNotMatch(s, /GLOBAL 标题/);
  } finally {
    delete globalThis.document;
  }
});

test('缓存含 rv：提案修订（rv 漂移）后重新回读新正文，不拿旧正文覆盖新投影', async () => {
  const row1 = { name: 'prop-rv', scope: 'global', title: 'rv1', status: 'submitted', resourceVersion: 1 };
  const ctx1 = ctxWith([row1], { bodies: { 'global/prop-rv': bodyFor('prop-rv', 'global', { title: '旧正文标题' }) } });
  globalThis.document = {};
  try {
    hydrateProposalDetails(ctx1, { isConnected: true }, () => {});
    await new Promise((r) => setTimeout(r, 10));
    const row2 = { name: 'prop-rv', scope: 'global', title: 'rv2', status: 'submitted', resourceVersion: 2 };
    const ctx2 = ctxWith([row2], { bodies: { 'global/prop-rv': bodyFor('prop-rv', 'global', { title: '新正文标题' }) } });
    let done = 0;
    hydrateProposalDetails(ctx2, { isConnected: true }, () => { done += 1; });
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(done, 1, 'rv 漂移必须重新回读');
    const html = itemHtml(ctx2, { kind: 'proposal', key: 'proposal|global|prop-rv', proposal: row2 }, 0, false, false);
    assert.match(html, /新正文标题/);
    assert.doesNotMatch(html, /旧正文标题/);
  } finally {
    delete globalThis.document;
  }
});

test('正文缺 afterApproval/rollback：回填后仍显「缺 2 项 + 正文来源」', async () => {
  const row = { name: 'prop-partial', scope: 'global', title: 't', status: 'submitted', resourceVersion: 1 };
  const partialBody = bodyFor('prop-partial', 'global')
    .replace('  afterApproval: 批准后 Apply 落地并派单 apply-workflow\n', '')
    .replace('  rollback: 回指 approval_log 的 rv 回滚对象\n', '');
  const ctx = ctxWith([row], { bodies: { 'global/prop-partial': partialBody } });
  globalThis.document = {};
  try {
    hydrateProposalDetails(ctx, { isConnected: true }, () => {});
    await new Promise((r) => setTimeout(r, 10));
    const html = itemHtml(ctx, { kind: 'proposal', key: 'proposal|global|prop-partial', proposal: row }, 0, false, false);
    assert.match(html, /缺 2 项：批准后、回退方式/);
    assert.match(html, /Proposal 正文回读（正文仍缺）/);
  } finally {
    delete globalThis.document;
  }
});
