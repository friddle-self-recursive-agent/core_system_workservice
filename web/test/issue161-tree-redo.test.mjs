/* issue161-tree-redo.test.mjs —— #161 系统树重做机械回归（纯函数零 DOM）：
 * ① scope 胶囊与共享视图态（#156 同源、默认 core/全部）；②搜索收进 tab 行、即时命中高亮；
 * ③ kind 计数栏（DocumentDiff 311 只出计数 + 运行时标签）与对象行分页；
 * ④行=kind 徽标+名称+title/summary 人话摘要、hover scope/rv、点击走既有深链（#73 不造假）；
 * ⑤去重复标题/描述文案（#143 密度）。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  TREE_PAGE_SIZE, treeStateDefaults, treeSummaryOf, treeMatches, treeHighlight, treeModel,
  treeTabsHtml, treeKindRailHtml, treeRowHtml, treePagerHtml, treeViewHtml, treeLandingRoute,
} from '../src/screens/misc.js';
import { schemeCategories } from '../src/screens/tags.js';
import { objRoute } from '../src/render/chips.js';
import { sharedScopeState, seedSharedScope, setSharedScope, sharedScopeOf } from '../src/core/scope-state.js';

const cats = schemeCategories([
  { name: 'Agent', category: 'design' },
  { name: 'Proposal', category: 'design' },
  { name: 'DocumentDiff', category: 'runtime' },
  { name: 'WorkflowPlan', category: 'runtime' },
]);

const objs = [
  { kind: 'Agent', scope: 'systems/core', name: 'prop-architect', rv: 3,
    raw: { spec: { title: '负责提案架构的助手' } } },
  { kind: 'Proposal', scope: 'systems/core', name: 'deploy-plan', rv: 7,
    raw: { spec: { summary: '部署流水线改造提案' } } },
  ...Array.from({ length: 311 }, (_, i) => ({
    kind: 'DocumentDiff', scope: 'systems/core', name: 'diff-' + i, rv: i + 1,
  })),
  { kind: 'WorkflowPlan', scope: 'global', name: 'deploy-flow', rv: 2 },
];

test('#161 scope 共享视图态：未播种/默认 core/全部 三态，切值两屏同源', () => {
  assert.deepEqual(treeStateDefaults(), { scope: undefined, q: '', kind: '', page: 1 });
  sharedScopeState.value = undefined;
  assert.equal(sharedScopeOf(), undefined);
  assert.equal(seedSharedScope('systems/core'), 'systems/core');
  assert.equal(seedSharedScope('systems/other'), 'systems/core', '已播种不被二次覆盖');
  assert.equal(setSharedScope(''), '', '全部作用域哨兵');
  assert.equal(sharedScopeOf(), '');
  sharedScopeState.value = undefined;
});

test('#161 搜索收进 tab 行：胶囊下拉 + 右侧即时搜索框，默认 core 选中', () => {
  const model = { scopes: ['global', 'systems/core'], scope: 'systems/core', total: 2 };
  const html = treeTabsHtml(model, { q: 'prop-' });
  assert.match(html, /class="tree-tabs" data-tree-tabs/);
  assert.match(html, /class="inp tree-scope-pill scope-pill" data-tree-scope/);
  assert.match(html, /<option value="systems\/core" selected>/);
  assert.match(html, /data-tree-q-all value="prop-"/);
  assert.ok(html.indexOf('data-tree-scope') < html.indexOf('data-tree-q-all'), 'scope 在左、搜索在右');
  assert.match(html, /全部作用域/, 'all 选项在场');
});

test('#161 一行即知是啥：spec.title/summary 投影 + 正文 frontmatter 降级 + 零编造', () => {
  assert.equal(treeSummaryOf(objs[0]), '负责提案架构的助手');
  assert.equal(treeSummaryOf(objs[1]), '部署流水线改造提案');
  assert.equal(treeSummaryOf({ kind: 'Goal', name: 'g' }, '---\ntitle: "目标摘要"\n---\nbody'), '目标摘要');
  assert.equal(treeSummaryOf({ kind: 'Goal', name: 'g' }), '', '缺席=空，不编造');
  assert.equal(treeMatches(objs[0], 'prop-', treeSummaryOf(objs[0])), true);
  assert.equal(treeMatches(objs[1], 'DEPLOY', treeSummaryOf(objs[1])), true, '大小写不敏感');
  assert.equal(treeMatches(objs[0], 'ghost', treeSummaryOf(objs[0])), false);
});

test('#161 命中高亮：转义后 <mark>，关键词大小写不敏感且不破 HTML', () => {
  const html = treeHighlight('Deploy <plan>', 'deploy');
  assert.match(html, /<mark class="tree-hit">Deploy<\/mark>/);
  assert.ok(html.includes('&lt;plan&gt;'), '原文转义');
  assert.equal(treeHighlight('abc', ''), 'abc');
});

test('#161 kind 列表化：311 只显示计数 + 运行时标签，默认折叠分页', () => {
  const m = treeModel(objs, { scope: '', q: '', kind: '', page: 1 }, cats);
  const dd = m.kinds.find((k) => k.kind === 'DocumentDiff');
  assert.equal(dd.count, 311);
  assert.equal(dd.runtime, true);
  assert.equal(m.total, 2, '运行时默认折叠，仅设计类对象进列表');
  assert.equal(m.pageRows.length, 2);
  const rail = treeKindRailHtml(m.kinds, 'DocumentDiff');
  assert.match(rail, /data-tree-kind="DocumentDiff"/);
  assert.match(rail, /tree-kind-count mono">311</);
  assert.match(rail, /运行时/, '运行时标签在 kind 栏');
  const opened = treeModel(objs, { scope: '', q: '', kind: 'DocumentDiff', page: 1 }, cats);
  assert.equal(opened.total, 311);
  assert.equal(opened.pageRows.length, TREE_PAGE_SIZE, '每页封顶，不撑爆页面');
  assert.equal(opened.pages, Math.ceil(311 / TREE_PAGE_SIZE));
  const page2 = treeModel(objs, { scope: '', q: '', kind: 'DocumentDiff', page: 2 }, cats);
  assert.equal(page2.pageRows[0].o.name, 'diff-' + TREE_PAGE_SIZE);
  assert.match(treePagerHtml(opened), /data-tree-page="next"/);
});

test('#161 全树即时搜索：scope + q 联动、跨 kind 命中、分页归 1', () => {
  const m = treeModel(objs, { scope: 'systems/core', q: 'prop-', page: 3 }, cats);
  assert.equal(m.total, 1);
  assert.equal(m.page, 1, '搜索后归页 1');
  assert.equal(m.pageRows[0].o.name, 'prop-architect');
  const all = treeModel(objs, { scope: '', q: 'deploy', page: 1 }, cats);
  assert.deepEqual(all.matched.map((x) => x.o.name).sort(), ['deploy-flow', 'deploy-plan']);
});

test('#161 搜索是全树口径：只命中运行时类也要露出行（kind 栏有计数≠右侧空态）', () => {
  const onlyRuntime = [
    { kind: 'DocumentDiff', scope: 'systems/core', name: 'deploy-diff-9', rv: 9 },
    { kind: 'Proposal', scope: 'systems/core', name: 'unrelated', rv: 1 },
  ];
  const def = treeModel(onlyRuntime, { scope: 'systems/core', q: '', kind: '', page: 1 }, cats);
  assert.deepEqual(def.rows.map((x) => x.o.name), ['unrelated'], '默认只露设计类，运行时折叠');
  assert.equal(def.kinds.find((k) => k.kind === 'DocumentDiff').count, 1, 'kind 栏仍出计数');
  const filter = { scope: 'systems/core', q: 'deploy', kind: '', page: 1 };
  const searched = treeModel(onlyRuntime, filter, cats);
  assert.equal(searched.total, 1);
  assert.equal(searched.pageRows.length, 1);
  assert.equal(searched.pageRows[0].o.name, 'deploy-diff-9', '搜索命中运行时类也直达行');
  const html = treeViewHtml(searched, filter, {});
  assert.match(html, /deploy-diff-9/);
  assert.ok(!html.includes('没有匹配的关键词'), '不再假空态');
  // 搜索命中大量运行时类仍分页封顶（311 不撑页）
  const many = treeModel(
    [{ kind: 'Proposal', scope: 'core', name: 'p', rv: 1 },
      ...Array.from({ length: 311 }, (_, i) => ({ kind: 'DocumentDiff', scope: 'core', name: 'dd-' + i, rv: i }))],
    { scope: 'core', q: 'dd-', kind: '', page: 1 }, cats);
  assert.equal(many.total, 311);
  assert.equal(many.pageRows.length, TREE_PAGE_SIZE);
});

test('#161 行点击直达既有详情：data-go 深链 + hover scope/rv + #73 映射保留', () => {
  const row = treeRowHtml({ o: objs[1], summary: treeSummaryOf(objs[1]) }, 'deploy');
  assert.match(row, /class="tree-row redo" data-tree-row="deploy-plan"/);
  assert.ok(row.includes('data-go="' + objRoute('Proposal', 'systems/core', 'deploy-plan') + '"'), '既有对象深链');
  assert.match(row, /title="systems\/core · r7"/);
  assert.match(row, /<mark class="tree-hit">deploy<\/mark>/);
  assert.match(row, /部署流水线改造提案/);
  // #73：ServiceDesc 无显式映射=诚实空态，不造链接
  assert.equal(treeLandingRoute({ kind: 'ServiceDesc', scope: 'global', name: 'x' }, {}), '');
  const serviceRow = treeRowHtml({ o: { kind: 'ServiceDesc', scope: 'global', name: 'x', rv: 1 }, summary: '' }, '');
  assert.ok(!serviceRow.includes('data-go='), '无映射不造假链接');
  assert.match(serviceRow, /未关联设计文档/);
});

test('#161 密度：屏内无重复标题/功能描述、双栏组件语言', () => {
  const m = treeModel(objs, treeStateDefaults(), cats);
  const html = treeViewHtml(m, treeStateDefaults(), {});
  assert.match(html, /class="view-inner tree-redo"/);
  assert.match(html, /class="tree-two"/);
  assert.ok(!html.includes('<h1>'), '去重复标题');
  assert.ok(!html.includes('系统里有什么'), '去功能描述文案');
  assert.ok(html.indexOf('data-tree-kinds') < html.indexOf('data-tree-rows'), '左 kind / 右对象行');
  const src = readFileSync(new URL('../src/screens/misc.js', import.meta.url), 'utf8');
  assert.ok(!src.includes("screenHead(tr('系统树')"), '树屏不再输出屏头');
  assert.match(src, /treeLandingRoute\(o, docMap\)/, '#73 映射仍在行渲染链路');
  const objSrc = readFileSync(new URL('../src/screens/objects.js', import.meta.url), 'utf8');
  assert.match(objSrc, /setSharedScope\(listUiState\.scope\)/, '#156 objlist 与 tree 同源状态');
  const css = readFileSync(new URL('../styles/screens.css', import.meta.url), 'utf8');
  assert.match(css, /\.cc-app \.tree-tabs \.scope-pill \{[^}]*border-radius: var\(--rad-pill\)/, 'scope 胶囊圆角');
});

test('#161 摘要缓存按 (kind, scope, name, rv) 四参命中，rv 不误入 name 槽', () => {
  const src = readFileSync(new URL('../src/screens/misc.js', import.meta.url), 'utf8');
  assert.match(src, /cachedDoc\(o\.kind, o\.scope \|\| 'global', o\.name, o\.rv\)/,
    '树屏摘要降级必须传 name 与 rv，否则 frontmatter 摘要永远读不到');
});
