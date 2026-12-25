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
  objDeleteAction, objEditScreenHtml,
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
    { on: 'SystemChannel', for: 'owner:*', dispatch: 'gh-issue-trigger' },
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
  assert.equal(noScheme.schemeKnown, false, '投影缺席=');
  assert.deepEqual(noScheme.dispatchRefs, []);

  const other = workflowDeleteImpactOf({ ...ref, name: 'other-workflow' }, { store: { runs: () => runs, get: () => null }, schemeProjection: scheme });
  assert.equal(other.runCount, 1, '按 workflow 名精确反查');
});

test('#185 确认弹层正文：run 数/在途/路由指向逐条展示；非 Workflow=空串', () => {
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
  assert.equal(objDeleteAction(ref).variant, 'danger');
  assert.match(src, /objWriteOpenOf\(ctx\)/, '按钮按写面开关判定');
  assert.match(src, /data-obj-del-input/);
  assert.match(src, /data-obj-del-reason/, 'reasonRef 选填框在场');
  assert.match(src, /deleteNameMatches\(typed, ref\.name\)/, '逐字确认未回退');
  assert.match(src, /deleteObject\(ref\.kind, ref\.scope, ref\.name, ref\.rv/, 'expectRV 乐观锁随行');
  assert.match(src, /listUiState\.scope = String\(ref\.scope \|\| 'global'\)/, '删除后保留 scope 过滤');
  assert.match(src, /ctx\.go\('objlist'\)/, '删除后回对象清单');
  assert.equal(deleteNameMatches('gh-issue-trigger', 'gh-issue-trigger'), true);
});

test('#185 i18n en 齐：删除路径形态全部有英文', () => {
  const en = JSON.parse(readFileSync(new URL('../src/core/locales/en.json', import.meta.url), 'utf8'));
  const keys = [
    '删除', '删除对象', '删除本对象（需输入对象名二次确认）', '将永久删除 ',
    '（含版本历史留痕）。此操作不可撤销；请输入对象名确认：', '删除原因（选填，落 apply_log reasonRef）',
    '删除失败：', '对象名未逐字匹配——删除未执行。', '对象已删除，但快照刷新失败——重进页面即收敛。',
    '对象已生效（', '写面关断（--allow-apply 未开启）——删除不可用（与后端 405 同源）。',
    '该 workflow 现有 ', ' 条在途（running/suspended）——建议先停用并等待收尾。', '（无在途运行）。',
    'scheme 仍有路由指向：', '——删除后这些入口会落到空对象（警示，不硬拦）。',
    'scheme dispatch 表当前未指向该 workflow。', 'scheme 投影未读到——本次未能核对 dispatch 引用；删除仍由后端校验。',
  ];
  for (const k of keys) {
    assert.ok(typeof en[k] === 'string' && en[k].trim() !== '', 'EN 缺译：' + k);
  }
});

test('#185 删除入口挂真实路由屏：renderEditor 注入按钮并绑定删除（旧 renderScreen 死代码不算）', () => {
  const src = readFileSync(new URL('../src/screens/objects.js', import.meta.url), 'utf8');
  assert.match(src, /objEditScreenHtml\(ref, display, edit, session, related, brief,\s*read.ok && edit.editable \? objDeleteAction\(ref, ctx\)/,
    '真实编辑屏 HTML 必须收到删除按钮');
  assert.match(src, /querySelector\('\[data-obj-delete\]'\)[\s\S]{0,160}deleteCurrentObject\(el, ctx, ref\)/,
    '真实编辑屏必须绑定删除动作');
  assert.match(src, /data-obj-crud-msg/, '删除失败/冲突提示有落点');

  const closed = createStore();
  closed.init({ writeGate: { open: false, hint: '--allow-apply' } });
  const off = objDeleteAction(ref, { store: closed });
  assert.match(off.attrs, /data-obj-delete/, '写面关断仍出按钮（置灰）');
  assert.match(off.attrs, / disabled/, '写面关断=置灰');
  assert.match(off.title, /写面关断（--allow-apply 未开启）/, 'title 与后端 405 同源形态');

  const open = objDeleteAction(ref, { store: { writeGate: () => ({ open: true }) } });
  assert.doesNotMatch(open.attrs, / disabled/, '写面开=可点');

  const screen = objEditScreenHtml(ref, 'kind: Workflow\n', { editable: true, word: '可编辑', reason: '' },
    { rows: [], drafts: [], changed: false }, '', '', off);
  assert.match(screen, /data-kit-more[\s\S]*class="dropdown-item kit-danger"[^>]*data-obj-delete disabled/, '删除按钮出现在真实编辑屏');
  assert.match(screen, /data-obj-crud-msg/, '失败回执槽在真实编辑屏');
  assert.doesNotMatch(objEditScreenHtml(ref, 'kind: Workflow\n', { editable: true, word: '可编辑', reason: '' },
    { rows: [], drafts: [], changed: false }, '', ''), /data-obj-delete/, '纯函数默认不硬塞删除钮');
});
