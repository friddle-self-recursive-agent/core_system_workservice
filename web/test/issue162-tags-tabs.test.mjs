/* issue162-tags-tabs.test.mjs —— #162 机械回归：
 * ① chip 点开与三源计数同域（数得出的对象点得开、链接在册可跳）；
 * ② docType/service 两组 tab 与 tag 条件叠加、同一状态纯函数；
 * ③ 空 tag 显式空态；④ #161 人话摘要行。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';

import { createRouter, parseHash } from '../src/core/router.js';
import { objRoute } from '../src/render/chips.js';
import {
  parseTagQuery, detailRouteOf, aggregateTags, tagResourcesOf, detailRowsOf,
  schemeCategories, filterOptionsOf, tagListHtml, tagDetailHtml, filterBarHtml, humanSummaryOf,
} from '../src/screens/tags.js';

const CATS = schemeCategories([
  { name: 'Acceptance', category: 'design' },
  { name: 'Goal', category: 'design' },
  { name: 'BugDoc', category: 'runtime' },
  { name: 'DeliveryLog', category: 'runtime' },
]);
const docs = [
  { kind: 'Acceptance', scope: 'systems/core', name: 'acc-1', title: '验收：标签可点开', tags: ['acceptance'], summary: '验收清单可点开看对象' },
  { kind: 'BugDoc', scope: 'systems/alpha', name: 'bug-2', tags: ['acceptance'], description: '验收关联缺陷已修复' },
  { kind: 'Goal', scope: 'systems/core', name: 'goal-1', tags: ['acceptance'] },
  { kind: 'BugDoc', scope: 'systems/core', name: 'bug-1', tags: ['bug'], description: '点开空态已修' },
  { kind: 'DeliveryLog', scope: 'global', name: 'dlv-1', tags: ['delivery'] },
];
const objs = [];
const cached = () => null;
const ctx = { store: { cachedDoc: () => null } };

test('#162 chip 点开：计数与展开同数据源，路由落 tags 屏，挂载对象全可见（含运行时）', () => {
  const rows = aggregateTags(docs, objs, cached, {});
  const acc = rows.find((r) => r.tag === 'acceptance');
  assert.equal(acc.n, 3, '三源按对象键去重后的计数');

  const listHtml = tagListHtml(rows, {}, { type: '' });
  assert.ok(listHtml.includes('data-go="tags?tag=acceptance&amp;type=%E6%9C%AA%E5%88%86%E7%BB%84&amp;cat=design%2Cruntime"'),
    'chip 默认带 design+runtime 全类状态——不再「数得出点不开」');

  const route = detailRouteOf('acceptance', {});
  const st = parseTagQuery('#/' + route);
  assert.deepEqual(st.categories, ['design', 'runtime']);
  const router = createRouter().route('tags', () => {});
  assert.equal(router.resolve(parseHash('#/' + route)).r.pattern, 'tags', '查询串仍落已注册 tags 屏（#142 不造不可达路由）');

  const res = tagResourcesOf(docs, objs, cached, 'acceptance');
  assert.equal(res.length, acc.n, '展开清单与计数同一数据源');
  const shown = detailRowsOf(docs, objs, cached, st, CATS, ctx);
  assert.equal(shown.length, acc.n, '点开即见全部挂载对象');
  assert.deepEqual(shown.map((r) => r.name).sort(), ['acc-1', 'bug-2', 'goal-1']);

  const detailHtml = tagDetailHtml(st, shown, filterOptionsOf(res, ctx), { total: res.length, cats: CATS });
  shown.forEach((r) => assert.ok(detailHtml.includes('data-go="' + objRoute(r.kind, r.scope, r.name) + '"'),
    r.name + ' 的详情链接在册'));
  assert.ok(detailHtml.includes('data-tag-summary="1"'), '每行带人话摘要（#161）');
});

test('#162 docType/service 两组 tab：切换即时过滤、与 tag 叠加、同一状态纯函数', () => {
  const st = { tag: 'acceptance', type: '', scope: '', service: '', q: '', categories: ['design', 'runtime'] };
  const all = tagResourcesOf(docs, objs, cached, st.tag);
  const opts = filterOptionsOf(all, ctx);
  const bar = filterBarHtml(st, opts);
  ['all', 'design', 'runtime'].forEach((v) => assert.ok(bar.includes('data-doctype-tab="' + v + '"'), 'docType tab ' + v));
  ['all', 'alpha', 'core'].forEach((v) => assert.ok(bar.includes('data-service-tab="' + v + '"'), 'service tab ' + v));
  assert.ok(bar.includes('data-go="tags?tag=acceptance&amp;cat=runtime"'), 'docType tab 切运行时仍是同一 tag');
  assert.ok(bar.includes('data-go="tags?tag=acceptance&amp;service=alpha&amp;cat=design%2Cruntime"'), 'service tab 与 tag 叠加');

  const names = (s) => detailRowsOf(docs, objs, cached, s, CATS, ctx).map((r) => r.name).sort();
  assert.deepEqual(names(st), ['acc-1', 'bug-2', 'goal-1']);
  assert.deepEqual(names({ ...st, categories: ['design'] }), ['acc-1', 'goal-1']);
  assert.deepEqual(names({ ...st, categories: ['runtime'] }), ['bug-2']);
  assert.deepEqual(names({ ...st, service: 'alpha' }), ['bug-2']);
  assert.deepEqual(names({ ...st, categories: ['runtime'], service: 'alpha' }), ['bug-2']);
  assert.deepEqual(names({ ...st, categories: ['design'], service: 'alpha' }), []);
});

test('#162 空 tag 显式空态（零命中不装假、不编造链接）', () => {
  const st = { tag: 'ghost', type: '', scope: '', service: '', q: '', categories: ['design', 'runtime'] };
  const all = tagResourcesOf(docs, objs, cached, st.tag);
  assert.equal(all.length, 0);
  const html = tagDetailHtml(st, [], filterOptionsOf(all, ctx), { total: 0, cats: CATS, face: { status: 'ok' } });
  assert.ok(html.includes('没有带此标签的内容'));
  assert.ok(html.includes('三源索引/对象/正文均未标注此标签'));
  assert.ok(!html.includes('data-go="obj/'), '空态不造任何对象链接');
});

test('#161 人话摘要：显式字段优先，缺席诚实兜底不冒充正文', () => {
  assert.equal(humanSummaryOf({ summary: '  验收  清单\n可点开 ' }, 'acceptance'), '验收 清单 可点开');
  assert.equal(humanSummaryOf({ raw: { spec: { description: '验收关联缺陷' } } }, 'acceptance'), '验收关联缺陷');
  const fallback = humanSummaryOf({ kind: 'BugDoc', name: 'b' }, 'bug');
  assert.ok(fallback.includes('#bug') && fallback.includes('对象'), '兜底人话词形含 tag 与对象');
});
