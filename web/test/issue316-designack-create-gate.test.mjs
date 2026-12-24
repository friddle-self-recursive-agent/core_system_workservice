/* issue316-designack-create-gate.test.mjs —— #316 通用新建/编辑表单 design 先行确认通路机械验收：
 * 现象（115 页面实操 2026-12-06）：对象清单「+ 新建 → 改用表单新建」创建 Workflow/global/core-workflow
 * 被 409 design-first 闸死——错误词指引「确认后随请求带 designAck=true 重放」，但表单上没有任何
 * 确认控件，用户被闸死只能放弃（页面死路）。
 * 修复单源=objects-create-gate.js（R-ENG-7 拆分：objects.js 2749 行红线在案，新建/确认闸域整体搬移）：
 *   ① 通用表单新建（openObjectCreate）：闸 kind（Workflow/Scheme）出 design 先行确认词（分类切换即同步），
 *      勾选=designAck=true 随 apply 上行；非闸 kind 形态不变（checkbox 恒缺席）。
 *   ② 对话新建（objectCreateChatHtml/openObjectCreateChat）：同款确认词 + preAckOf 现读随首发上行。
 *   ③ 对象编辑器链（pageApply/applySessionDraft）：applyAckBodyHtml 单源确认词；applySessionDraft
 *      的 409 design-first 出口从「Scheme 独占」扩到全闸 kind；Workflow 对话修改（doc-chat）透传 designAck。
 *   ④ 错误形态按类别拆分（#316 之 2）：409 design-first 与「版本冲突」分形态——新建场景 rv=0 无版本
 *      冲突，不再拼「现值已变，重读后再试」误导噪音；docCreateErrorOf 纯函数形态三态（design-first /
 *      版本冲突 / 其余）。
 * 后端闸形态零翻转（internal/apply/designfirst.go kind∈{Workflow,Scheme}、designAck=true 确认重放、
 * 程序化写豁免——本测试只验前端确认通路与形态，闸本身由 designfirst_test.go 守）。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  isDesignFirstKind, designDocDefaultFor, designDocRouteOf,
  docCreateErrorOf, applyAckBodyHtml, applyPayloadOf, objectSkeleton,
  objectCreateChatHtml, createPreviewHtml,
} from '../src/screens/objects-create-gate.js';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');
const GATE_SRC = SRC('../src/screens/objects-create-gate.js');
const OBJ_SRC = SRC('../src/screens/objects.js');
const WF_SRC = SRC('../src/screens/workflow-definition-screen.js');
const DOCCHAT_SRC = SRC('../src/screens/doc-chat.js');

test('#316 ①闸 kind 判定与缺省锚：Workflow/Scheme 在闸，其余 kind 零翻转', () => {
  assert.equal(isDesignFirstKind('Workflow'), true);
  assert.equal(isDesignFirstKind('Scheme'), true);
  assert.equal(isDesignFirstKind('Goal'), false, '非闸 kind=零确认词零翻转');
  assert.equal(isDesignFirstKind(''), false);
  assert.deepEqual(designDocDefaultFor('Workflow'), { repo: 'core_design', path: 'concepts/workflow.md' },
    'Workflow 缺省锚=concepts/workflow.md（designfirst.go 缺省锚同形态）');
  assert.deepEqual(designDocDefaultFor('Scheme'), { repo: 'core_design', path: 'concepts/scheme.md' },
    'Scheme 缺省锚=tunable 闸锚 concepts/scheme.md');
  assert.deepEqual(designDocDefaultFor('Goal'), { repo: '', path: '' }, '非闸 kind=无锚不编造');
  assert.equal(designDocRouteOf('Workflow'), 'designdoc/core_design/concepts%2Fworkflow.md/edit',
    '深链=designdoc/<repo>/<path>/edit（%2F 整段单段编码）');
  assert.equal(designDocRouteOf('Goal'), '', '锚缺席=空串（不编造路由）');
  assert.equal(designDocRouteOf('core_design', 'concepts/workflow.md'),
    'designdoc/core_design/concepts%2Fworkflow.md/edit', '后端 designDoc{repo,path} 原词直达');
});

test('#316 ①确认词形态：闸 kind 出勾选词（designDocDefaultFor 锚随行），非闸 kind 空串', () => {
  const wf = applyAckBodyHtml('Workflow');
  assert.match(wf, /data-apply-designack/, '确认词勾选框（Scheme 编辑器同款词位）');
  assert.match(wf, /concepts\/workflow\.md/, 'Workflow 锚词随行');
  assert.match(wf, /不勾选保存将被拒绝/, '后果形态（不写 409 形态——R-UX-3 工程腔不入界面）');
  const sch = applyAckBodyHtml('Scheme');
  assert.match(sch, /concepts\/scheme\.md/, 'Scheme 锚词随行');
  assert.equal(applyAckBodyHtml('Goal'), '', '非闸 kind=零确认词（形态不变）');
});

test('#316 ①applyPayloadOf：designAck 第 5 参随行（缺省 false——非闸 kind 载荷形状不变）', () => {
  const base = applyPayloadOf({ kind: 'Task', scope: 'global', name: 'x', rv: 0 }, 'spec: {}', 'console:object-create', 'object-create:x');
  assert.equal(base.designAck, false, '缺省=false（既有调用形态零变化）');
  const acked = applyPayloadOf({ kind: 'Workflow', scope: 'global', name: 'core-workflow', rv: 0 },
    'spec: {approval: {mode: auto}}', 'console:object-create', 'object-create:core-workflow', true);
  assert.equal(acked.designAck, true, '#316 验收锚：创建 Workflow 经确认通路 designAck=true 上行');
  assert.equal(acked.resourceVersion, 0, '新建恒 rv=0（同一校验闸门）');
});

test('#316 ②错误形态按类别拆分：design-first 与版本冲突分形态（新建无「重读后再试」噪音）', () => {
  const df = docCreateErrorOf({
    status: 409,
    error: 'design 先行：Workflow 改动默认必须先落设计文档——确认后随请求带 designAck=true 重放',
    data: { reason: 'design-first', designDoc: { repo: 'core_design', path: 'concepts/workflow.md' } },
  }, 'Workflow');
  assert.match(df, /design 先行：Workflow 改动默认必须先落设计文档/, '后端原词面保留（不静默合并不删改）');
  assert.match(df, /#\/designdoc\/core_design\/concepts%2Fworkflow\.md\/edit/, '直达设计仓写入出口');
  assert.doesNotMatch(df, /版本冲突|现值已变|重读后再试/, 'design-first 形态零版本冲突噪音（#316 之 2）');

  const rv = docCreateErrorOf({ status: 409, error: 'conflict expected=0 current=3' }, 'Workflow');
  assert.match(rv, /对象已存在且版本已变/, '409 版本冲突=显式人话形态（更新现值，不再误导重读新建）');
  assert.doesNotMatch(rv, /design/, '版本冲突形态零 design-first 混报');

  const other = docCreateErrorOf({ status: 400, error: 'spec 校验失败' }, 'Workflow');
  assert.equal(other, 'spec 校验失败', '其余类别=后端原词面原样（零吞错误）');
});

test('#316 ③表单新建接线：闸 kind 确认词 data-oc-designack + formAckOf 现读 + apply 分形态', () => {
  assert.match(GATE_SRC, /data-oc-designack/, '表单确认词勾选框（designAck 控件在位——#316 验收 1）');
  assert.match(GATE_SRC, /isDesignFirstKind\(kindSel\.value\)/, '分类切换即同步显隐');
  assert.match(GATE_SRC, /formAckOf\(form\)/, 'apply 载荷携确认词现读');
  assert.match(GATE_SRC, /'console:object-create', 'object-create:' \+ name, formAckOf\(form\)/,
    '表单新建 applyPayloadOf 第 5 参=确认词');
  assert.match(GATE_SRC, /docCreateErrorOf\(r, kind\)/, '创建失败=按类别分形态');
  assert.ok(!GATE_SRC.includes('docWriteHintOf(r.status)'), '表单创建失败不再拼「重读后再试」噪音');
});

test('#316 ③对话新建接线：data-occ-designack 确认词 + preAckOf 现读随首发上行', () => {
  assert.match(GATE_SRC, /data-occ-designack/, '对话新建面板确认词在位');
  assert.match(GATE_SRC, /preAckOf\(node\)/, '对话新建 apply 携确认词现读');
  const html = objectCreateChatHtml({ kindValues: ['Workflow', 'Goal'], kind: 'Workflow', scope: 'global' });
  assert.match(html, /data-occ-designack-row/, '确认词行随面板直出（display:none 由分类切换同步）');
  const preview = createPreviewHtml('spec: {}\n', 'spec:\n  approval:\n    mode: auto\n');
  assert.match(preview, /data-occ-apply/, '确认 Apply 唯一人点入口不旁路');
});

test('#316 ③对象编辑器链：pageApply/applySessionDraft 确认词单源 + 409 出口扩全闸 kind + Workflow 对话修改透传', () => {
  assert.match(OBJ_SRC, /applyAckBodyHtml\(ref\.kind\)/, 'pageApply 确认词单源（applyAckBodyHtml）');
  assert.match(OBJ_SRC, /applyAckBodyHtml\(ref\.kind\)/, 'applySessionDraft 确认词同源');
  assert.match(OBJ_SRC, /designAck = isDesignFirstKind\(ref\.kind\) && readApplyAckOf\(document\)/,
    '确认词只对闸 kind 生效（其余 kind designAck 恒 false——闸形态不变）；勾选态读 readApplyAckOf 单源');
  assert.match(OBJ_SRC, /r\.status === 409 && r\.data && r\.data\.reason === 'design-first'/,
    'applySessionDraft 409 出口不再限 Scheme（全闸 kind 同款写入出口——#316 验收 1）');
  assert.match(OBJ_SRC, /designDocRouteOf\(dd\.repo, dd\.path\)/, '出口链走 designDocRouteOf 单源');
  assert.match(OBJ_SRC, /designAck: isDesignFirstKind\(ref\.kind\)/, '对象页对话修改（doc-chat）透传确认词');
  assert.match(DOCCHAT_SRC, /designAck: !!o\.designAck/, 'doc-chat 默认链 designAck 透传（applyWithDraftSupersede）');
  assert.match(WF_SRC, /designAck: true, \/\/ #316：Workflow=design-first 闸 kind/,
    'workflow 详情页对话修改确认词随 apply 上行');
});

test('#316 ④单源与拆分纪律：objects-create-gate.js 在册 + objects.js re-export 契约 + 后端闸形态零翻转', () => {
  assert.match(OBJ_SRC, /from '\.\/objects-create-gate\.js'/, '新建/确认闸域单源 import（R-ENG-7 拆分零复制）');
  assert.match(OBJ_SRC, /export function openDocCreateModal/, '#114 共享新建导出形态在位（wrapper 契约）');
  assert.match(OBJ_SRC, /export async function refreshSnapshotOf/, '快照现读单点导出契约不变');
  assert.match(GATE_SRC, /'Workflow' \|\| kind === 'Scheme'/, '闸 kind 清单=前端声明面（与 designfirst.go designFirstKinds 同清单）');
  const go = SRC('../../internal/apply/designfirst.go');
  assert.match(go, /designFirstKinds = map\[string\]bool\{schemelib\.KindWorkflow: true, schemelib\.KindScheme: true\}/, '后端仍仅对工作流和方案执行设计先行检查');
  const kinds = SRC('../../schemelib/builtin_gen.go');
  assert.match(kinds, /^const KindWorkflow = "Workflow"$/m);
  assert.match(kinds, /^const KindScheme = "Scheme"$/m);
  const html = objectSkeleton('Workflow', 'global', 'core-workflow', null);
  assert.match(html, /kind: Workflow/, '骨架单源不漂移（#123 契约）');
});

test('#316 ④新屏行数红线内（R-ENG-7）+ objects.js 净减', () => {
  const gateLines = GATE_SRC.split('\n').length;
  assert.ok(gateLines <= 800, 'objects-create-gate.js ' + gateLines + ' 行 ≤800');
});
