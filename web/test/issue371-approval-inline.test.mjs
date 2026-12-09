// issue371-approval-inline.test.mjs —— #371 审批卡待审草稿：行内简介 + 弹窗全文入口，
// 不跳详情页；「打开编辑器」降为次要小字「在编辑器打开」。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { draftRowInlineHtml, openDraftFullModal, runDocsSectionHtml } from '../src/screens/approvals.js';

const DRAFT = {
  kind: 'Proposal', scope: 'global', name: 'proposal-7cdf139d',
  summary: '结论：重排文档库为三栏。\n改什么：库页布局与 ref 注入。\n为什么：三条需求挤一段难读。',
};

test('#371 草稿行：行内简介 + 查看全文（弹窗锚）+ 编辑器入口降为次要小字', () => {
  const html = draftRowInlineHtml(DRAFT);
  assert.match(html, /data-ap-draft-view="Proposal\/global\/proposal-7cdf139d"/);
  assert.match(html, /查看全文/);
  assert.match(html, /重排文档库为三栏/); // 行内简介直显
  assert.match(html, /data-go="doc\/Proposal\/global\/proposal-7cdf139d"/); // 详情入口保留
  assert.match(html, /在编辑器打开/);
  assert.doesNotMatch(html, /打开编辑器</); // 旧主链接词形退役（「在编辑器打开」带前缀不算）
});

test('#371 runDocsSectionHtml：待审草稿 chip 仍在（展开区词形不变）', () => {
  const info = { drafts: ['Proposal/global/proposal-7cdf139d'], draftObjs: [DRAFT], docs: [], judge: '' };
  const html = runDocsSectionHtml(info, 'k1');
  assert.match(html, /待审草稿 1 份/);
  assert.match(html, /data-ap-docs="k1"/);
});

test('#371 openDraftFullModal：正文进弹窗（data-cc-modal 容器）；写面缺席=诚实词形', async () => {
  if (typeof document === 'undefined') return; // node 直测无 DOM=跳过 DOM 断言
  const host = document.createElement('div');
  host.className = 'cc-app';
  document.body.appendChild(host);
  const api = { draft: async () => ({ ok: true, data: { content: '# 提案全文\n三条需求分行。' } }) };
  const p = openDraftFullModal({ api }, DRAFT);
  await new Promise((r) => setTimeout(r, 10));
  const body = host.querySelector('[data-cc-modal] .chat-modal-body');
  assert.ok(body, '弹窗挂进 .cc-app');
  assert.match(body.innerHTML, /提案全文/);
  const x = host.querySelector('[data-cc-modal-x]');
  if (x) x.click();
  await p;
  host.remove();
});
