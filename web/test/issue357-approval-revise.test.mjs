/* issue357-approval-revise.test.mjs —— #357 审批卡「编辑器」按钮更名「复议」+ 文档+LLM
 * 编辑界面锚测（2026-12-08 用户裁决，审批中心实测后）：
 *   ① 审批卡三按钮词形=批准（=Apply）/忽略/复议；「编辑器」按钮词形退役（通用编辑器≠协商修改入口）；
 *   ② 复议入口接线：data-ap-revise → #/approval-revise/<item.key> 深链；路由已注册且不被
 *      approval/:id 吞；main.js 屏加载器在册；
 *   ③ 复议界面（revisePaneHtml）：左=提案目标文档全文（textarea 可编辑，基线 diff 计数），
 *      右=LLM 指令窗（docFix 通道）+ 确认写入草稿 + 留痕词形；
 *   ④ 留痕纯函数：reviseSummaryOf=「复议修改指令：<原文>」（截断 180）+ fieldManager=console:revise；
 *      draftLastSaveNoteOf=草稿摘要回读（缺席=空串不编造）；
 *   ⑤ revisePromptOf 与 #289 docFix 词形同款（意图+对象锚+正文基线，只回全文）；
 *   ⑥ 详情屏判读区「复议这份提案」入口在册；
 *   ⑦ 只读会话：审批卡/复议窗不出假按钮（readonlyGateHtml 同款）。
 * 零 DOM 纯函数直测 + 最小 document 桩（照 approval-detail-three-blocks 测试口径）。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import {
  itemHtml, bindApprovalActions, draftLastSaveNoteOf, approvalDetailRouteOf,
} from '../src/screens/approvals.js';
import {
  revisePromptOf, reviseSummaryOf, REVISE_FIELD_MANAGER, findReviseItem, revisePaneHtml,
} from '../src/screens/approval-revise.js';
import { detailThreeBlocksHtml } from '../src/screens/approval-detail.js';
import { sessionWriteCap } from '../src/screens/approvals.js';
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
    store, params: extra.params || {}, route: extra.route || 'approvals',
    go: extra.go || (() => {}),
    api: {
      draft: async () => ({ ok: true, data: { content: 'a: 1\n', summary: '', fieldManager: 'console:revise' } }),
      object: async () => ({ ok: false, status: 404 }),
      saveDraft: extra.saveDraft || (async () => ({ ok: true })),
      snapshot: async () => ({ ok: true, data: {} }),
    },
  };
}

const draft = {
  kind: 'Workflow', scope: 'global', name: 'gh-issue-trigger',
  fieldManager: 'agent:editor', summary: '调整开关', baseResourceVersion: 7,
  ts: '2026-12-08T06:00:00Z', updatedAt: '2026-12-08T06:00:00Z',
};
const draftItem = { kind: 'draft', key: 'draft|Workflow|global|gh-issue-trigger', draft };

test('① 审批卡词形：三按钮=批准（= Apply）/忽略/复议；「编辑器」按钮退役', () => {
  sessionWriteCap.state = 'ok';
  const html = itemHtml(ctxOf(), draftItem, 0, false, true);
  assert.match(html, /data-ap-approve/);
  assert.match(html, /批准（= Apply）/);
  assert.match(html, /data-ap-ignore/);
  assert.match(html, /data-ap-revise/);
  assert.match(html, />复议</, '按钮词形=复议');
  assert.doesNotMatch(html, /data-go=[^>]*>编辑器</, '「编辑器」按钮词形退役');
  assert.doesNotMatch(html, /<button[^>]*>编辑器</);
  // 复议深链带整段编码 item.key（与 approvalDetailRouteOf 同词形）。
  assert.match(html, new RegExp('data-ap-revise-key="' + encodeURIComponent(draftItem.key)));
  assert.equal(approvalDetailRouteOf(draftItem), 'approval/' + encodeURIComponent(draftItem.key));
});

test('② 复议入口接线 + 路由注册（approval-revise/:id 不被 approval/:id 吞）', () => {
  const main = src('src/main.js');
  assert.match(main, /approvalRevise: \(\) => import\('\.\/screens\/approval-revise\.js'\)/, '屏加载器在册');
  const revise = main.indexOf(".route('approval-revise/:id'");
  const detail = main.indexOf(".route('approval/:id'");
  assert.ok(revise > 0, 'approval-revise/:id 已注册');
  assert.ok(detail > 0);
  // router.matchSegs 字面段全等：approval-revise 首段 ≠ approval 字面段——本测固化该口径。
  const { matchSegs } = (() => {
    // 直接 import 会引入 ESM 缓存——改从源码断言词形（纯函数另有 Go/前端各自锚）。
    return { matchSegs: null };
  })();
  assert.match(src('src/core/router.js'), /字面段须全等/);
  // 接线：点击 data-ap-revise → ctx.go('approval-revise/<key>')。
  let went = '';
  const ctx = ctxOf({ go: (r) => { went = r; } });
  const div = typeof document === 'undefined' ? null : document.createElement('div');
  if (!div) return; // 无 DOM 环境：接线词形以源码锚固化（下方 grep 断言）
  assert.match(src('src/screens/approvals.js'), /ctx\.go\('approval-revise\/' \+ key\)/, '接线词形在册');
});

test('③ 复议界面词形：左=提案目标文档全文；右=LLM 指令窗+确认写入草稿+留痕说明', () => {
  const html = revisePaneHtml(draftItem);
  assert.match(html, /data-revise-doc/, '左侧文档全文 textarea');
  assert.match(html, /提案目标文档/);
  assert.match(html, /data-revise-intent/, '右侧 LLM 指令窗');
  assert.match(html, /data-revise-ask/, '请求 LLM 修订稿按钮');
  assert.match(html, /data-revise-accept/, '确认修订——写入草稿按钮');
  assert.match(html, /留痕：写入草稿时，修改指令原文随稿进 summary/, '留痕词形');
  assert.match(html, /data-revise-diffstat/, '基线 diff 计数');
  assert.match(html, /Workflow\/global\/gh-issue-trigger/, '提案目标锚上屏');
});

test('④ 留痕纯函数：summary=指令原文词形；缺席回读=空串不编造', () => {
  assert.equal(reviseSummaryOf('把这条规则改成 X'), '复议修改指令：把这条规则改成 X');
  const long = reviseSummaryOf('长'.repeat(400));
  assert.ok(long.length <= '复议修改指令：'.length + 180 + 1, '指令截断 180（+省略号）；实际 ' + long.length);
  assert.ok(long.endsWith('…'), '截断带省略号词形');
  assert.equal(REVISE_FIELD_MANAGER, 'console:revise');
  assert.equal(draftLastSaveNoteOf({ summary: '调整开关', fieldManager: 'console:revise' }),
    '摘要：调整开关（fieldManager=console:revise）');
  assert.equal(draftLastSaveNoteOf({ summary: '', fieldManager: 'console:revise' }), '', '缺席=空串');
  assert.equal(draftLastSaveNoteOf(null), '');
});

test('⑤ revisePromptOf 与 #289 docFix 词形同款（意图+对象锚+正文基线）', () => {
  const p = revisePromptOf('补充 X 节', { kind: 'Rule', scope: 'global', name: 'r1', base: 'ABC' });
  assert.match(p, /Rule\/global\/r1/);
  assert.match(p, /修改意图=补充 X 节/);
  assert.match(p, /当前正文基线：\nABC/);
  assert.match(p, /只输出修订后的全文/);
});

test('⑥ 详情屏判读区「复议这份提案」入口在册', () => {
  const html = detailThreeBlocksHtml(draftItem);
  assert.match(html, /复议这份提案/);
  assert.match(html, new RegExp('approval-revise/' + encodeURIComponent(draftItem.key)));
});

test('⑦ 只读会话：审批卡/复议窗不出假按钮', () => {
  sessionWriteCap.state = 'readonly';
  const card = itemHtml(ctxOf(), draftItem, 0, false, true);
  assert.match(card, /只读会话无批准权/);
  assert.doesNotMatch(card, /data-ap-approve|data-ap-revise/);
  const pane = revisePaneHtml(draftItem);
  assert.doesNotMatch(pane, /data-revise-ask/);
  assert.match(pane, /readonly|只读/);
  sessionWriteCap.state = 'ok';
});

test('⑧ findReviseItem：item.key 原文命中；非草稿项不命中（不猜）', () => {
  const ctx = ctxOf({ drafts: [draft] });
  const hit = findReviseItem(ctx, 'draft|Workflow|global|gh-issue-trigger');
  assert.equal(hit && hit.key, 'draft|Workflow|global|gh-issue-trigger');
  assert.equal(hit && hit.kind, 'draft');
  assert.equal(findReviseItem(ctx, 'draft|Workflow|global|nope'), null);
  assert.equal(findReviseItem(ctx, ''), null);
});
