/* w8manage.test.mjs —— #114 workflow 生效态/可删性/可编辑 YAML/删除 词面纯函数验收：
 * ① wfEnabledOf 生效值三源优先级（effective > spec > 缺省启用）；
 * ② wfDeleteGuardOf undeletable 声明驱动（gh-issue-trigger 类内置=不可删，普通=可删）；
 * ③ wfActiveRunsOf 在途 run 现值判定（suspended/running 计入，终态不计——零编造）；
 * ④ wfApplyPayloadOf Apply 载荷（rawYaml 原文 + face rv 乐观锁 + fieldManager/reasonRef 留痕）。
 * 纯函数零 DOM——机械直测口径。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { wfEnabledOf, wfDeleteGuardOf, wfActiveRunsOf, wfApplyPayloadOf } from '../src/screens/workflow-manage.js';
import { docWriteHintOf, docCrudNoticeHtml, deleteNameMatches, applyPayloadOf } from '../src/screens/objects.js';

test('wfEnabledOf：effective 优先 → spec 兜底 → 缺席=缺省启用（enabled.go (=true) 同源）', () => {
  assert.equal(wfEnabledOf({ effective: { enabled: false }, spec: { enabled: true } }), false, '生效投影优先');
  assert.equal(wfEnabledOf({ spec: { enabled: false } }), false, 'spec.enabled=false=停用');
  assert.equal(wfEnabledOf({ spec: {} }), true, '未声明=缺省启用');
  assert.equal(wfEnabledOf(null), true);
  assert.equal(wfEnabledOf(undefined), true);
  assert.equal(wfEnabledOf({ effective: { scope: 'global' } }), true, 'effective.enabled 缺席');
});

test('wfEnabledOf #473：objects global 行 enabled 声明同源（聚合面 effective 仅系统 override——global-only 文档的停用此前读不到，chip 劈叉成「启用」）', () => {
  // #473 实测词形：Workflow/global/gh-issue-trigger spec.enabled=false、无 override——
  // effective=null、行无 spec 键，旧读面漏读 objects[0].enabled。
  assert.equal(wfEnabledOf({
    effective: null,
    objects: [{ scope: 'global', enabled: false }],
  }), false, 'global 本体行 enabled=false=停用（旧读面显示成「启用」的同源劈叉）');
  assert.equal(wfEnabledOf({
    effective: null,
    objects: [{ scope: 'global', enabled: true }, { scope: 'systems/a', enabled: false }],
  }), false, '系统层显式 override 声明优先于 global 本体（enabled.go EnabledOf 同 precedence）');
  assert.equal(wfEnabledOf({
    effective: { scope: 'systems/a', enabled: true },
    objects: [{ scope: 'global', enabled: false }],
  }), true, '聚合面生效投影仍最优先（override true 压 global false——与引擎判定面同源）');
  assert.equal(wfEnabledOf({ objects: [{ scope: 'global' }] }), true, 'objects 未声明 enabled=缺省启用');
});

test('wfDeleteGuardOf：undeletable 声明=不可删（三形态词位），普通 workflow=可删', () => {
  assert.equal(wfDeleteGuardOf({ undeletable: true }).deletable, false, '行内声明不可删');
  assert.equal(wfDeleteGuardOf({ spec: { undeletable: true } }).deletable, false, 'spec 声明不可删');
  assert.equal(wfDeleteGuardOf({ config: { undeletable: true } }).deletable, false, 'config 词位不可删');
  assert.match(wfDeleteGuardOf({ undeletable: true }).reason, /不可删除/);
  assert.equal(wfDeleteGuardOf({ name: 'gh-issue-trigger' }).deletable, true, '无声明=可删（名单由后端权威把守，前端不硬编码）');
  assert.equal(wfDeleteGuardOf(null).deletable, true);
});

test('wfActiveRunsOf：suspended/running 在途计入；终态/未知不计（零编造）', () => {
  const runs = [
    { run: 1, status: 'running' }, { run: 2, status: 'suspended' }, { run: 3, status: 'done' },
    { run: 4, status: 'failed' }, { run: 5, status: 'canceled' }, { run: 6, status: 'converged' },
    { run: 7 }, {},
  ];
  assert.deepEqual(wfActiveRunsOf(runs).map((r) => r.run), [1, 2]);
  assert.equal(wfActiveRunsOf([]).length, 0);
  assert.equal(wfActiveRunsOf(null).length, 0);
  assert.equal(wfActiveRunsOf(undefined).length, 0);
});

test('wfApplyPayloadOf：Workflow kind + face rv 乐观锁 + 原文透传 + 留痕字段显式', () => {
  const p = wfApplyPayloadOf({ primaryScope: 'systems/dev', primaryRv: 7 }, 'demo-wf', 'apiVersion: core/v1\nkind: Workflow\n');
  assert.equal(p.kind, 'Workflow');
  assert.equal(p.scope, 'systems/dev');
  assert.equal(p.name, 'demo-wf');
  assert.equal(p.resourceVersion, 7, 'rv 期望随行（乐观锁）');
  assert.equal(p.content, 'apiVersion: core/v1\nkind: Workflow\n');
  assert.equal(p.fieldManager, 'console:workflow-page');
  assert.equal(p.reasonRef, 'workflow-page-yaml:demo-wf');
  const bare = wfApplyPayloadOf(null, 'x', 'a: 1');
  assert.equal(bare.scope, 'global');
  assert.equal(bare.resourceVersion, 0, 'rv 缺席=0（rv=0 出厂准入语义不变）');
});

test('#114 写面失败补注 docWriteHintOf：status 判别词位（零吞错误）', () => {
  assert.match(docWriteHintOf(403), /受保护/);
  assert.match(docWriteHintOf('409'), /版本冲突/);
  assert.match(docWriteHintOf(405), /写通路未开启/);
  assert.match(docWriteHintOf(501), /删除能力/);
  assert.match(docWriteHintOf(404), /不在册/);
  assert.equal(docWriteHintOf(500), '');
  assert.equal(docWriteHintOf(0), '');
  assert.equal(docCrudNoticeHtml(''), '');
  assert.match(docCrudNoticeHtml('<b>回执</b>'), /class="small faint"/, '回执条带样式槽');
});

test('#114 删除逐字确认与 Apply 载荷：既有单源不被旁路（objects.js 同链）', () => {
  assert.equal(deleteNameMatches(' demo-wf ', 'demo-wf'), true);
  assert.equal(deleteNameMatches('Demo-WF', 'demo-wf'), false);
  const p = applyPayloadOf({ kind: 'Goal', scope: 'global', name: 'g', rv: 3 }, 'x: 1', 'console:object-apply', 'apply:g');
  assert.equal(p.resourceVersion, 3);
});
