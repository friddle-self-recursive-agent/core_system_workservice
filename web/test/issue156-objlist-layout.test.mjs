/* issue156-objlist-layout.test.mjs —— #156 对象工作台重排验收（纯函数/纯 HTML，零 DOM）：
 * 一层 scope（scheme/快照投影自识别默认值）+ tag 位预留；二层 service tab；
 * 右侧即时搜索（filterRunsOf 同族）；左 kind 列表计数徽标 / 右过滤结果；空结果诚实词形。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  objlistScopeFacets, objlistSearchOf, objlistRows, objlistScreenHtml, objlistServiceOf,
} from '../src/screens/objects.js';

const objs = [
  { kind: 'Goal', scope: 'core', name: 'root', rv: 1 },
  { kind: 'Task', scope: 'core', name: 'build', rv: 2 },
  { kind: 'Agent', scope: 'systems/alpha', name: 'worker', rv: 3 },
  { kind: 'Goal', scope: 'global', name: 'shared', rv: 4 },
];
const idx = new Map([
  ['Goal|core|root|1', { tags: ['domain:core'], service: 'core-svc', content: '' }],
  ['Task|core|build|2', { tags: [], service: 'core-svc', content: '' }],
  ['Agent|systems/alpha|worker|3', { tags: [], service: 'alpha', content: '' }],
  ['Goal|global|shared|4', { tags: [], service: 'global', content: '' }],
]);
const ctx = { store: { kinds: () => [], get: (k) => (k === 'scopes' ? ['core', 'systems/alpha'] : null) } };

test('#156 默认 scope 从 scheme/快照投影自识别，前端零硬编码', () => {
  const f = objlistScopeFacets(objs, ctx);
  assert.deepEqual(f.scopes, ['core', 'global', 'systems/alpha']);
  assert.equal(f.defaultScope, 'core');
  const injected = objlistScopeFacets(objs, { schemeProjection: { scopes: ['systems/alpha'] } });
  assert.equal(injected.defaultScope, 'systems/alpha', '换一个投影值即跟着换，不写死某个 scope 名');
  const self = objlistScopeFacets(objs, { view: 'core', scope: 'global' });
  assert.equal(self.defaultScope, 'global', '当前 core 视图的显式 scope 是权威');
  assert.equal(objlistScopeFacets([], ctx).defaultScope, '', '在册空=无默认（全部），不编造');
});

test('#156 搜索=filterRunsOf 同族纯函数：大小写不敏感 + 名称/关键词 + 零命中空表', () => {
  const rows = [
    { kind: 'Goal', scope: 'core', name: 'Root Plan' },
    { kind: 'Task', scope: 'global', name: 'build' },
  ];
  assert.deepEqual(objlistSearchOf(rows, 'root').map((r) => r.name), ['Root Plan']);
  assert.deepEqual(objlistSearchOf(rows, 'global').map((r) => r.name), ['build']);
  assert.equal(objlistSearchOf(rows, '').length, 2, '空关键词=原表（不改源数组）');
  assert.equal(objlistSearchOf(rows, 'nope').length, 0, '零命中不冒充全量');
});

test('#156 左 kind 列表 / 二层 service tab 计数：自身维度不计入，其余维度联动', () => {
  const core = objlistRows(objs, { scope: 'core', page: 1 }, ctx, idx);
  assert.deepEqual(core.kinds, [{ value: 'Goal', count: 1 }, { value: 'Task', count: 1 }]);
  assert.deepEqual(core.services, [{ value: 'core-svc', count: 2 }]);
  const global = objlistRows(objs, { scope: 'global', page: 1 }, ctx, idx);
  assert.deepEqual(global.kinds, [{ value: 'Goal', count: 1 }], 'scope 切换后左栏计数联动刷新');
  assert.deepEqual(global.services, [{ value: 'global', count: 1 }]);
  const picked = objlistRows(objs, { scope: 'core', kind: 'Goal', page: 1 }, ctx, idx);
  assert.equal(picked.total, 1, '点左栏 kind 后右栏只留命中');
  assert.equal(picked.kinds.find((k) => k.value === 'Task').count, 1, '左栏计数不因自身选中而消失');
  const stacked = objlistRows(objs, { scope: 'core', service: 'core-svc', q: 'build', page: 1 }, ctx, idx);
  assert.deepEqual(stacked.rows.map((r) => r.ref.name), ['build'], '各维过滤同状态叠加');
});

test('#156 清单 HTML：一层 scope 胶囊 + tag 位 + 二层 service tab + 左右布局 + 空态', () => {
  const view = objlistRows(objs, { scope: 'core', page: 1 }, ctx, idx);
  const html = objlistScreenHtml(view, {
    scope: 'core', scopeValues: ['core', 'global', 'systems/alpha'], tagValues: ['domain:core'],
    q: '', service: 'core-svc', categories: ['design'],
  }, null);
  assert.match(html, /class="ob-ctx obj-filter-bar" data-objs-bar/, '旧工具条锚保留');
  assert.match(html, /data-objs-tier="scope"/);
  assert.match(html, /data-objs-scope[^>]*class="inp obj-pill"|class="inp obj-pill" data-objs-scope/, 'scope=圆角胶囊下拉');
  assert.match(html, /data-objs-tag-pad/, 'tag 选择按钮位预留可见（禁用态）');
  assert.match(html, /data-objs-tier="service"/);
  assert.match(html, /data-objs-service="core-svc"/);
  assert.match(html, /data-objs-cols/);
  assert.match(html, /data-objs-kinds[\s\S]*data-objs-kind="Goal"[\s\S]*obj-kind-count">1/, '左 kind 列表带计数徽标');
  assert.match(html, /data-objs-results[\s\S]*data-go="obj\/Goal\/core\/root"/, '右栏=过滤后对象表');
  assert.match(html, /data-objs-q/, '右侧搜索框在场');
  assert.match(html, /data-objs-tag/);
  const empty = objlistScreenHtml(objlistRows(objs, { q: 'nope', page: 1 }, ctx, idx), { q: 'nope' }, null);
  assert.match(empty, /当前过滤无命中/, '空结果显式词形，不冒充快照为空');
});

test('#156 关键词含对象自带 tag（ref/行投影携带时）=tag 维度可搜，不额外请求', () => {
  const rows = [
    { kind: 'Goal', scope: 'core', name: 'root', tags: ['domain:core'] },
    { kind: 'Task', scope: 'core', name: 'build', tags: ['kind:ci'] },
  ];
  assert.deepEqual(objlistSearchOf(rows, 'domain').map((r) => r.name), ['root']);
  assert.deepEqual(objlistSearchOf(rows, 'ci').map((r) => r.name), ['build']);
});

test('#156 二层 service 归属：正文 ownerRefs 的 ServiceDesc 优先，缺席才按 scope 推', () => {
  const owner = '---\nownerRefs: [{kind: ServiceDesc, name: developer-system}]\n---\n# 正文';
  assert.equal(objlistServiceOf({ kind: 'Rule', scope: 'core', name: 'r' }, owner), 'developer-system');
  assert.equal(objlistServiceOf({ kind: 'Agent', scope: 'systems/alpha', name: 'worker' }, ''), 'alpha');
  assert.equal(objlistServiceOf({ kind: 'Agent', scope: 'global', name: 'g' }, 'no yaml'), 'global');
});

test('#156 交互接线源码锚：scope 切换/即时搜索/左 kind/二层 service 均走同一状态重绘', () => {
  const src = readFileSync(new URL('../src/screens/objects.js', import.meta.url), 'utf8');
  assert.match(src, /\['scope', 'tag'\]\.forEach/, '一层 scope 下拉切换即刷新');
  assert.match(src, /data-objs-q/, '右侧搜索框接线');
  assert.match(src, /setTimeout\(\(\) => read\(\{ focusQ: true, caret \}\), 140\)/, '搜索防抖 + 光标归还');
  assert.match(src, /data-objs-kind/, '左栏 kind 点击过滤');
  assert.match(src, /data-objs-service/, '二层 service tab 点击过滤');
  assert.match(src, /service: objlistServiceOf\(o, content\)/, '清单 service 索引与 ownerRefs 投影同源');
  assert.match(src, /data-objs-tag-pad disabled/, 'tag 按钮位预留可见（禁用态）');
});
