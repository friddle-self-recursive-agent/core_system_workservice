/* chat-m3-chain.test.mjs —— #451 chat M3 下游链进展锚（纯函数直测）：缺席段显式等待，
 * 结论只取 needs-code-update|no-code-impact 两值，devops 链接只在「需要+子 run 在册」时出现。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { setLocale } from '../src/core/i18n.js';
import { normalizeChainAnchor, chainAnchorHtml } from '../src/screens/chat-m3-chain.js';

setLocale('zh');

test('normalizeChainAnchor：DocApplied 在册→analyzing，结论缺席不编造', () => {
  const m = normalizeChainAnchor(
    [{ type: 'DocApplied', ts: '2026-12-10T09:00:00Z' }],
    [{ workflow: 'doc-update-loop', run: 32041 }],
    '#/designdoc/core_design/rule/rule_eng.md');
  assert.equal(m.applied, true);
  assert.equal(m.analyzing, true);
  assert.equal(m.verdict, '');
  assert.equal(m.loopRun, '32041');
  assert.equal(m.devHref, '');
});

test('结论 needs-code-update + devops 子 run → 深链出现', () => {
  const m = normalizeChainAnchor(
    [{ type: 'DocApplied', ts: '2026-12-10T09:00:00Z' },
     { type: 'CodeDiffReport', decision: 'needs-code-update' }],
    [{ workflow: 'doc-update-loop', run: 1 }, { workflow: 'builtin-devops-core', run: 451 }], '');
  assert.equal(m.verdict, 'needs-code-update');
  assert.ok(m.devHref.includes('451'));
  const html = chainAnchorHtml(m);
  assert.match(html, /需要更新代码/);
  assert.match(html, /builtin-devops-core/);
});

test('结论 no-code-impact → 归档注记，零 devops 链接', () => {
  const m = normalizeChainAnchor(
    [{ type: 'CodeDiffReport', decision: 'no-code-impact' }],
    [{ workflow: 'builtin-devops-core', run: 451 }], '');
  assert.equal(m.verdict, 'no-code-impact');
  assert.equal(m.devHref, '');
  assert.match(chainAnchorHtml(m), /归档注记/);
});

test('缺席/野结论 → 等待词形，不冒充完成', () => {
  const m = normalizeChainAnchor([{ type: 'CodeDiffReport', decision: 'maybe' }], [], '');
  assert.equal(m.verdict, '');
  const html = chainAnchorHtml(m);
  assert.match(html, /等待/);
  assert.doesNotMatch(html, /需要更新代码/);
  assert.equal(chainAnchorHtml({ present: false }), '');
});
