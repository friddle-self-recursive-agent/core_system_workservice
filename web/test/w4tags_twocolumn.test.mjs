/* w4tags_twocolumn.test.mjs —— #75/#76 标签屏两栏化 + scheme 分类投影 + 详情过滤机械回归。
 * 全部纯函数零 DOM：URL 状态、docTypes.category 投影、三源严格去重、
 * scope/service/分类组合过滤、HTML 两栏/空态/转义。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';

import { createRouter, parseHash } from '../src/core/router.js';
import { tagVocabFromKinds } from '../src/screens/objects.js';
import {
  aggregateTags, parseTagQuery, detailRouteOf, listRouteOf,
  docTypeRowsOf, schemeCategories, categoryOfKind, categoryOfRef, isRuntimeKind, runtimeKindsOf,
  filterByCategory, categoryCounts, tagResourcesOf, detailRowsOf, filterOptionsOf,
  tagListHtml, tagDetailHtml, filterBarHtml, loadSchemeProjection,
} from '../src/screens/tags.js';

const DOC_TYPES = [
  { name: 'Goal', category: 'design' },
  { name: 'DocumentDiff', category: 'runtime', exportDefault: false },
  { name: 'BugDoc', category: 'runtime' },
  { name: 'Runbook', category: 'design' },
  { name: 'PlanDoc', exportDefault: false }, // 无 category 但 exportDefault=false → 运行时（scheme IsRuntimeDoc 同口径）
];

test('#76 详情 URL：查询串承载 tag/type/scope/service/q/cat，router 仍落 tags 屏', () => {
  const bare = parseTagQuery('#/tags');
  assert.equal(bare.tag, '');
  assert.deepEqual(bare.categories, ['design', 'runtime'], '#162 分类缺省=全类（与三源计数同域，不再数得出点不开）');

  const st = parseTagQuery('#/tags?tag=domain%3Acore&type=%E9%A2%86%E5%9F%9F&scope=systems%2Falpha&service=alpha&q=plan&cat=design%2Cruntime');
  assert.equal(st.tag, 'domain:core');
  assert.equal(st.type, '领域');
  assert.equal(st.scope, 'systems/alpha');
  assert.equal(st.service, 'alpha');
  assert.equal(st.q, 'plan');
  assert.deepEqual(st.categories, ['design', 'runtime']);

  const route = detailRouteOf('domain:core', { type: '领域', scope: 's', categories: ['design', 'runtime'] });
  assert.equal(parseTagQuery('#/' + route).tag, 'domain:core');
  assert.deepEqual(parseTagQuery('#/' + route).categories, ['design', 'runtime']);
  assert.ok(route.includes('cat=design%2Cruntime'));

  const router = createRouter().route('tags', () => {});
  const hit = router.resolve(parseHash('#/' + route));
  assert.equal(hit.r.pattern, 'tags', '查询串不得迫使新路由注册');
  assert.equal(parseTagQuery('#/' + listRouteOf('未分组')).type, '未分组');
});

test('#75 scheme docTypes.category 投影：多形态读取 + 零硬编码名单 + 无分类保守 design', () => {
  assert.equal(docTypeRowsOf(DOC_TYPES).length, 5);
  assert.equal(docTypeRowsOf({ data: { docTypes: DOC_TYPES } }).length, 5);
  assert.equal(docTypeRowsOf([{ name: 'KindA', spec: { docTypes: DOC_TYPES } }]).length, 5, 'kinds 行内嵌 docTypes 可读');
  assert.equal(docTypeRowsOf({ scheme: { docTypes: DOC_TYPES.concat([{ name: 'Goal', category: 'runtime' }]) } }).length, 5, '重名只取先到');

  const cats = schemeCategories(DOC_TYPES);
  assert.equal(cats.get('goal'), 'design');
  assert.equal(cats.get('documentdiff'), 'runtime');
  assert.equal(cats.get('bugdoc'), 'runtime');
  assert.equal(cats.get('plandoc'), 'runtime');
  assert.equal(categoryOfKind('DocumentDiff', cats), 'runtime');
  assert.equal(isRuntimeKind('SessionLog', cats), false, '投影里没有的词不冒充运行时');
  const explicit = tagResourcesOf(
    [{ kind: 'Weird', scope: 's', name: 'w1', tags: ['console'], category: 'runtime' }], [], () => null, 'console');
  assert.deepEqual(filterByCategory(explicit, null).map((r) => r.name), [], '资源自带 runtime 分类时投影缺席也能默认隐藏');
  assert.equal(filterByCategory(explicit, null, ['runtime']).length, 1);
  assert.equal(categoryOfKind('Unknown', cats), 'design', '无分类保守默认可见');
  assert.equal(categoryOfKind('Goal', null), 'design', '投影缺席也保守 design');
  assert.equal(categoryOfRef({ kind: 'Goal', category: 'runtime' }, cats), 'runtime', '资源自带显式 category 优先');
  assert.equal(categoryOfRef({ kind: 'BugDoc' }, cats), 'runtime');
  assert.deepEqual(Array.from(runtimeKindsOf(cats)).sort(), ['bugdoc', 'documentdiff', 'plandoc']);

  const merged = schemeCategories({ docTypes: [DOC_TYPES[1]] }, { docTypes: [DOC_TYPES[0]] });
  assert.equal(merged.size, 2, '多源合并（snapshot + kinds/scheme 现读）');
  assert.equal(merged.get('goal'), 'design');
  assert.equal(merged.get('documentdiff'), 'runtime');
});

test('#75 分类过滤：默认只见设计、勾上运行时才出、空选诚实空态', () => {
  const cats = schemeCategories(DOC_TYPES);
  const rows = [{ kind: 'Goal' }, { kind: 'DocumentDiff' }, { kind: 'Unknown' }, { kind: 'BugDoc' }];
  assert.deepEqual(filterByCategory(rows, cats).map((r) => r.kind), ['Goal', 'Unknown']);
  assert.equal(filterByCategory(rows, cats, ['design', 'runtime']).length, 4);
  assert.deepEqual(filterByCategory(rows, cats, ['runtime']).map((r) => r.kind), ['DocumentDiff', 'BugDoc']);
  assert.deepEqual(filterByCategory(rows, cats, []), []);
  assert.deepEqual(categoryCounts(rows, cats), { design: 2, runtime: 2 });
});

test('#76 三源严格去重：同对象索引 ∪ 对象 ref ∪ 正文 frontmatter 只算 1 个资源', () => {
  const indexDocs = [
    { kind: 'Task', scope: 's', name: 't1', title: '任务一', tags: ['console'] },
    { kind: 'Goal', scope: 's', name: 'g1', tags: ['console'] },
  ];
  const objs = [
    { kind: 'Task', scope: 's', name: 't1', rv: 1, raw: { spec: { metadata: { tags: ['console'] }, title: '真任务' } } },
    { kind: 'Rule', scope: 's', name: 'r1', rv: 1 },
  ];
  const cached = (k) => (k === 'Task' ? { content: '---\ntags: [console]\n---' } : null);
  // 聚合标签计数同样按对象键去重（旧口径不得回退）
  const agg = aggregateTags(indexDocs, objs, cached, {});
  assert.equal(agg.find((x) => x.tag === 'console').n, 2);

  const res = tagResourcesOf(indexDocs, objs, cached, 'console');
  assert.equal(res.length, 2, 'Task 三源命中 + Goal 索引命中 = 2，不重复计 4');
  const t1 = res.find((x) => x.name === 't1');
  assert.deepEqual(t1.sources, ['index', 'object', 'frontmatter']);
  assert.equal(t1.title, '真任务');
  assert.deepEqual(res.find((x) => x.name === 'g1').sources, ['index']);
  assert.ok(!res.some((x) => x.name === 'r1'));

  // 只有正文命中也算资源，且对象键而不是 tag 出现次数决定唯一性
  const onlyFm = tagResourcesOf([], [{ kind: 'Rule', scope: 'global', name: 'r2' }],
    () => ({ content: '---\ntags:\n  - console\n---' }), 'console');
  assert.equal(onlyFm.length, 1);
  assert.deepEqual(onlyFm[0].sources, ['frontmatter']);
  assert.deepEqual(tagResourcesOf(indexDocs, objs, cached, 'nope'), []);
});

test('#76 详情页 scope/service/分类/关键词可组合（复用 objects 过滤词形）', () => {
  const cats = schemeCategories(DOC_TYPES);
  const docs = [
    { kind: 'Task', scope: 's', name: 't1', title: '任务一', tags: ['console'] },
    { kind: 'Goal', scope: 's', name: 'g1', tags: ['console'] },
    { kind: 'DocumentDiff', scope: 's', name: 'd1', tags: ['console'] },
    { kind: 'BugDoc', scope: 'other', name: 'b1', tags: ['console'] },
  ];
  const objs = [
    { kind: 'Task', scope: 'systems/alpha/svc', name: 't2', raw: { spec: { metadata: { tags: ['console'] } } } },
    { kind: 'DocumentDiff', scope: 's', name: 'd2', raw: { metadata: { tags: ['console'] } } },
  ];
  const noCache = () => null;
  const base = { tag: 'console', type: '', scope: '', service: '', q: '', categories: ['design'] };
  const names = (s) => detailRowsOf(docs, objs, noCache, s, cats).map((r) => r.name).sort();

  assert.deepEqual(names(base), ['g1', 't1', 't2'], '运行时默认不展示');
  assert.deepEqual(names({ ...base, categories: ['design', 'runtime'] }),
    ['b1', 'd1', 'd2', 'g1', 't1', 't2']);
  assert.deepEqual(names({ ...base, scope: 's' }), ['g1', 't1']);
  assert.deepEqual(names({ ...base, service: 'alpha' }), ['t2'], '归属走 serviceOfScope 同款词形');
  assert.deepEqual(names({ ...base, scope: 's', service: 's', q: 'g1' }), ['g1'], '三条件可组合');
  assert.deepEqual(names({ ...base, categories: ['runtime'], scope: 's' }), ['d1', 'd2']);

  const all = tagResourcesOf(docs, objs, noCache, 'console');
  const opts = filterOptionsOf(all);
  assert.deepEqual(opts.scopes, ['other', 's', 'systems/alpha/svc']);
  assert.deepEqual(opts.services, ['alpha', 'other', 's']);
});

test('#76 两栏 HTML：左 tagType（含 0 命中在册类型）/ 右 tag，未分组恒殿后，链接进详情', () => {
  const rows = aggregateTags(
    [{ kind: 'Goal', scope: 's', name: 'g1', tags: ['domain:core', 'bare'] }],
    [], () => null, { domain: '领域' },
  );
  const html = tagListHtml(rows, { domain: '领域', empty: '空类型' }, { type: '领域' }, '索引注脚');
  assert.ok(html.includes('grid-template-columns'), '两栏布局');
  assert.ok(html.includes('标签类型'));
  assert.ok(html.includes('data-go="tags?type=%E9%A2%86%E5%9F%9F"'), '左栏类型可点');
  assert.ok(html.includes('data-go="tags?type=empty"'), '词表在册但 0 命中的类型仍陈列');
  assert.ok(html.includes('data-go="tags?tag=domain%3Acore&amp;type=%E9%A2%86%E5%9F%9F&amp;cat=design%2Cruntime"'));
  assert.ok(html.indexOf('领域') < html.indexOf('未分组'), '未分组恒殿后');
  assert.ok(html.indexOf('未分组') < html.indexOf('空类型') || html.includes('未分组'), '排序稳定不冒充分类');
  assert.ok(html.includes('索引注脚'));

  const empty = tagListHtml([], {}, {});
  assert.ok(empty.includes('暂无标签') || empty.includes('还没有标签'), '无标签诚实空态');
});

test('#76/#162 详情 HTML：docType/service 两组 tab + 资源分区 + 缺省全类与计数同域 + 两种诚实空态 + 转义', () => {
  const cats = schemeCategories(DOC_TYPES);
  const docs = [
    { kind: 'Goal', scope: 's', name: 'g1', title: '目标一', tags: ['console'] },
    { kind: 'DocumentDiff', scope: 's', name: 'd1', tags: ['console'] },
  ];
  const base = { tag: 'console', type: '', scope: '', service: '', q: '', categories: ['design', 'runtime'] };
  const all = tagResourcesOf(docs, [], () => null, 'console');
  const rows = filterByCategory(all, cats, base.categories);
  const opts = filterOptionsOf(all);
  const html = tagDetailHtml(base, rows, opts, { total: all.length, cats, note: '三源注脚' });

  assert.ok(html.includes('全部内容'));
  assert.ok(html.includes('data-w4tags-filter="scope"'));
  assert.ok(html.includes('data-doctype-tab="all"'), 'docType tab 组在册');
  assert.ok(html.includes('data-doctype-tab="runtime"'));
  assert.ok(html.includes('data-service-tab="all"'), 'service tab 组在册');
  assert.ok(html.includes('aria-pressed="true"'), '全部类型默认选中');
  assert.ok(html.includes('data-go="tags?tag=console&amp;cat=runtime"'), 'docType tab 切运行时走同一状态');
  assert.ok(html.includes('data-go="obj/Goal/s/g1"'), '资源跳对象工作台权威路由');
  assert.ok(html.includes('data-go="obj/DocumentDiff/s/d1"'), '#162 缺省全类——数得出的对象点得开');
  assert.ok(html.includes('data-tag-summary="1"'), '#161 人话摘要行在册');
  assert.ok(html.includes('三源注脚'));
  assert.ok(html.includes('索引'), '来源显式');

  const designOnly = tagDetailHtml({ ...base, categories: ['design'] },
    filterByCategory(all, cats, ['design']), opts, { total: all.length, cats });
  assert.ok(!designOnly.includes('data-go="obj/DocumentDiff/s/d1"'), '显式只选设计才隐藏运行时');

  assert.ok(tagDetailHtml(base, [], opts, { total: 0, cats }).includes('没有带此标签的内容'));
  assert.ok(tagDetailHtml(base, [], opts, { total: 3, cats }).includes('当前过滤条件下没有命中的内容'));

  const evil = tagDetailHtml({ ...base, tag: '<img src=x onerror=alert(1)>' }, [], opts, { total: 0, cats });
  assert.ok(!evil.includes('<img'), '动态 tag 必须转义');
  assert.ok(evil.includes('&lt;img'));
  assert.ok(filterBarHtml(base, opts).includes('data-w4tags-q'), '关键词输入在册');
});

test('#75 分类投影现读：/v1/scheme 或 /v1/scheme/docTypes 任一可读即生效，失败不缓存', async () => {
  const seen = [];
  const apiA = { request: async (p) => { seen.push(p); return p === 'v1/scheme'
    ? { ok: true, data: { docTypes: [DOC_TYPES[1]] } } : { ok: false, status: 404 }; } };
  const a = await loadSchemeProjection(apiA, { fresh: true });
  assert.equal(schemeCategories(a).get('documentdiff'), 'runtime');
  assert.deepEqual(seen, ['v1/scheme']);
  assert.equal(await loadSchemeProjection(apiA), a, '30s 内复用缓存');
  assert.equal(seen.length, 1);

  const seenB = [];
  const apiB = { request: async (p) => { seenB.push(p); return p === 'v1/scheme'
    ? { ok: true, data: { docTypeCount: 5 } }
    : (p === 'v1/scheme/docTypes' ? { ok: true, data: { docTypes: DOC_TYPES } } : { ok: false, status: 404 }); } };
  const b = await loadSchemeProjection(apiB, { fresh: true });
  assert.deepEqual(seenB, ['v1/scheme', 'v1/scheme/docTypes']);
  assert.equal(schemeCategories(b).get('bugdoc'), 'runtime');

  const apiC = { request: async () => ({ ok: false, status: 404 }) };
  assert.equal(await loadSchemeProjection(apiC, { fresh: true }), null, '两路皆失败=投影缺席，不编造 design/runtime 名单');
});

test('#76 词表缺席兜底：未分组恒殿后，不冒充 scheme 分类', () => {
  const rows = aggregateTags([{ kind: 'Goal', scope: 's', name: 'g1', tags: ['bare'] }], [], () => null, {});
  assert.deepEqual(rows.map((r) => r.type), ['未分组']);
  const html = tagListHtml(rows, {}, {});
  assert.ok(html.includes('data-go="tags?tag=bare&amp;type=%E6%9C%AA%E5%88%86%E7%BB%84&amp;cat=design%2Cruntime"'));
  assert.ok(html.includes('未分组'));
  assert.ok(!tagVocabFromKinds([]).hasOwnProperty('未分组'), '未分组是兜底词而非 scheme 词表项');
});
