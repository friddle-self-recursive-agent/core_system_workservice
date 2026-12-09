// issue370-draft-lines.test.mjs —— #370 Proposal/草稿正文分行结构 + 设计段非空校验：
// ① 多条需求逐条独立成行（1) 2) 3) 各起一行）、多条用户消息分段（空行）；
// ② 对话无设计产出=拒绝落稿并提示补设计（不落空稿）；
// ③ WorkflowDesign yaml requirements 同样套用分行。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  splitNumberedItems, requirementLinesOf, designTextOf,
  targetDraftContent, saveFinalizedDraft, draftLandingBlockReasonOf,
} from '../src/screens/chat-target.js';

test('#370 ① 编号连排需求切行：1) 2) 3) 各起一行', () => {
  const one = '1) 作用域梳理…… 2) 文档库三栏…… 3) ref 注入……';
  const out = splitNumberedItems(one);
  assert.match(out, /^1\) /);
  assert.match(out, /\n2\) /);
  assert.match(out, /\n3\) /);
  // 非编号连排=原样（不误切）
  assert.equal(splitNumberedItems('2026-12-08 交付 3) 批次'), '2026-12-08 交付 3) 批次');
});

test('#370 ① 多条用户消息各占一段（空行分隔）', () => {
  const out = requirementLinesOf(['第一条需求 1) a 2) b', '第二条需求']);
  assert.match(out, /\n\n第二条需求/);
  assert.match(out, /1\) a\n2\) b/);
});

test('#370 ② 设计段=助手正文；无助手正文=拒绝落稿（不落空稿）', () => {
  assert.equal(designTextOf(['方案 A', '方案 B 补充']), '方案 A\n\n方案 B 补充');
  const blocked = draftLandingBlockReasonOf([{ kind: 'user', text: '需求' }]);
  assert.match(String(blocked), /尚无设计产出/);
  const api = { saveDraft: async () => { throw new Error('不应触达写面'); } };
  return saveFinalizedDraft(api, { kind: 'Proposal', name: 'x' }, [{ kind: 'user', text: '需求' }], 'sc-1')
    .then((r) => {
      assert.equal(r.ok, false);
      assert.match(String(r.error), /尚无设计产出/);
      assert.equal(r.payload, null);
    });
});

test('#370 ③ 草稿正文：需求分行、设计段为助手正文非占位', () => {
  const nodes = [
    { kind: 'user', text: '1) 作用域梳理 2) 文档库三栏 3) ref 注入' },
    { kind: 'assistant', text: '设计：按三栏重排文档库，ref 注入按相关性取 Top-K。' },
  ];
  const content = targetDraftContent('Proposal', { kind: 'Proposal', scope: 'global', name: 'p1' }, nodes, 'sc-1');
  assert.match(content, /## 需求\n1\) 作用域梳理\n2\) 文档库三栏\n3\) ref 注入/);
  assert.match(content, /## 设计\/对话产出\n设计：按三栏重排文档库/);
  assert.doesNotMatch(content, /对话尚未产生设计说明/);
  const wf = targetDraftContent('WorkflowDesign', { kind: 'WorkflowDesign', scope: 'global', name: '' }, nodes, 'sc-1');
  assert.match(wf, /requirements: \|\n    1\) 作用域梳理\n    2\) 文档库三栏\n    3\) ref 注入/);
});
