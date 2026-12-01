// issue180-ledger.test.mjs —— 已决记录升级纯逻辑（#180）：过滤/翻页/统计/只读详情字段。
import test from 'node:test';
import assert from 'node:assert/strict';
import {
  LEDGER_PAGE_SIZE,
  ledgerDecisions,
  ledgerDecisionOf,
  ledgerFilterRows,
  ledgerPageRows,
  ledgerPageCount,
  ledgerStatsOf,
  ledgerDetailFields,
} from '../src/screens/approvals.js';

const rows = [
  { approvalId: 'a1', ts: '2026-12-01T06:00:00Z', obj: 'Workflow/global/w1', decision: 'granted', judgedBy: 'human:friddle', rv: 7 },
  { approvalId: 'a2', ts: '2026-12-01T05:00:00Z', obj: 'Workflow/global/w2', decision: 'rejected', judgedBy: 'agent:judge', rv: 0 },
];

test('ledgerDecisionOf：闭合集归一（闭合集外回落全部）', () => {
  assert.deepEqual(ledgerDecisions(), ['', 'granted', 'rejected']);
  assert.equal(ledgerDecisionOf('granted'), 'granted');
  assert.equal(ledgerDecisionOf('bogus'), '');
  assert.equal(ledgerDecisionOf(null), '');
});

test('ledgerFilterRows：按判定过滤 + 全部不过滤', () => {
  assert.equal(ledgerFilterRows(rows, 'granted').length, 1);
  assert.equal(ledgerFilterRows(rows, 'rejected')[0].approvalId, 'a2');
  assert.equal(ledgerFilterRows(rows, '').length, 2);
  assert.equal(ledgerFilterRows(null, '').length, 0);
});

test('ledgerPageRows/Count：窗口与页数（越界=空页不回卷）', () => {
  assert.equal(LEDGER_PAGE_SIZE, 20);
  const many = Array.from({ length: 45 }, (_, i) => ({ approvalId: 'x' + i }));
  assert.equal(ledgerPageRows(many, 0, 20).length, 20);
  assert.equal(ledgerPageRows(many, 2, 20).length, 5);
  assert.equal(ledgerPageRows(many, 3, 20).length, 0); // 越界=空页
  assert.equal(ledgerPageCount(many, 20), 3);
  assert.equal(ledgerPageCount([], 20), 1); // 零行恒 1 页
});

test('ledgerStatsOf：服务端统计优先，缺席回退行集计数', () => {
  const s = ledgerStatsOf({ granted: 30, rejected: 12 }, rows, '');
  assert.deepEqual(s, { granted: 30, rejected: 12, shown: 2 });
  const s2 = ledgerStatsOf(null, rows, 'granted');
  assert.deepEqual(s2, { granted: 1, rejected: 1, shown: 1 });
});

test('ledgerDetailFields：账面全字段只读投影（缺席=—不空白）', () => {
  const f = ledgerDetailFields(rows[0]);
  const kv = Object.fromEntries(f);
  assert.equal(kv['判定流水'], 'a1');
  assert.equal(kv['rv'], 'r7');
  assert.equal(kv['reasonRef'], '—');
  assert.equal(ledgerDetailFields(null).filter((x) => x[0] !== '判定主体').every((x) => x[1] === '—'), true) // 判定主体缺省 anonymous;
});
