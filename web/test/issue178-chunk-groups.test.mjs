/* issue178-chunk-groups.test.mjs —— #178 sessionctx 相关性展示按 docType 分组机械回归：
 * 组=kind 聚合、组头 kind+最高分、组内 score 标注降序；平铺列表退役。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { chunkGroupsOf, chunkGroupsHtml } from '../src/screens/sessionctx.js';

const chunks = [
  { kind: 'Workflow', scope: 'global', name: 'w1', score: 42, why: '' },
  { kind: 'Rule', scope: 'global', name: 'r1', score: 88, why: '关键词命中' },
  { kind: 'Rule', scope: 'global', name: 'r2', score: 61, why: '' },
  { kind: 'Workflow', scope: 'global', name: 'w2', score: 75, why: '' },
];

test('#178 分组：kind 聚合、组内 score 降序、组头最高分', () => {
  const gs = chunkGroupsOf(chunks);
  assert.deepEqual(gs.map((g) => g.kind), ['Rule', 'Workflow'], '按最高分降序排组');
  const rule = gs.find((g) => g.kind === 'Rule');
  assert.equal(rule.top, 88, '组头=组内最高分');
  assert.deepEqual(rule.rows.map((r) => r.name), ['r1', 'r2'], '组内降序');
  assert.deepEqual(gs.find((g) => g.kind === 'Workflow').rows.map((r) => r.name), ['w2', 'w1']);
  assert.deepEqual(chunkGroupsOf([]), [], '空=空集不编造');
  const odd = chunkGroupsOf([{ kind: '', name: 'x', score: 5 }]);
  assert.equal(odd[0].kind, '其他', '无 kind=归「其他」组不丢行');
});

test('#178 分组渲染：可折叠组头带最高分+条数；行带「相关性 N」标注；单条组不折叠', () => {
  const html = chunkGroupsHtml(chunkGroupsOf(chunks));
  assert.match(html, /data-chunk-kind="Rule"/, '分组折叠锚在场');
  assert.match(html, /相关性 88/, '组头最高分标注');
  assert.match(html, /2 条/, '组内条数在场');
  assert.match(html, /相关性 42/, '行级相关性数值在场');
  assert.match(html, /data-go="obj\/Workflow\/global\/w1"/, '对象深链保留');
  const single = chunkGroupsHtml(chunkGroupsOf([{ kind: 'Doc', scope: 'global', name: 'd1', score: 70, why: '' }]));
  assert.ok(!single.includes('<details'), '单条组不折叠');
});
