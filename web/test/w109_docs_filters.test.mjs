/* w109_docs_filters.test.mjs —— #109 文档库筛选栏重做机械回归（纯函数零 DOM）：
 * ①四维交叉过滤（scope/system/category/kind + q/tag）任意 all/具体值组合；
 * ②缺省降级（system 无投影只 all、投影缺席不伪造）；③默认 core scope 投影/域降级；
 * ④四排渲染顺序与默认选中态（design / all system / 全部 kind）；⑤空态诚实（≠「暂无文档」）；
 * ⑥顶部描述+打开对话 chip 零 DOM（源码与渲染 HTML 双证）。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  docsFilterDefaults, docsFacets, docsSystemOf, filterDocs, docsFilterBarHtml, docsEmptyHtml,
} from '../src/screens/misc.js';
import { schemeCategories } from '../src/screens/tags.js';

const DOC_TYPES = [
  { name: 'Goal', category: 'design', exportDefault: true },
  { name: 'DesignDoc', category: 'design', exportDefault: true },
  { name: 'DriftReport', category: 'runtime', exportDefault: false },
  { name: 'WorkflowPlan', category: 'runtime', exportDefault: false },
];
const cats = schemeCategories(DOC_TYPES);

const objs = [
  { kind: 'Goal', scope: 'systems/core', name: 'core-goal', rv: 1, raw: { spec: { services: ['core-agent'] } } },
  { kind: 'DesignDoc', scope: 'systems/demo', name: 'demo-doc', rv: 2, raw: { ownerRefs: ['ServiceDesc/systems/demo/demo-agent'] } },
  { kind: 'DriftReport', scope: 'systems/core', name: 'core-drift', rv: 3, raw: { spec: { services: ['core-agent'] } } },
  { kind: 'WorkflowPlan', scope: 'global', name: 'global-wp', rv: 4 }, // 运行时 + global
];
const TAGS = { 'Goal|systems/core|core-goal': ['alpha', 'spec'] };
const ctx = { store: { get: () => null, cachedDoc: () => null } };
const deps = {
  cats,
  systemOf: (o) => docsSystemOf(o, ctx),
  tagsOf: (o) => TAGS[(o && o.kind) + '|' + (o && o.scope) + '|' + (o && o.name)] || [],
};
const names = (rows) => rows.map((o) => o.name).sort();

test('#109 缺省态：scope 未播种 / system=all / 设计 / 全部 kind', () => {
  const d = docsFilterDefaults();
  assert.equal(d.scope, undefined, 'scope 首渲染前未播种');
  assert.equal(d.system, '', 'all 哨兵');
  // #311 默认视图重设计：category 缺省=''（全部）——过滤是收窄手段不是命中前提；
  // 旧缺省 design 让运行时对象全被收窄（四维看似全放行仍空的实证根因）。
  assert.equal(d.category, '', '缺省=全部（#311 默认视图）');
  assert.equal(d.kind, '', '全部 kind');
});

test('#109 四维交叉过滤：各维度 all/具体值组合命中一致', () => {
  // 默认设计 + core scope：仅设计类 core 对象（runtime 的 core-drift 被剔除）
  assert.deepEqual(names(filterDocs(objs, { category: 'design', scope: 'systems/core' }, deps)), ['core-goal']);
  // scope=all + 运行时：core-drift + global-wp
  assert.deepEqual(names(filterDocs(objs, { category: 'runtime', scope: '' }, deps)), ['core-drift', 'global-wp']);
  // 四维全 all（category 不设=不过滤）+ kind 具体值
  assert.deepEqual(names(filterDocs(objs, { scope: '', system: '', kind: 'Goal' }, deps)), ['core-goal']);
  // scope + system 交叉：demo-doc 同时满足 systems/demo 与 demo-agent
  assert.deepEqual(names(filterDocs(objs, { category: 'design', scope: 'systems/demo', system: 'demo-agent' }, deps)), ['demo-doc']);
  // system 具体值只命中带该显式系统归属的对象
  assert.deepEqual(names(filterDocs(objs, { scope: '', system: 'core-agent' }, deps)), ['core-drift', 'core-goal']);
});

test('#109 交叉过滤叠加 q/tag（与旧搜索维度共存，单一管线）', () => {
  assert.deepEqual(names(filterDocs(objs, { scope: '', q: 'CORE' }, deps)), ['core-drift', 'core-goal']);
  assert.deepEqual(names(filterDocs(objs, { scope: '', tag: 'alpha' }, deps)), ['core-goal']);
  assert.deepEqual(names(filterDocs(objs, { scope: '', tag: 'ALPHA', kind: 'Goal' }, deps)), ['core-goal']);
});

test('#109 缺省降级：system 无投影只显示 all；投影缺席不伪造选项', () => {
  const plain = [
    { kind: 'Goal', scope: 'global', name: 'g1', rv: 1 },
    { kind: 'Goal', scope: 'global', name: 'g2', rv: 2 },
  ];
  const f = docsFacets(plain, ctx);
  assert.deepEqual(f.systems, [], '无 ownerRefs/spec.services/scheme systems → 零系统选项');
  const html = docsFilterBarHtml(f, docsFilterDefaults(), ['Goal']);
  const sysRow = html.match(/data-docs-filter-row="system"[^]*?(?=data-docs-filter-row="category")/)[0];
  assert.equal((sysRow.match(/data-docs-system=/g) || []).length, 1, 'system 排只有 all 一个 chip');
  assert.deepEqual(names(filterDocs(plain, { system: 'ghost' }, deps)), [], '选取不存在的系统=诚实零命中');
});

test('#109 默认 scope：scheme scopes 投影优先；无投影=默认 all（T-UI-01 修 0 篇假象）', () => {
  // T-UI-01（2026-12-04）：无显式投影=默认 all（''）——旧「首个域 scope 降级」让
  // #/docs 打开即被字母序第一个 scope 收窄，看起来 0 篇假象。
  assert.equal(docsFacets(objs, ctx).defaultScope, '');
  // scheme 投影显式给定 → 用投影首个在册值
  const projCtx = { store: { get: (k) => (k === 'scopes' ? ['systems/demo', 'systems/core'] : null), cachedDoc: () => null } };
  assert.equal(docsFacets(objs, projCtx).defaultScope, 'systems/demo');
  // ctx.coreScope 显式注入优先
  assert.equal(docsFacets(objs, { ...ctx, coreScope: 'global' }).defaultScope, 'global');
  // 空在册 → all
  assert.equal(docsFacets([], ctx).defaultScope, '');
  assert.deepEqual(docsFacets([], ctx).scopes, []);
});

test('#109 四排渲染顺序 + 默认选中态（scope→system→运行时/核心→kind）', () => {
  const f = docsFacets(objs, ctx);
  const filter = { ...docsFilterDefaults(), scope: f.defaultScope }; // 模拟首渲染播种（默认=all）
  const html = docsFilterBarHtml(f, filter, ['Goal', 'DriftReport']);
  const order = [...html.matchAll(/data-docs-filter-row="([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(order, ['scope', 'system', 'category', 'kind'], '四排顺序固定');
  assert.match(html, /class="fchip on" data-docs-scope=""/, '默认 scope=all 选中（T-UI-01）');
  assert.match(html, /class="fchip on" data-docs-system=""/, '默认 system=all 选中');
  assert.match(html, /class="fchip on" data-docs-category=""/, '默认分类=全部选中（#311 默认视图）');
  assert.match(html, /class="fchip on" data-docs-kind=""/, '默认全部 kind 选中');
  assert.ok(html.indexOf('运行时') > html.indexOf('设计(核心)'), '运行时在设计之后（切换排）');
});

test('#109 空态诚实：交叉零命中 ≠ 快照暂无文档', () => {
  const poolEmpty = docsEmptyHtml(true);
  const noHit = docsEmptyHtml(false);
  assert.match(poolEmpty, /暂无文档/);
  assert.match(noHit, /当前过滤条件下无命中/);
  assert.ok(!noHit.includes('暂无文档'), '过滤零命中不冒充暂无文档');
  const filter = { category: 'design', scope: 'global' }; // global 仅有 runtime 的 global-wp
  assert.equal(filterDocs(objs, filter, deps).length, 0, '交叉确实零命中');
});

test('#109 顶部描述卡片 + 打开对话 chip 零 DOM', () => {
  const source = readFileSync(new URL('../src/screens/misc.js', import.meta.url), 'utf8');
  assert.ok(!source.includes('新建文档：在对话中提出需求'), '描述原文已从源码移除');
  assert.ok(!source.includes('chat/core-headless'), '打开对话 chip 已从源码移除');
  const html = docsFilterBarHtml(docsFacets(objs, ctx), docsFilterDefaults(), ['Goal']);
  assert.ok(!html.includes('新建文档'), '渲染面无描述 DOM');
  assert.ok(!html.includes('打开对话'), '渲染面无打开对话 chip');
});
