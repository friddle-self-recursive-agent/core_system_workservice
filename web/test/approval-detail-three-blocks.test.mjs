/* approval-detail-three-blocks.test.mjs —— 2026-12-04 需求机械验收：
 * ① #/approvals/:id 必须投审批详情屏（此前被清单的 :focus 吃掉，详情页永远打不开）；
 * ② 真实待批项（pendingItems 命中）也要先出「①审核什么 ②需要对话什么 ③怎么决定」三块；
 * ③ run 页「去审批」的纯 run 号深链按 run 号唯一命中，同号不猜；
 * ④ 三类待批项（草稿/run/提案）的后果词形各自讲清，不共用一句空话。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { findApprovalItem, detailThreeBlocksHtml, render } from '../src/screens/approval-detail.js';
import { inboxDetailHtml } from '../src/screens/approval-detail.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const WEB = fileURLToPath(new URL('../', import.meta.url));
const src = (p) => readFileSync(WEB + p, 'utf8');

function ctxOf(extra = {}) {
  const store = {
    drafts: () => extra.drafts || [], runs: () => extra.runs || [],
    proposals: () => extra.proposals || [], events: () => extra.events || [],
    objects: () => [], sessions: () => [], tasks: () => [], inbox: () => null,
  };
  return {
    store, params: extra.params || {}, route: extra.route || 'approval',
    go: () => {}, api: { draft: async () => ({ ok: true, data: { content: 'a: 1\n' } }), object: async () => ({ ok: false, status: 404 }) },
  };
}

const draft = {
  kind: 'Workflow', scope: 'global', name: 'gh-issue-trigger',
  fieldManager: 'agent:editor', summary: '调整开关', ts: '2026-11-30T08:00:00Z',
};
const run = {
  workflow: 'gh-issue-trigger', run: 12, status: 'suspended', phase: 'AwaitingApproval',
  involved: 'Workflow/global/gh-issue-trigger', startedAt: '2026-11-30T07:00:00Z',
};
const proposal = { name: 'p1', scope: 'global', status: 'submitted', title: '加一个开关', summary: '让流程可关' };

test('路由：#/approvals/:id 投审批详情屏，且先于旧 :focus 清单语义', () => {
  const main = src('src/main.js');
  const appr = main.indexOf(".route('approvals/:id'");
  const single = main.indexOf(".route('approval/:id'");
  assert.ok(appr > 0, 'approvals/:id 已注册');
  assert.ok(single > 0, 'approval/:id 兼容词形仍在');
  assert.ok(appr < single, 'approvals/:id 位于单一入口前，先命中详情');
  assert.match(main, /lazyScreen\('approvalDetail'\)/, '投的是详情屏');
});

test('三块：草稿讲清对象/改动/批准=Apply、驳回不生效，并给对话与判据入口', () => {
  const it = { kind: 'draft', key: 'draft|Workflow|global|gh-issue-trigger', draft };
  const h = detailThreeBlocksHtml(it);
  for (const t of ['① 审核什么', '② 需要对话什么', '③ 怎么决定', '审什么', '对话什么']) {
    assert.ok(h.includes(t), '三块词形在场：' + t);
  }
  assert.match(h, /Workflow\/global\/gh-issue-trigger/, '待批对象在册');
  assert.match(h, /调整开关/, '改动说明在册');
  assert.match(h, /批准=Apply/, '讲清批准后果');
  assert.match(h, /驳回\/忽略=不生效|驳回后果：本次改动不生效/, '讲清驳回后果');
  assert.match(h, /data-go="obj\/Workflow\/global\/gh-issue-trigger"/, '对象工作台入口');
  assert.match(h, /data-go="doc\/Workflow\/global\/gh-issue-trigger"/, '编辑器入口');
  assert.match(h, /data-go="chatlist"/, '对话入口');
});

test('三块：run 讲清继续/终止，并带运行详情与运行/任务链接', () => {
  const it = { kind: 'run', key: 'run|gh-issue-trigger#12', run };
  const h = detailThreeBlocksHtml(it);
  assert.match(h, /① 审核什么/);
  assert.match(h, /批准=从审批闸继续/, '批准=继续');
  assert.match(h, /驳回=本次 run 终态/, '驳回=终止');
  assert.match(h, /data-go="wf\/gh-issue-trigger\/r\/12"/, '运行详情深链');
  assert.match(h, /data-go="chatlist"/, '对话入口');
});

test('三块：提案与事件各讲各自后果，不共用空话', () => {
  const p = detailThreeBlocksHtml({ kind: 'proposal', key: 'proposal|global|p1', proposal });
  assert.match(p, /批准=Apply/, '提案批准=Apply');
  assert.match(p, /驳回=不生效/, '提案驳回=不生效');
  assert.match(p, /data-go="prop\/p1"/, '提案详情入口');
  const e = detailThreeBlocksHtml({ kind: 'event', key: 'ev|1', ev: { type: 'ApprovalNeeded', id: '1', involved: 'Workflow/global/gh-issue-trigger', summary: '判断' } });
  assert.match(e, /ApprovalGranted/, '事件批准=对锚发 Granted');
  assert.match(e, /ApprovalRejected/, '事件驳回=对锚发 Rejected');
  assert.equal(detailThreeBlocksHtml(null), '', '无待批项=零编造');
});

test('纯 run 号深链：唯一命中回详情；同号多 workflow 不猜', () => {
  const ctx = ctxOf({ runs: [run] });
  assert.equal(findApprovalItem(ctx, '12').kind, 'run', 'run 号唯一命中');
  assert.equal(findApprovalItem(ctx, 'run|gh-issue-trigger#12').kind, 'run', '完整 key 仍精确命中');
  const ambiguous = ctxOf({ runs: [run, { ...run, workflow: 'another', run: 12 }] });
  assert.equal(findApprovalItem(ambiguous, '12'), null, '同号多 workflow=不猜');
  assert.equal(findApprovalItem(ctx, '99'), null, '不在册=不冒充');
});

test('详情屏（pendingItems 命中）先出三块再出卡片与批闸动作', () => {
  const el = { innerHTML: '', isConnected: true, querySelector: () => null, querySelectorAll: () => [], addEventListener() {} };
  const ctx = ctxOf({ drafts: [draft], params: { id: 'draft|Workflow|global|gh-issue-trigger' } });
  globalThis.document = { querySelector: () => null, querySelectorAll: () => [] };
  globalThis.CSS = { escape: (s) => String(s) };
  globalThis.location = { hash: '#/approvals/x' };
  try {
    render(el, ctx);
    assert.match(el.innerHTML, /data-ap-three-blocks="draft"/, '三块区在渲染树内');
    assert.match(el.innerHTML, /① 审核什么[\s\S]*② 需要对话什么[\s\S]*③ 怎么决定/, '三块顺序正确');
    assert.match(el.innerHTML, /data-apdiff=/, '下方仍出同源 diff 判据');
    assert.match(el.innerHTML, /data-ap-approve=/, '下方仍出批闸动作');
  } finally {
    delete globalThis.document; delete globalThis.CSS; delete globalThis.location;
  }
});

test('收件箱兜底仍保留三块（口径不同不判空）', () => {
  const h = inboxDetailHtml({ class: 'ApprovalNeeded', kind: 'Workflow', scope: 'global', name: 'wf', digest: '风险=low' });
  assert.match(h, /① 审核什么/);
  assert.match(h, /② 需要对话什么/);
  assert.match(h, /③ 怎么决定/);
});
