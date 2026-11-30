/* issue161-tree-redesign.test.mjs —— #161 系统树重做机械回归：
 * 一层 scope 胶囊 tab + 右侧即时搜索 + 左 kind 栏 / 右对象行双栏；
 * 一行=kind 徽标 + 名称 + 一句人话摘要 + hover scope/rv；运行时默认折叠 + 分页；
 * #73 设计文档映射保留；#143 密度（零重复标题/功能描述、padding 收紧）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { schemeCategories } from '../src/screens/tags.js';
import {
  treeStateDefaults, treeSummaryOf, treeMatches, treeHighlight, treeModel,
  treeTabsHtml, treeKindRailHtml, treeRowHtml, treePagerHtml, treeViewHtml,
  treeCategoryModel, treeCatBarHtml, treeFoldDefault, treeLeavesOf, treeFilterKinds,
  TREE_PAGE_SIZE,
} from '../src/screens/misc.js';

const cats = schemeCategories([
  { name: 'Goal', category: 'design', exportDefault: true },
  { name: 'Proposal', category: 'design', exportDefault: true },
  { name: 'ServiceDesc', category: 'design', exportDefault: true },
  { name: 'DocumentDiff', category: 'runtime', exportDefault: false },
  { name: 'WorkflowPlan', category: 'runtime', exportDefault: false },
  { name: 'SessionLog', category: 'runtime', exportDefault: false },
]);

test('#161 一层 tab 行：scope 圆角胶囊下拉 + 右侧即时搜索小框', () => {
  assert.deepEqual(treeStateDefaults(), { scope: undefined, q: '', kind: '', page: 1 });
  const model = treeModel([], { scope: '', q: 'prop-' }, cats);
  const html = treeTabsHtml(model, { q: 'prop-' });
  assert.match(html, /class="inp tree-scope-pill scope-pill" data-tree-scope/);
  assert.match(html, /data-tree-q-all value="prop-"/);
  assert.match(html, /tree-search/);
  assert.match(html, /全部作用域/);
  assert.match(html, /class="small faint tree-tabs-label"/);
});

test('#161 一句人话摘要与命中高亮：spec 优先 / 正文兜底 / 缺席不编造', () => {
  const o = { kind: 'Proposal', name: 'prop-deploy', scope: 'core', rv: 3,
    raw: { spec: { title: '部署编排提案' } } };
  assert.equal(treeSummaryOf(o), '部署编排提案');
  assert.equal(treeSummaryOf({ kind: 'Goal', name: 'g' }, '---\ntitle: 目标一\n---\n正文'), '目标一');
  assert.equal(treeSummaryOf({ kind: 'Goal', name: 'g' }), '', '全缺席=空串，不编造');
  assert.equal(treeMatches(o, ' pRoP ', treeSummaryOf(o)), true);
  assert.equal(treeMatches(o, '部署', treeSummaryOf(o)), true);
  assert.equal(treeMatches(o, 'zzz'), false);
  assert.equal(treeMatches(o, ''), true);
  const hi = treeHighlight('prop-deploy 部署', 'deploy');
  assert.match(hi, /<mark class="tree-hit">deploy<\/mark>/);
  const safe = treeHighlight('<script>x</script>', 'script');
  assert.ok(!safe.includes('<script>'), '先转义后高亮');
  assert.match(safe, /<mark class="tree-hit">script<\/mark>/);
});

test('#161 311 条 DocumentDiff 不撑页：运行时默认折叠 + 左栏计数 + 分页封顶', () => {
  const objs = [
    { kind: 'Proposal', scope: 'core', name: 'prop-deploy', rv: 1 },
    { kind: 'Goal', scope: 'core', name: 'goal', rv: 2 },
  ];
  for (let i = 0; i < 311; i++) objs.push({ kind: 'DocumentDiff', scope: 'core', name: 'dd-' + String(i).padStart(3, '0'), rv: i });
  const def = treeModel(objs, { scope: 'core', q: '', kind: '', page: 1 }, cats);
  assert.equal(def.kinds.find((k) => k.kind === 'DocumentDiff').count, 311);
  assert.equal(def.kinds.find((k) => k.kind === 'DocumentDiff').runtime, true);
  assert.equal(def.total, 2, '默认不铺运行时行');
  assert.equal(def.pageRows.length, 2);

  const open = treeModel(objs, { scope: 'core', q: '', kind: 'DocumentDiff', page: 1 }, cats);
  assert.equal(open.total, 311);
  assert.equal(open.pages, Math.ceil(311 / TREE_PAGE_SIZE));
  assert.equal(open.pageRows.length, TREE_PAGE_SIZE);
  const last = treeModel(objs, { scope: 'core', kind: 'DocumentDiff', page: 999 }, cats);
  assert.equal(last.page, last.pages, '越页钳到末页');

  const rail = treeKindRailHtml(open.kinds, 'DocumentDiff');
  assert.match(rail, /data-tree-kind="DocumentDiff"[^>]*aria-pressed="true"/);
  assert.match(rail, /tree-runtime-tag/);
  assert.match(rail, />311</, '只显示计数，不展开 311 行');
  assert.match(treePagerHtml(open), /data-tree-page="next"/);
  assert.match(treePagerHtml(open), /311/);
});

test('#161 行即点即知：kind 徽标 + 名称 + 摘要 + hover scope/rv，点击直达详情（#73 保留）', () => {
  const item = { o: { kind: 'Proposal', scope: 'core', name: 'prop-deploy', rv: 7,
    raw: { spec: { title: '部署编排提案' } } }, summary: '部署编排提案' };
  const html = treeRowHtml(item, 'prop', null);
  assert.match(html, /data-tree-row="prop-deploy"/);
  assert.match(html, /data-go="obj\/Proposal\/core\/prop-deploy"/);
  assert.match(html, /title="core · r7"/);
  assert.match(html, /tree-row-summary/);
  assert.match(html, /<mark class="tree-hit">prop<\/mark>/);

  const map = { 'ServiceDesc|deploy-system|deploy-system': { repo: 'core_system_instance', path: 'impl/deploy-system.md' } };
  const mapped = treeRowHtml({ o: { kind: 'ServiceDesc', scope: 'deploy-system', name: 'deploy-system', rv: 1 }, summary: '' }, '', map);
  assert.match(mapped, /data-go="designdoc\/core_system_instance\/impl%2Fdeploy-system.md"/);
  const unmapped = treeRowHtml({ o: { kind: 'ServiceDesc', scope: 'x', name: 'svc-x', rv: 1 }, summary: '' }, '', {});
  assert.ok(!unmapped.includes('data-go='), '#73/#142：无显式映射不造假链接');
  assert.match(unmapped, /未关联设计文档/);
});

test('#161 整屏密度：一层 tab + 双栏 + 零重复标题/功能描述；CSS 同步落地', () => {
  const objs = [
    { kind: 'Proposal', scope: 'core', name: 'prop-a', rv: 1 },
    { kind: 'DocumentDiff', scope: 'core', name: 'dd-1', rv: 2 },
  ];
  const filter = { scope: 'core', q: '', kind: '', page: 1 };
  const html = treeViewHtml(treeModel(objs, filter, cats), filter, {});
  assert.equal((html.match(/<h1>/g) || []).length, 0, '零重复屏头标题');
  assert.ok(!html.includes('系统里有什么'), '旧功能描述文案退场');
  for (const anchor of ['data-tree-tabs', 'tree-two', 'data-tree-kinds', 'data-tree-rows', 'tree-pager']) {
    assert.ok(html.includes(anchor), '缺锚: ' + anchor);
  }
  const css = readFileSync(new URL('../styles/screens.css', import.meta.url), 'utf8');
  assert.match(css, /\.cc-app \.tree-two \{[\s\S]*?grid-template-columns: 220px minmax\(0, 1fr\)/);
  assert.match(css, /\.cc-app \.tree-row\.redo \{[\s\S]*?padding: 5px 6px/);
  assert.match(css, /\.cc-app \.tree-tabs \.scope-pill \{[\s\S]*?border-radius: var\(--rad-pill\)/);
  assert.match(css, /mark\.tree-hit/);
});

test('#161 旧守护不回归：分类模型/折叠查找/#75 默认隐藏运行时', () => {
  assert.equal(treeFoldDefault(311), true);
  assert.deepEqual(treeFilterKinds(['A', 'B'], 'B'), ['B']);
  assert.deepEqual(treeLeavesOf([{ name: 'alpha' }, { name: 'beta' }], ' ALP ').map((x) => x.name), ['alpha']);
  const def = treeCategoryModel([
    { kind: 'Goal', scope: 'core', name: 'g' },
    { kind: 'DocumentDiff', scope: 'core', name: 'dd' },
  ], cats);
  assert.ok(!def.kinds.includes('DocumentDiff'));
  assert.match(treeCatBarHtml(['design', 'runtime'], true), /data-tree-cat="runtime" aria-pressed="true"/);
});
