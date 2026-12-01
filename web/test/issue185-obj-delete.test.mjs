/* issue185-obj-delete.test.mjs —— #185 对象工作台删除入口验收（纯函数 + 源码锚，零 DOM）：
 * ① api 层 deleteObject（expectRV/reasonRef/scope 显式）已在 api.js 单点；
 * ② 工作台删除=danger 按钮 + 写面同门（snapshot.writeGate 关=置灰）；
 * ③ Workflow 特化护栏：run 数（含在途）/ scheme dispatch 路由引用警示不硬拦；
 * ④ 确认弹层=逐字回显 + 选填 reasonRef；成功后回 objlist 且保留 scope 过滤。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  workflowDeleteImpactOf, workflowDeleteNoticeHtml, deleteNameMatches,
} from '../src/screens/objects.js';
import { createStore } from '../src/core/store.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const ref = { kind: 'Workflow', scope: 'global', name: 'gh-issue-trigger', rv: 7 };
const runs = [
  { run: 1, workflow: 'gh-issue-trigger', status: 'running' },
  { run: 2, workflow: 'gh-issue-trigger', status: 'suspended' },
  { run: 3, workflow: 'gh-issue-trigger', status: 'converged' },
  { run: 4, workflow: 'other-workflow', status: 'running' },
];
const scheme = {
  dispatch: [
    { on: 'DocApplied', for: 'owner:*', dispatch: 'gh-issue-trigger' },
    { on: 'MetricThreshold', for: 'any', dispatch: 'observation-bus' },
  ],
};

test('#185 影响面：run 全量/在途计数 + scheme dispatch 路由引用（缺投影=known=false 不编造）', () => {
  const ctx = { store: { runs: () => runs, get: () => null }, schemeProjection: scheme };
  const im = workflowDeleteImpactOf(ref, ctx);
  assert.equal(im.runCount, 3);
  assert.equal(im.activeCount, 2, 'running+suspended 计入在途');
  assert.ok(im.dispatchRefs.some((x) => x.includes('gh-issue-trigger')), 'dispatch 指向该 workflow=警示行');
  assert.equal(im.schemeKnown, true);

  const noScheme = workflowDeleteImpactOf(ref, { store: { runs: () => runs, get: () => null } });
  assert.equal(noScheme.schemeKnown, false, '投影缺席=不冒充已核对');
  assert.deepEqual(noScheme.dispatchRefs, []);

  const other = workflowDeleteImpactOf({ ...ref, name: 'other-workflow' }, { store: { runs: () => runs, get: () => null }, schemeProjection: scheme });
  assert.equal(other.runCount, 1, '按 workflow 名精确反查');
});

test('#185 确认弹层正文：run 数/在途/路由指向逐条上屏；非 Workflow=空串', () => {
  const html = workflowDeleteNoticeHtml(ref, workflowDeleteImpactOf(ref, {
    store: { runs: () => runs, get: () => null }, schemeProjection: scheme,
  }));
  assert.match(html, /3 条运行记录/);
  assert.match(html, /2 条在途/);
  assert.match(html, /scheme 仍有路由指向/);
  assert.match(html, /警示，不硬拦/);
  const unknown = workflowDeleteNoticeHtml(ref, { runCount: 0, activeCount: 0, dispatchRefs: [], schemeKnown: false });
  assert.match(unknown, /scheme 投影未读到/, '缺席=诚实降级');
  assert.equal(workflowDeleteNoticeHtml({ ...ref, kind: 'Goal' }, {}), '', '非 Workflow 不套特化护栏');
});

test('#185 写面同门：snapshot.writeGate 关=按钮置灰依据；旧快照缺席=不假置灰', () => {
  const store = createStore();
  assert.equal(store.writeGate(), null, '未 init=缺席');
  store.init({ writeGate: { open: false, hint: '--allow-apply' } });
  assert.deepEqual(store.writeGate(), { open: false, hint: '--allow-apply' });
  store.init({ writeGate: { open: true } });
  assert.equal(store.writeGate().open, true);
  store.init({});
  assert.equal(store.writeGate(), null, '旧快照无键=null（后端 405 兜底）');
});

test('#185 源码锚：danger 删除钮/逐字确认/reasonRef/objlist 保留 scope/写面闸', () => {
  const src = readFileSync(new URL('../src/screens/objects.js', import.meta.url), 'utf8');
  assert.match(src, /class="btn btn-ghost btn-danger sm" data-obj-delete/);
  assert.match(src, /objWriteOpenOf\(ctx\)/, '按钮按写面开关判定');
  assert.match(src, /data-obj-del-input/);
  assert.match(src, /data-obj-del-reason/, 'reasonRef 选填框在场');
  assert.match(src, /deleteNameMatches\(typed, ref\.name\)/, '逐字确认未回退');
  assert.match(src, /deleteObject\(ref\.kind, ref\.scope, ref\.name, ref\.rv/, 'expectRV 乐观锁随行');
  assert.match(src, /listUiState\.scope = String\(ref\.scope \|\| 'global'\)/, '删除后保留 scope 过滤');
  assert.match(src, /ctx\.go\('objlist'\)/, '删除后回对象清单');
  assert.equal(deleteNameMatches('gh-issue-trigger', 'gh-issue-trigger'), true);
});
