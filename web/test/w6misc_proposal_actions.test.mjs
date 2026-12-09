/* w6misc_proposal_actions.test.mjs —— 批次6 / #89 提案屏终态动作收口验收：
 * ①approved/rejected/landed 零「去审批」按钮（#/proposals 与 #/prop/:name 同源）；
 * ②终态词+时间（显式收口时刻/创建时刻/诚实「时间未知」）；
 * ③submitted/pending 待审仍在册按钮；④状态缺席/空白诚实零按钮。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { render, proposalActionHtml, proposalTimeHtml } from '../src/screens/misc.js';
import { setLocale } from '../src/core/i18n.js';

function htmlOf(rows, params = {}) {
  const el = {
    innerHTML: '',
    querySelectorAll() { return []; },
    querySelector() { return null; },
  };
  setLocale('zh');
  render(el, { route: 'proposals', params, store: { proposals: () => rows } });
  return el.innerHTML;
}

const noApprovalEntry = (html) => {
  assert.doesNotMatch(html, /去审批/, '终态/未知态不得渲染去审批');
  assert.doesNotMatch(html, /data-go="approvals(?:\/|")/, '终态/未知态不得挂审批路由');
};

test('w6misc #89 ①：approved/rejected/landed 终态零审批按钮，只出终态词', () => {
  const html = htmlOf([
    { name: 'p-approved', title: '已批提案', status: 'approved' },
    { name: 'p-rejected', title: '被驳提案', status: 'rejected' },
    { name: 'p-landed', title: '已落地提案', status: 'landed' },
  ]);
  noApprovalEntry(html);
  assert.match(html, /已批准/, 'approved 出终态词');
  assert.match(html, /已驳回/, 'rejected 出终态词');
  assert.match(html, /已落地/, 'landed 出终态词');
  assert.doesNotMatch(html, /状态未知/, '已知终态不冒充状态缺席');
});

test('w6misc #89 ①-b：详情屏 #/prop/:name 同款收口（同一 renderer）', () => {
  const html = htmlOf([{ name: 'p-detail', status: 'approved' }], { name: 'p-detail' });
  assert.match(html, /data-prop-focused="1"/, '详情屏确实走到聚焦卡');
  noApprovalEntry(html);
  assert.match(html, /已批准/);
});

test('w6misc #89 ②：显式收口时刻出相对时间+原时刻标题，不拿创建时刻冒充', () => {
  const decidedAt = new Date(Date.now() - 3 * 3600 * 1000).toISOString();
  const html = htmlOf([{ name: 'p-timed', status: 'approved', decidedAt }]);
  assert.match(html, /已批准/);
  // #433：title=绝对时刻（可核验），正文=相对时间；datetime 属性携 ISO 原值。
  assert.ok(html.includes('datetime="' + decidedAt + '"'), 'ISO 时刻在 datetime 可核验');
  assert.ok(!html.includes('title="' + decidedAt + '"'), 'title 不再裸放原串——投影绝对时刻');
  assert.match(html, /[smhd] 前/, '相对时间在场');
  assert.doesNotMatch(html, /创建 /, '显式收口时刻不标创建');

  const createdHtml = htmlOf([{ name: 'p-created', status: 'landed', createdAt: decidedAt }]);
  assert.match(createdHtml, /创建 /, '只有创建时刻时如实标注创建');
  assert.match(createdHtml, /[smhd] 前/);
  assert.doesNotMatch(createdHtml, /时间未知/, '有时刻不报未知');
});

test('w6misc #89 ②-b：终态无时刻=诚实「时间未知」，不编造时间', () => {
  const html = htmlOf([{ name: 'p-untimed', status: 'rejected' }]);
  assert.match(html, /已驳回/);
  assert.match(html, /时间未知/, '时刻缺席显式声明');
  assert.doesNotMatch(html, /title=/, '无时刻不伪造 title');
  noApprovalEntry(html);
  assert.match(proposalTimeHtml(null), /时间未知/, '纯函数空输入同样诚实');
});

test('w6misc #89 ③：submitted/pending 仍在册「去审批」并携带提案锚', () => {
  const html = htmlOf([{ name: 'p-sub', status: 'submitted' }, { name: 'p-pend', status: 'pending' }]);
  assert.match(html, /data-go="approvals\/p-sub"/, 'submitted 有锚按钮');
  assert.match(html, /data-go="approvals\/p-pend"/, 'pending 兼容别名有锚按钮');
  assert.equal((html.match(/去审批/g) || []).length, 2, '仅两条待审出按钮');

  const detail = htmlOf([{ name: 'p-sub', status: 'submitted' }], { name: 'p-sub' });
  assert.match(detail, /data-go="approvals\/p-sub"/, '详情屏待审按钮仍在');
});

test('w6misc #89 ④：状态缺席/空串/空白诚实零按钮，仍保留「未声明」', () => {
  const rows = [
    { name: 'p-none' },
    { name: 'p-empty', status: '' },
    { name: 'p-blank', status: '   ' },
  ];
  const html = htmlOf(rows);
  noApprovalEntry(html);
  assert.equal((html.match(/状态未知，不提供审批入口/g) || []).length, 3, '三条各出诚实空态');
  assert.equal((html.match(/未声明/g) || []).length, 3, '状态 chip 仍显式未声明');
  assert.doesNotMatch(html, /已批准|已驳回|已落地/, '未知态不冒充终态');
});

test('w6misc #89 ④-b：已知非待审态（draft）不冒充待审也不冒充状态未知', () => {
  const html = htmlOf([{ name: 'p-draft', status: 'draft' }]);
  noApprovalEntry(html);
  assert.match(html, /当前状态不提供审批入口/);
  assert.doesNotMatch(html, /状态未知/, 'draft 是已知状态');
});

test('w6misc #89 ⑤：纯函数大小写兼容，空输入零按钮', () => {
  assert.match(proposalActionHtml({ name: 'p', status: 'APPROVED' }), /已批准/, '大写状态仍按终态收口');
  assert.match(proposalActionHtml({ name: 'p', status: ' Submitted ' }), /去审批/, '空白包裹仍识别待审');
  noApprovalEntry(proposalActionHtml(null));
  assert.match(proposalActionHtml(null), /状态未知，不提供审批入口/);
});
