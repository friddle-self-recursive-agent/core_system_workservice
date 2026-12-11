/* issue12-docchat-draft.test.mjs —— #12 对话修改 designdoc 链路修复验收：
 * ① 助手出稿必落草稿（doc-edits 通路，回退 design-docs/draft；失败 toast 不静默）；
 * ② 「对比并 Apply」预览计数=真实变更块数（旧链路 hunks.length 恒 undefined→「undefined 处变更」）；
 * ③ 差异为空=Apply 禁用（不渲染空 diff 也不可执行）；
 * ④ designdoc-edit 注入 draftDoc 锚 + Apply 改走 fromDraft（草稿缓存为准，不携 content）。
 * 纯函数 + 源码锚直测——零浏览器依赖。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { docEditDraftBody } from '../src/screens/doc-chat.js';

setLocaleZh();
function setLocaleZh() { /* 词形默认 zh */ }

const docChatSrc = readFileSync(new URL('../src/screens/doc-chat.js', import.meta.url), 'utf8');
const ddEditSrc = readFileSync(new URL('../src/screens/designdoc-edit.js', import.meta.url), 'utf8');

test('#12 docEditDraftBody：设计文档锚+助手全文 → doc-edits 载荷；缺席/空=null 不落', () => {
  const body = docEditDraftBody({ repo: 'core_design', path: 'core_design/systems/x/a.md' }, '# 新正文\n');
  assert.ok(body, '设计文档锚必产出载荷');
  assert.equal(body.repo, 'core_design');
  assert.equal(body.path, 'core_design/systems/x/a.md');
  assert.equal(body.action, 'edit');
  assert.match(body.content, /# 新正文/);
  assert.ok(body.summary, 'summary 在场（人可据摘要改稿）');
  assert.equal(docEditDraftBody(null, '# x'), null, '无锚=不落');
  assert.equal(docEditDraftBody({ repo: 'r', path: 'p' }, '   '), null, '空正文=不落');
  assert.equal(docEditDraftBody({ repo: '', path: 'p' }, '# x'), null, 'repo 缺=不落');
});

test('#12 预览计数=真实变更块数：hunksOf(...) || 0，旧 hunks.length（undefined 病根）清零', () => {
  assert.ok(!/hunks\.length/.test(docChatSrc), '不得再读数组 length（数字上读=undefined 漏进界面）');
  assert.match(docChatSrc, /hunksOf\(diffLines\(current, modified\)\) \|\| 0/, '计数必须兜底为 0');
  assert.match(docChatSrc, /applyDisabled/, '空差异=禁用词锚在场');
  assert.match(docChatSrc, /data-dc-apply' \+ \(applyDisabled \? ' disabled/, '空差异时 Apply 按钮 disabled');
});

test('#12 出稿自动落草稿：refresh 后调 stageDraft；通路=POST doc-edits，回退 design-docs/draft', () => {
  assert.match(docChatSrc, /void stageDraft\(\)\.catch/, 'refresh 后自动落草稿');
  assert.match(docChatSrc, /\/doc-edits/, 'doc-edits 通路在场');
  assert.match(docChatSrc, /v1\/design-docs\/draft/, '回退通路（design-docs/draft）在场');
  assert.match(docChatSrc, /method: 'POST'/, '落草稿=POST');
  assert.match(docChatSrc, /toast\(word, 'error'\)/, '落草稿失败显式报错（不静默）');
  assert.match(docChatSrc, /const staged = await stageDraft\(\)/, 'Apply 前先确保草稿已落');
  assert.match(docChatSrc, /if \(staged === 'error'\) return;/, '落稿失败不得继续 Apply');
});

test('#12 designdoc-edit：注入 draftDoc 锚；applyModified 改走 fromDraft（不携 content）', () => {
  assert.match(ddEditSrc, /draftDoc: \{ repo, path \}/, '草稿锚随面板注入');
  const mm = ddEditSrc.match(/applyModified: \(\) => ctx\.api\.request\('v1\/design-docs\/apply'[\s\S]*?\}\),/);
  assert.ok(mm, 'applyModified 在场');
  assert.match(mm[0], /fromDraft: true/, 'Apply=fromDraft（草稿缓存为准）');
  assert.ok(!/content: modified/.test(mm[0]), 'fromDraft 不得携 content（后端 400 拒绝）');
  assert.match(mm[0], /baseSha/, 'baseSha 乐观锁保留');
});
