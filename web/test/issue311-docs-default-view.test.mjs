// issue311-docs-default-view.test.mjs —— #311 文档库默认视图与过滤对齐对象实况机械单测：
//   ① 默认视图=全量列出（category 缺省=全部；global+运行时+全部组合能列出实有对象）；
//   ② 类型计数与主区命中同源同口径（0 篇 + 「已有文档对象」不再同时出现）；
//   ③ 分类 chip 带池计数（design/runtime/all 与 categoryCounts 同源）；
//   ④ 零命中空态给逐维命中数（放宽哪一维可见几条），不再只有一句建议。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  docsFilterDefaults, docsFacets, docsSystemOf, filterDocs, docsFilterBarHtml, docsEmptyHtml,
} from '../src/screens/misc.js';
import { categoryCounts } from '../src/screens/tags.js';

const cats = new Map([['goal', 'design'], ['driftreport', 'runtime'], ['workflow', 'runtime']]);
const objs = [
  { kind: 'Goal', scope: 'systems/core', name: 'core-goal', rv: 3 },
  { kind: 'DriftReport', scope: 'systems/core', name: 'core-drift', rv: 2 },
  { kind: 'Workflow', scope: 'global', name: 'gh-issue-trigger', rv: 5 },
];
const ctx = { store: { get: () => null, cachedDoc: () => null } };
const deps = { cats, systemOf: (o) => docsSystemOf(o, ctx), tagsOf: () => [] };

test('#311 ① 默认视图=全部：四维缺省组合列出全量对象（含 global 运行时对象）', () => {
  const f = docsFilterDefaults();
  assert.equal(f.category, '', '缺省分类=全部');
  const rows = filterDocs(objs, Object.assign({}, f, { scope: '' }), deps);
  assert.equal(rows.length, 3, '默认组合全量命中（不再被 design 缺省收窄成空）');
  // 用户实证组合：global + 运行时 + 全部 → 列出 Workflow 实有对象
  const hit = filterDocs(objs, { scope: 'global', category: 'runtime' }, deps);
  assert.deepEqual(hit.map((o) => o.name), ['gh-issue-trigger']);
});

test('#311 ②③ 计数同源：分类 chip 池计数与 categoryCounts 一致', () => {
  const counts = categoryCounts(objs, cats);
  assert.deepEqual(counts, { design: 1, runtime: 2 });
  const facets = docsFacets(objs, ctx);
  facets.catCounts = Object.assign({ all: objs.length }, counts);
  const html = docsFilterBarHtml(facets, docsFilterDefaults(), ['Goal', 'DriftReport', 'Workflow']);
  assert.match(html, /data-docs-category="">全部 3</, '全部 chip 带池计数');
  assert.match(html, /设计\(核心\) 1</, '设计 chip 带计数');
  assert.match(html, /运行时 2</, '运行时 chip 带计数');
});

test('#311 ④ 零命中空态给逐维命中数', () => {
  const html = docsEmptyHtml(false, [
    { dim: 'scope', label: '作用域', count: 3 },
    { dim: 'category', label: '分类', count: 0 },
    { dim: 'kind', label: '类型', count: 2 },
  ]);
  assert.match(html, /当前过滤条件下无命中/);
  assert.match(html, /data-docs-dim-hits/, '逐维命中数结构化词形在位');
  assert.match(html, /作用域：放宽后可见 <b>3<\/b>/, '逐维命中数上屏');
  assert.ok(!html.includes('分类：放宽后可见 <b>0'), '零放宽维不上屏（不是排除源）');
  assert.match(html, /类型：放宽后可见 <b>2<\/b>/);
  // 池空/未注入=旧词形
  assert.match(docsEmptyHtml(true), /暂无文档/);
  assert.match(docsEmptyHtml(false), /把维度切回 all \/ 全部试试/);
});
