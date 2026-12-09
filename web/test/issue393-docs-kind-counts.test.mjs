// issue393-docs-kind-counts.test.mjs —— issue #393 文档库「VerifyReport kind 0 篇」假空态回归：
// ① 侧栏 kind 计数接对象库真账（poolKindCounts 从全量在册池计——VerifyReport/ServiceInstance
//    等运行时 kind 在其它 scope 有账时不再 0 篇）；
// ② 点类型而交叉过滤零命中时自动放宽 scope/system/category（kind 过滤保留——点了类型就能看到）。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { filterDocs } from '../src/screens/misc.js';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');

test('#393 侧栏类型计数=对象库真账（池计数，不随交叉过滤收窄）', () => {
  const src = SRC('../src/screens/misc.js');
  assert.match(src, /poolKindCounts\[o\.kind\]/, '池计数键在案');
  assert.match(src, /const kindCounts = poolKindCounts;/, '侧栏计数改读池计数（不再 rows 收窄计数）');
  assert.ok(!/const kindCounts = \{\};\s*\n\s*rows\.forEach\(\(o\) => \{ kindCounts/.test(src), '旧 rows 计数词形退役');
});

test('#393 点类型零命中自动放宽 scope/system/category（kind 过滤保留）', () => {
  const src = SRC('../src/screens/misc.js');
  assert.match(src, /data-doc-kind[\s\S]{0,400}docFilter\.scope = '';/, 'kind 点击接线含 scope 放宽');
  assert.match(src, /docFilter\.system = '';/, 'system 维放宽');
  assert.match(src, /docFilter\.category = '';/, 'category 维放宽');
});

test('#393 交叉过滤放宽后 kind 命中可见（filterDocs 单元佐证）', () => {
  const objs = [
    { kind: 'Goal', scope: 'systems/core', name: 'core-goal', rv: 1 },
    { kind: 'VerifyReport', scope: 'global', name: 'verify-report-run29768', rv: 2 },
  ];
  const deps = { cats: new Map([['goal', 'design'], ['verifyreport', 'runtime']]), systemOf: () => [], tagsOf: () => [] };
  const scoped = filterDocs(objs, { scope: 'systems/core', kind: 'VerifyReport' }, deps);
  assert.equal(scoped.length, 0, 'scope 收窄时 VerifyReport 假 0 篇（病相复现）');
  const relaxed = filterDocs(objs, { kind: 'VerifyReport' }, deps);
  assert.equal(relaxed.length, 1, '放宽 scope/system/category 后 kind 真账命中（run29768 可见）');
});
