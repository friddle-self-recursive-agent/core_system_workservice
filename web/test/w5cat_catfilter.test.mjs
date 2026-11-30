/* w5cat_catfilter.test.mjs —— 批次5 A(#75+#76) 机械回归：
 * #75 scheme docTypes.category 分类过滤（对象编辑器 / obj 清单 + 系统树默认隐藏运行时）；
 * #76 tags 两栏 + 详情资源全集 + scope/service 过滤复核。
 * 全部纯函数零 DOM：投影来源、默认勾选态、勾选后出现、tree 不显 DocumentDiff/WorkflowPlan。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  schemeCategories, categoryOfKind, filterByCategory,
  aggregateTags, tagResourcesOf, detailRowsOf, parseTagQuery, tagListHtml, tagDetailHtml,
} from '../src/screens/tags.js';
import { objlistRows, objlistScreenHtml, schemeCatsOfCtx } from '../src/screens/objects.js';
import { treeCategoryModel, treeCatBarHtml } from '../src/screens/misc.js';

// scheme.yaml docTypes 的权威分类形状（category=runtime / exportDefault=false → 运行时）。
const DOC_TYPES = [
  { name: 'Goal', category: 'design', exportDefault: true },
  { name: 'ServiceDesc', category: 'design', exportDefault: true },
  { name: 'DriftReport', category: 'runtime', exportDefault: false },
  { name: 'DocumentDiff', category: 'runtime', exportDefault: false },
  { name: 'WorkflowPlan', category: 'runtime', exportDefault: false },
  { name: 'PlanDoc', category: 'runtime', exportDefault: false },
  { name: 'SessionLog', category: 'runtime', exportDefault: false },
  { name: 'BugDoc', category: 'runtime', exportDefault: false },
];
const cats = schemeCategories(DOC_TYPES);

const objs = [
  { kind: 'Goal', scope: 'global', name: 'g1', rv: 1 },
  { kind: 'ServiceDesc', scope: 'systems/alpha', name: 'alpha', rv: 2 },
  { kind: 'DocumentDiff', scope: 'global', name: 'dd1', rv: 3 },
  { kind: 'WorkflowPlan', scope: 'global', name: 'wp1', rv: 4 },
  { kind: 'BugDoc', scope: 'global', name: 'b1', rv: 5 },
  { kind: 'FutureDoc', scope: 'global', name: 'f1', rv: 6 }, // scheme 未分类 → design 保守可见
];
const ctx = { store: { kinds: () => [] }, categories: cats };

test('#75 对象编辑器/清单：默认只见设计类，勾选运行时后出现（在册数不缩水）', () => {
  const def = objlistRows(objs, { page: 1 }, ctx, new Map());
  assert.deepEqual(def.rows.map((r) => r.ref.kind).sort(), ['FutureDoc', 'Goal', 'ServiceDesc']);
  assert.equal(def.registered, objs.length, '在册 N=全量，过滤不冒充删库');
  assert.equal(def.total, 3, '默认命中只含设计/无分类对象');

  const both = objlistRows(objs, { page: 1, categories: ['design', 'runtime'] }, ctx, new Map());
  assert.equal(both.total, objs.length, '勾上运行时后全集出现');
  const onlyRuntime = objlistRows(objs, { page: 1, categories: ['runtime'] }, ctx, new Map());
  assert.deepEqual(onlyRuntime.rows.map((r) => r.ref.kind).sort(), ['BugDoc', 'DocumentDiff', 'WorkflowPlan']);
  const none = objlistRows(objs, { page: 1, categories: [] }, ctx, new Map());
  assert.equal(none.total, 0, '一类未选=诚实空清单');
});

test('#75 前端零硬编码名单：scheme 新增 runtime docType 自动生效，无需改前端', () => {
  const extended = schemeCategories(DOC_TYPES.concat([{ name: 'FutureDoc', category: 'runtime' }]));
  assert.equal(categoryOfKind('FutureDoc', extended), 'runtime');
  const ctx2 = { store: { kinds: () => [] }, categories: extended };
  const def = objlistRows(objs, { page: 1 }, ctx2, new Map());
  assert.deepEqual(def.rows.map((r) => r.ref.kind).sort(), ['Goal', 'ServiceDesc'], '新 runtime 类默认隐藏');
  assert.equal(objlistRows(objs, { page: 1, categories: ['design', 'runtime'] }, ctx2, new Map()).total, objs.length);

  const noCategory = schemeCategories([{ name: 'Mystery', exportDefault: true }]);
  assert.equal(categoryOfKind('Mystery', noCategory), 'design', '无 category 词形保守默认可见');
  assert.equal(categoryOfKind('Unknown', null), 'design', '投影缺席不冒充运行时');
  assert.deepEqual(filterByCategory(objs, cats).length, 3);
});

test('#75 分类投影来源：快照 docTypes / scheme / kinds 行内 / 现读 /v1/scheme 均可注入', () => {
  const fromStore = schemeCatsOfCtx({ store: { get: (k) => (k === 'docTypes' ? DOC_TYPES : null), kinds: () => [] } });
  assert.equal(fromStore.get('documentdiff'), 'runtime');
  const fromKinds = schemeCatsOfCtx({ store: { kinds: () => [{ name: 'KindA', spec: { docTypes: DOC_TYPES } }] } });
  assert.equal(fromKinds.get('workflowplan'), 'runtime');
  const live = schemeCatsOfCtx({ store: { kinds: () => [] }, schemeProjection: { docTypes: DOC_TYPES } });
  assert.equal(live.get('bugdoc'), 'runtime');
  assert.deepEqual(schemeCatsOfCtx({ store: { kinds: () => [] } }).size, 0, '缺席=空投影，不编造名单');
});

test('#75 对象清单 HTML：设计默认勾选、运行时默认不勾，可一键切换', () => {
  const html = objlistScreenHtml(objlistRows(objs, { page: 1 }, ctx, new Map()),
    { categories: ['design'], kindValues: ['Goal'], scopeValues: [], tagValues: [], q: '' }, null);
  assert.match(html, /data-objs-cat="design" aria-pressed="true"/);
  assert.match(html, /data-objs-cat="runtime" aria-pressed="false"/);
  assert.match(html, /分类/);
  const both = objlistScreenHtml(objlistRows(objs, { page: 1, categories: ['design', 'runtime'] }, ctx, new Map()),
    { categories: ['design', 'runtime'] }, null);
  assert.match(both, /data-objs-cat="runtime" aria-pressed="true"/);
});

test('#75 系统树：默认不显 DocumentDiff/WorkflowPlan，勾选后出现（按 scheme 投影）', () => {
  const def = treeCategoryModel(objs, cats); // selected 缺省 = ['design']
  assert.ok(!def.kinds.includes('DocumentDiff'), 'DocumentDiff 默认不在树');
  assert.ok(!def.kinds.includes('WorkflowPlan'), 'WorkflowPlan 默认不在树');
  assert.deepEqual(def.shown.map((o) => o.kind).sort(), ['FutureDoc', 'Goal', 'ServiceDesc']);
  assert.deepEqual(def.hidden.map((o) => o.kind).sort(), ['BugDoc', 'DocumentDiff', 'WorkflowPlan']);
  assert.ok(!Object.keys(def.scopeMap).some((k) => k === 'DocumentDiff' || k === 'WorkflowPlan'),
    '分组映射也不含运行时 kind（不是只藏行）');

  const both = treeCategoryModel(objs, cats, ['design', 'runtime']);
  assert.ok(both.kinds.includes('DocumentDiff') && both.kinds.includes('WorkflowPlan'), '勾选后统计树出现');
  assert.equal(both.hidden.length, 0);
  const only = treeCategoryModel(objs, cats, ['runtime']);
  assert.deepEqual(only.kinds, ['BugDoc', 'DocumentDiff', 'WorkflowPlan']);
  const none = treeCategoryModel(objs, cats, []);
  assert.deepEqual(none.kinds, [], '空选=诚实空树');
});

test('#75 系统树开关 HTML：显示运行时文档按钮 + 投影缺席诚实注脚', () => {
  const bar = treeCatBarHtml(['design'], true);
  assert.match(bar, /data-tree-cat="design" aria-pressed="true"/);
  assert.match(bar, /data-tree-cat="runtime" aria-pressed="false"/);
  assert.match(bar, /显示运行时文档/);
  const on = treeCatBarHtml(['design', 'runtime'], true);
  assert.match(on, /data-tree-cat="runtime" aria-pressed="true"/);
  assert.match(on, /隐藏运行时文档/);
  const noCats = treeCatBarHtml(['design'], false);
  // #114 R-UX-3：机制腔词族（「投影/默认隐藏」）退场——断言改人话锚（分类缺席仍诚实标注）。
  assert.match(noCats, /分类信息未读到/);
  assert.doesNotMatch(noCats, /投影/);
});

test('#76 复核：两栏标签 + 详情资源全集 + scope/service/分类过滤组合', () => {
  const docs = [
    { kind: 'Goal', scope: 's', name: 'g1', title: '目标一', tags: ['domain:core'] },
    { kind: 'DocumentDiff', scope: 's', name: 'd1', tags: ['domain:core'] },
    { kind: 'Task', scope: 'systems/alpha/svc', name: 't1', title: '任务一', tags: ['domain:core'] },
  ];
  const taggedObjs = [{ kind: 'Rule', scope: 's', name: 'r1', rv: 1, raw: { spec: { metadata: { tags: ['domain:core'] } } } }];
  const all = tagResourcesOf(docs, taggedObjs, () => null, 'domain:core');
  assert.equal(all.length, 4, '三源按对象键严格去重后资源全集');

  const st = parseTagQuery('#/tags?tag=domain%3Acore&cat=design');
  assert.deepEqual(st.categories, ['design'], '详情默认只勾设计');
  const rows = detailRowsOf(docs, taggedObjs, () => null, st, cats);
  assert.deepEqual(rows.map((r) => r.name).sort(), ['g1', 'r1', 't1'], '运行时文档默认不在详情');
  assert.equal(detailRowsOf(docs, taggedObjs, () => null, { ...st, categories: ['design', 'runtime'] }, cats).length, 4);
  assert.deepEqual(detailRowsOf(docs, taggedObjs, () => null, { ...st, service: 'alpha' }, cats).map((r) => r.name), ['t1'],
    'service 过滤由 scope 归属词形生效');

  const list = tagListHtml(aggregateTags(docs, taggedObjs, () => null, { domain: '领域' }),
    { domain: '领域', empty: '空类型' }, { type: '领域' });
  assert.match(list, /grid-template-columns/, '左类型/右 tag 两栏');
  assert.match(list, /data-go="tags\?tag=domain%3Acore/, '点 tag 进详情');
  const detail = tagDetailHtml(st, rows, {}, { total: all.length, cats });
  assert.match(detail, /data-w4tags-filter="scope"/);
  assert.match(detail, /data-doctype-tab="design"/, '#162 docType tab 组在册');
  assert.match(detail, /data-service-tab="all"/, '#162 service tab 组在册');
  assert.ok(!detail.includes('data-go="obj/DocumentDiff/s/d1"'), '详情默认不列运行时资源');
});
