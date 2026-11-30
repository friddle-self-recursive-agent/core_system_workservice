/* w8_involved_refs.test.mjs —— run 涉及锚 chip 链接纪律（不造不可达链接）。
 * 权威：#142 假 tab 同族——obj 链接只对快照在册 kind；Repository/<repo>#<n> 溯源伪锚
 * （fanout/judge 内部词形，Repository 不在 scheme 注册）恒纯文本，'#' 不进路由。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { involvedRefsHtml } from '../src/screens/workflows.js';

test('在册 kind 且名字无 # → 真 obj 链接', () => {
  const kinds = new Set(['Workflow']);
  const html = involvedRefsHtml('Workflow/global/gh-issue-trigger', kinds, (k) => k);
  assert.match(html, /data-go="obj\/Workflow\/global\/gh-issue-trigger"/);
  assert.doesNotMatch(html, /不可跳转/);
});

test('Repository/<repo>#<n> 溯源伪锚 → 纯文本 chip，零 data-go（修复点：#15 点击 obj 空页）', () => {
  const html = involvedRefsHtml('Repository/global/core_system_workservice#15', new Set(['Workflow']), (k) => k);
  assert.ok(!html.includes('data-go='), '伪锚不得造 obj 链接: ' + html);
  assert.match(html, /溯源锚/);
  assert.match(html, /core_system_workservice#15/);
});

test('kind 不在册（即便无 #）→ 纯文本 chip', () => {
  const html = involvedRefsHtml('TaskScheduler/global/t1', new Set(['Workflow']), (k) => k);
  assert.ok(!html.includes('data-go='));
});

test('多锚混合：在册真链接 + 伪锚纯文本共存', () => {
  const kinds = new Set(['Issue']);
  const html = involvedRefsHtml('Issue/global/x-1, Repository/global/r#7', kinds, (k) => k);
  assert.match(html, /data-go="obj\/Issue\/global\/x-1"/);
  assert.equal(html.split('data-go=').length - 1, 1);
});

test('空 involved → 空串（不渲染涉及行）', () => {
  assert.equal(involvedRefsHtml('', new Set(['Workflow']), (k) => k), '');
});
