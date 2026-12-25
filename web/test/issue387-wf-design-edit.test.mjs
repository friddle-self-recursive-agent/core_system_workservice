/* issue387-wf-design-edit.test.mjs —— #387「编辑设计」按钮 + YAML 展示面收口的机械验收。
 * 用户裁决（2026-12-09）：workflow 定义页（#/wf/{name}）与 Workflow 对象页都给「编辑设计」按钮
 * （直达设计文档编辑器：对话修改+diff+人审 Apply，designRef 指回文档 → design-first 投影 scheme）；
 * YAML 全文只在定义页「scheme 声明」只读折叠出现一处，手改入口降级收起；
 * 按钮按 approvalGate 策略鉴权（human 档需审批，形态沿用 scheme 适配器）。
 * 纯函数直测 + 源码锚（既有 #316/#277 通路零翻转）。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  WF_DESIGN_ANCHOR_DEFAULT, designRepoNamesOf, parseWfDesignRef, wfDesignDocAnchorOf,
  wfDesignEditRouteOf, wfDesignGateOf, wfDesignEditBtnHtml, wfDesignGateChipHtml,
  wfObjectYamlNoticeHtml, wfSchemeDeclHtml,
} from '../src/screens/wf-design-edit.js';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');
const NEW_SRC = SRC('../src/screens/wf-design-edit.js');
const WF_SRC = SRC('../src/screens/workflow-definition-screen.js');
const OBJ_SRC = SRC('../src/screens/objects.js');

test('#387 ①锚解析：designRef 原词与 designfirst.go 同形态（裸路径/in 仓路径/# 锚）', () => {
  const docs = [{ repo: 'core_design', path: 'concepts/workflow.md' }, { repo: 'other_repo', path: 'docs/x.md' }];
  assert.deepEqual(parseWfDesignRef('concepts/workflow.md', docs), { repo: 'core_design', path: 'concepts/workflow.md' });
  assert.deepEqual(parseWfDesignRef('core_design/systems/devops/docs/gh-issue-trigger-design.md#§3', docs),
    { repo: 'core_design', path: 'systems/devops/docs/gh-issue-trigger-design.md' });
  assert.deepEqual(parseWfDesignRef('other_repo/docs/x.md', docs), { repo: 'other_repo', path: 'docs/x.md' });
  assert.deepEqual(parseWfDesignRef('', docs), { repo: '', path: '' });
  assert.ok(designRepoNamesOf(docs).includes('other_repo'), '在册仓名进解析表（不把 concepts/ 误拆成仓）');
});

test('#387 ①专文档优先：designRef → 名称匹配 <name>-design.md → canonical 缺省锚', () => {
  const docs = [
    { repo: 'core_design', path: 'systems/devops/docs/gh-issue-trigger-design.md' },
    { repo: 'core_design', path: 'concepts/workflow.md' },
  ];
  assert.deepEqual(wfDesignDocAnchorOf('gh-issue-trigger', '', docs),
    { repo: 'core_design', path: 'systems/devops/docs/gh-issue-trigger-design.md' }, '一 workflow 一设计文档优先');
  assert.deepEqual(wfDesignDocAnchorOf('gh-issue-trigger', 'concepts/workflow.md', docs),
    { repo: 'core_design', path: 'concepts/workflow.md' }, '显式 designRef 最高优先');
  assert.deepEqual(wfDesignDocAnchorOf('unknown-wf', '', docs), WF_DESIGN_ANCHOR_DEFAULT, '缺席=canonical 通用锚（诚实降级）');
  assert.equal(wfDesignEditRouteOf({ repo: 'core_design', path: 'concepts/workflow.md' }),
    'designdoc/core_design/concepts%2Fworkflow.md/edit', '编辑页深链单段整码');
  assert.equal(wfDesignEditRouteOf({ repo: '', path: '' }), '', '锚缺席=空串不编造');
});

test('#387 ②approvalGate 鉴权：human 档需审批（缺省收口），auto/agent 不冒人审', () => {
  assert.equal(wfDesignGateOf({ approval: { mode: 'human' } }).needsApproval, true);
  assert.equal(wfDesignGateOf({}).mode, 'human', 'spec 缺席=approvalGate 缺省 human');
  assert.equal(wfDesignGateOf({ approval: { mode: 'auto' } }).needsApproval, false);
  assert.equal(wfDesignGateOf({ approvalGate: { mode: 'agent' } }).mode, 'agent', '适配器形态直接判读');
  const chip = wfDesignGateChipHtml({ approval: { mode: 'human' } });
  assert.match(chip, /approvalGate · human 档需审批/, '形态沿用 approvalGate（非自造权限词）');
  assert.match(chip, /data-wf-design-gate="human"/);
  const btn = wfDesignEditBtnHtml('gh-issue-trigger', 'concepts/workflow.md', { approval: { mode: 'human' } });
  assert.match(btn, /data-wf-design-edit/, '两页同词位按钮');
  assert.match(btn, /data-nogo="1"/, '不吞对象行点击');
  assert.match(btn, /编辑设计/);
  assert.match(btn, /approvalGate/, '按钮 title 带 gate 档位说明');
});

test('#387 ③YAML 展示面收敛：对象页=指针、定义页=唯一只读折叠块（管理员手改降级）', () => {
  const notice = wfObjectYamlNoticeHtml('core-workflow');
  assert.match(notice, /wf\/core-workflow/, '对象页 YAML 卡退为定义页指针');
  assert.match(notice, /scheme 声明/, '收敛目标明说');
  assert.doesNotMatch(notice, /<textarea|<pre/, '对象页不再铺 YAML 全文');
  const decl = wfSchemeDeclHtml('kind: Workflow\nspec:\n  enabled: true\n');
  assert.match(decl, /<details[^>]*data-wf-scheme-decl/, '只读折叠块（唯一展示面）');
  assert.match(decl, /<pre[^>]*>kind: Workflow/, 'YAML 全文只读预排');
  assert.match(decl, /data-wf-yaml-btn/, '管理员手改入口保留');
  assert.ok(decl.indexOf('管理员手改') > decl.indexOf('<details'), '手改入口降级在折叠块内');
  assert.doesNotMatch(decl.split('管理员手改')[0], /<textarea/, '首屏零 textarea');
  const missing = wfSchemeDeclHtml('');
  assert.match(missing, /无 YAML 原文/, '纯内置声明=诚实空态不编造');
  assert.doesNotMatch(missing, /data-wf-yaml-btn/, '无原文不出手改入口');
});

test('#387 ④接线锚：定义页/对象页同按钮 + 绑定层确认后深链 + 既有通路零翻转', () => {
  assert.match(WF_SRC, /wfDesignEditAction\(usedName, wfDesignRef, wfSpec\)/, '定义页 hero 按钮在位');
  assert.match(WF_SRC, /bindWfDesignEdit\(el, ctx,/, '定义页绑定设计锚现读');
  assert.match(WF_SRC, /wfSchemeDeclHtml\(wf\.rawYaml\)/, '定义页唯一 scheme 声明只读块');
  assert.doesNotMatch(WF_SRC, /data-wf-yaml-btn2/, '定义页第二个 YAML 按钮退场（展示收敛）');
  assert.match(OBJ_SRC, /wfDesignEditBtnHtml\(ref\.name, wfSpec\.designRef, wfSpec\)/, '对象页按钮在位');
  assert.match(OBJ_SRC, /bindWfDesignEdit\(el, ctx,/, '对象页绑定同款确认链');
  assert.match(OBJ_SRC, /wfObjectYamlNoticeHtml\(ref\.name\)/, '对象页 YAML 全文卡退为指针');
  assert.match(OBJ_SRC, /wf-admin-yaml[\s\S]{0,200}?管理员手改/, '对象页手改面板收进折叠区');
  assert.match(NEW_SRC, /confirmModal\(\{[\s\S]*human 档需审批/, 'human 档显式确认（approvalGate 鉴权）');
  assert.match(NEW_SRC, /ctx\.go\(route\)/, '确认后走 router 深链（零第二写路径）');
  assert.match(WF_SRC, /designAck: true, \/\/ #316/, '#316 design-first 确认词零翻转');
  assert.match(SRC('../src/screens/designdoc-edit.js'), /applyModified: \(modified, confirmation\) => ctx\.api\.request\('v1\/design-docs\/apply'/,
    '设计编辑器写面仍=design-docs/apply（#12 改 fromDraft：草稿缓存为准，baseSha 乐观锁保留）');
  assert.ok(NEW_SRC.split('\n').length <= 800, '新屏行数红线内（R-ENG-7）');
});
