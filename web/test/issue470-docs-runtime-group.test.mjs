/* issue470-docs-runtime-group.test.mjs —— #470 DocumentDiff 噪音修复验收：
 * ① category 词表投影：docTypes category=audit 与 runtime 同归「运行期产物」桶（不进设计计数）；
 * ② 投影现读合并：docsScreen 用 loadSchemeProjection 合并 cats（store 顶层投影缺席不再全落 design）；
 * ③ 清单分组：docsListHtml 缺省视图=设计文档平铺 + 运行期产物 details 折叠组；
 *    显式搜索/选「运行时」分类=全量平铺（零折叠）；
 * ④ 左栏类型 list「全部类型」行带池总数（各类型计数相加=总数）；
 * ⑤ 分类行「全部」chip 带池总数（catCounts.all）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { setLocale } from '../src/core/i18n.js';
import { schemeCategories, categoryCounts, categoryOfRef } from '../src/screens/tags.js';
import { docsListHtml } from '../src/screens/misc.js';
import { kindListHtml } from '../src/screens/docs-pane.js';

setLocale('zh');
const WEB = fileURLToPath(new URL('../', import.meta.url));
const src = (p) => readFileSync(WEB + p, 'utf8');

test('#470 audit 与 runtime 同归运行期桶（R-DOC-11 词表投影）', () => {
  const decl = { docTypes: [
    { name: 'DocumentDiff', category: 'runtime' },
    { name: 'VerifyReport', category: 'audit' },
    { name: 'Runbook', category: 'design' },
  ] };
  const cats = schemeCategories(decl);
  assert.equal(categoryOfRef({ kind: 'DocumentDiff' }, cats), 'runtime');
  assert.equal(categoryOfRef({ kind: 'VerifyReport' }, cats), 'runtime', 'audit 词形同归运行期桶');
  assert.equal(categoryOfRef({ kind: 'Runbook' }, cats), 'design');
  const cc = categoryCounts([
    { kind: 'DocumentDiff' }, { kind: 'VerifyReport' }, { kind: 'Runbook' }, { kind: 'Goal' },
  ], cats);
  assert.equal(cc.runtime, 2, '运行期计数=runtime+audit');
  assert.equal(cc.design, 2, '设计计数不再吞 DocumentDiff');
});

test('#470 docsScreen 投影现读合并在册（loadSchemeProjection → docsCatsOf）', () => {
  const m = src('src/screens/misc.js');
  assert.match(m, /loadSchemeProjection\(ctx\.api\)\.then/, '投影现读在册');
  assert.match(m, /docsSchemeProj = d/, '投影缓存回填在册');
  assert.match(m, /cats: docsCatsOf\(ctx\)/, 'deps.cats 走合并投影');
});

test('#470 清单分组：缺省=设计平铺+运行期折叠组；搜索=全量平铺', () => {
  const cats = schemeCategories({ docTypes: [
    { name: 'DocumentDiff', category: 'runtime' }, { name: 'Goal', category: 'design' },
  ] });
  const rows = [
    { kind: 'Goal', scope: 'global', name: 'goal-a', rv: 1 },
    { kind: 'DocumentDiff', scope: 'global', name: 'diff-1', rv: 2 },
    { kind: 'DocumentDiff', scope: 'global', name: 'diff-2', rv: 3 },
  ];
  const ctx = { store: { cachedDoc: () => null, runs: () => [] } };
  const html = docsListHtml(rows, { ctx, deps: { cats }, draftSet: new Set(), objs: rows });
  assert.match(html, /data-docs-runtime-group/, '运行期产物独立折叠组在册');
  assert.match(html, /运行期产物（2 篇/, '折叠组带计数');
  assert.ok(!/diff-1/.test(html.split('data-docs-runtime-group')[0]), '缺省视图设计区零 DocumentDiff 混入');
  const filtering = docsListHtml(rows, { ctx, deps: { cats }, draftSet: new Set(), objs: rows, f: null });
  // 搜索态走 docsScreen 内 docFilter 判定——源码锚覆盖
  const m = src('src/screens/misc.js');
  assert.match(m, /const filtering = !!\(f\.q \|\| f\.tag \|\| f\.kind \|\| f\.category === 'runtime'\)/, '显式过滤=全量平铺在册');
});

test('#470 左栏「全部类型」带池总数（相加=总数）', () => {
  const html = kindListHtml(['Goal', 'DocumentDiff'], { Goal: 3, DocumentDiff: 5 }, '');
  const m = html.match(/全部类型[\s\S]*?(\d+) 篇/);
  assert.ok(m, '全部行带计数');
  assert.equal(m[1], '8', '全部=3+5');
});

test('#470 分类行「全部」chip 带池总数（catCounts.all）', () => {
  const m = src('src/screens/misc.js');
  assert.match(m, /facets\.catCounts\.all = objs\.length/, '池总数回填在册');
});
