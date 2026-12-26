/* issue8-approval-remark.test.mjs —— #8 审批批注面验收：
 * ① 批注必填判定（驳回恒必填；批准留空自动生成批注，不要求手写）；② 批注块 UI 锚
 * （textarea+驳回草稿按钮+内联提示）；③ LLM 生成提示词/助手文本提取纯函数；
 * ④ 批注落审批账：run 闸载荷 note、草稿 Apply reasonRef 批注携带、组判定批注同源；
 * ⑤ auto 档后端留痕锚（workflow:auto / 无草稿放行）。纯函数+源码锚直测。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  remarkRequired, remarkOfText, remarkValid, remarkBlockHtml,
  llmRemarkPrompt, assistantTextOf, approveReasonRefOf, APPROVE_EXEMPT_KEY,
} from '../src/screens/approval-remark.js';

const remarkSrc = readFileSync(new URL('../src/screens/approval-remark.js', import.meta.url), 'utf8');
const approvalsSrc = readFileSync(new URL('../src/screens/approvals.js', import.meta.url), 'utf8');
const advanceSrc = readFileSync(new URL('../../internal/workflow/advance.go', import.meta.url), 'utf8');
const runSrc = readFileSync(new URL('../../internal/workflow/start_run.go', import.meta.url), 'utf8');

test('#8 批注必填判定：驳回恒必填；批准留空走自动生成，不要求手写', () => {
  assert.equal(remarkRequired('reject', true), true, '驳回不受豁免影响');
  assert.equal(remarkRequired('approve', false), false, '批准留空自动生成批注');
  assert.equal(remarkRequired('approve', true), false, '批准不要求手写');
  assert.equal(remarkRequired('', false), true, '未知决策=按必填收敛');
});

test('#8 批注规整：trim + 500 字上限；空=无效', () => {
  assert.equal(remarkOfText('  理由  '), '理由');
  assert.equal(remarkOfText(Array.from({ length: 600 }, (_, i) => '字' + (i % 10)).join('')).length, 500);
  assert.equal(remarkValid('   '), false);
  assert.equal(remarkValid('x'), true);
});

test('#8 批注块 UI 锚：textarea + 驳回草稿按钮/批准无 LLM 按钮 + 内联提示槽', () => {
  const html = remarkBlockHtml('reject', '上下文');
  assert.match(html, /data-ap-remark/, '批注输入锚');
  assert.match(html, /data-ap-remark-llm/, '驳回草稿按钮锚');
  assert.match(html, /data-ap-remark-hint/, '内联提示槽');
  assert.match(html, /data-ap-remark-ctx="上下文"/, '判定上下文随输入框携带（LLM 生成用）');
  assert.match(html, /\*/, '驳回必填星标');
  const approve = remarkBlockHtml('approve', '上下文');
  assert.match(approve, /data-ap-remark/, '批准批注输入锚');
  assert.doesNotMatch(approve, /data-ap-remark-llm/, '批准不再渲染独立 LLM 按钮');
  assert.doesNotMatch(approve, /kx-color-var-danger/, '批准无必填星标');
  assert.match(approve, /留空将自动生成批注并提交批准/, '留空自动生成提示在场');
});

test('#8 LLM 生成：提示词含判定词与上下文；助手文本提取取末条 assistant/message', () => {
  const p = llmRemarkPrompt('reject', 'Workflow/x · digest=无实际变更');
  assert.match(p, /驳回/);
  assert.match(p, /digest=无实际变更/);
  assert.match(p, /不编造/, '禁止编造形态在场');
  const text = assistantTextOf({ events: [
    { type: 'user/message', data: {} },
    { type: 'assistant/message', data: { message: { content: [{ type: 'text', text: '判定理由草稿' }] } } },
  ] });
  assert.equal(text, '判定理由草稿');
  assert.equal(assistantTextOf({ events: [] }), '');
});

test('#8 批注落审批账：run 闸载荷 note；草稿 Apply reasonRef 携批注；组判定批注同源', () => {
  assert.equal(approveReasonRefOf('无草稿放行，digest 已核对'), 'console:approve · 批注：无草稿放行，digest 已核对');
  assert.equal(approveReasonRefOf('  '), 'console:approve', '豁免空批注=既有形态不变');
  assert.match(approvalsSrc, /payload\.note = decisionNote/, '单卡判定批注随载荷上行');
  assert.match(approvalsSrc, /if \(note\) payload\.note = String\(note\)/, '组判定批注随载荷上行');
  assert.match(approvalsSrc, /reasonRef: approveReasonRefOf\(remarkRes\.note\)/, '草稿 Apply 批注入 reasonRef（审批账）');
  assert.match(approvalsSrc, /batchDecision\(ctx, members, grant, rm\.note\)/, '组判定传批注');
});

test('#8 判定确认弹窗换用 remarkConfirmModal（空批注不关闭、内联提示），旧裸 confirm 判定面清零', () => {
  assert.match(approvalsSrc, /remarkConfirmModal/, '判定确认=带批注弹窗');
  const gateCall = approvalsSrc.slice(approvalsSrc.indexOf('async function pubGateDecision'));
  assert.ok(gateCall.includes('remarkConfirmModal'), 'run 闸判定走批注弹窗');
  assert.match(remarkSrc, /批注必填——请填写判定理由后再提交/, '空批注内联提示词');
  assert.match(remarkSrc, /return; \/\/ 不关闭弹窗（空批注禁止提交）/, '空批注禁止提交（不关闭）');
});

test('#8 auto 档后端留痕锚：workflow:auto / 无草稿放行（advance 与受理首步双落点）', () => {
  assert.match(advanceSrc, /workflow:auto/, 'advance 落点 Actor=workflow:auto');
  assert.match(advanceSrc, /无草稿放行/, '判定理由=无草稿放行');
  assert.match(runSrc, /workflow:auto/, '受理首步落点 Actor=workflow:auto');
  assert.match(runSrc, /无草稿放行/, '受理首步判定理由=无草稿放行');
  assert.match(remarkSrc, /APPROVE_EXEMPT_KEY/, '豁免配置键在场');
});
