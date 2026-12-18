/* issue232-chat-target.test.mjs —— #232 会话与文档对象绑定 + 生成草稿落地。
 * 验收锚：① 头部「未绑定 · 点此选择目标对象」可操作（不是死文案）；
 * ② composer 上方 Kind+名称选择（留空=自由会话）；③ 意图「创建/修改 <Kind>」预绑；
 * ④ 生成草稿把对话落成目标 Kind 草稿（Proposal=frontmatter / WorkflowDesign=YAML）；
 * ⑤ 产出给「去审批 / 去 docApply」深链；不旁路 Apply。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { CHAT } from '../src/screens/chat-state.js';
import {
  normalizeTarget, targetLabelOf, targetFromText, targetHeaderHtml, targetSelectorHtml,
  targetArtifactHtml, targetDraftPayload, targetDraftContent, defaultDraftName, targetObjectRoute,
  paintTarget, saveFinalizedDraft, autoLandReady,
} from '../src/screens/chat-target.js';
import { sessBacklinksHtml } from '../src/screens/chat-links.js';

test('#232 目标归一：kind 空=自由会话；scope 缺省 global；name/label 去空白', () => {
  assert.equal(normalizeTarget(null), null);
  assert.equal(normalizeTarget({ kind: '  ' }), null);
  assert.deepEqual(normalizeTarget({ kind: ' Proposal ', name: ' x ' }),
    { kind: 'Proposal', scope: 'global', name: 'x', label: '', auto: false });
  assert.equal(targetLabelOf({ kind: 'Proposal', name: 'x' }), 'Proposal/global/x');
  assert.equal(targetObjectRoute({ kind: 'Proposal', name: 'x' }), 'obj/Proposal/global/x');
  assert.equal(targetObjectRoute({ kind: 'Proposal', name: '' }), '', '未命名不造死链');
});

test('#232 意图识别：创建/修改 <Kind> 预绑；明确 workflow→WorkflowDesign；引号名可抽', () => {
  const wf = targetFromText('创建一个 workflow（每日一次触发/分析一天运行/出建议修复文档/交用户审批）');
  assert.equal(wf.kind, 'WorkflowDesign');
  assert.equal(wf.auto, true, '意图预绑=auto（首条回复后自动生成草稿）');
  assert.equal(wf.name, '', '未给名字=待命名，不拿整句编造');

  const p = targetFromText('修改 Proposal「每日巡检」');
  assert.equal(p.kind, 'Proposal');
  assert.equal(p.name, '每日巡检');

  assert.equal(targetFromText('你好，帮我总结一下'), null, '无创建/修改意图不预绑');
  assert.equal(targetFromText('创建规则').kind, 'Rule', '无名称也预绑 Rule');
});

test('#232 头部/目标条：未绑定=可操作入口；已绑定=对象链接 + 更改/解除', () => {
  const unbound = targetHeaderHtml(null);
  assert.match(unbound, /未绑定 · 点此选择目标对象/);
  assert.match(unbound, /data-cc-target-open/);

  const bound = targetHeaderHtml({ kind: 'Proposal', scope: 'global', name: 'daily' });
  assert.match(bound, /Proposal\/global\/daily/);
  assert.match(bound, /data-go="obj\/Proposal\/global\/daily"/);
  assert.match(bound, /data-cc-target-open/);

  const bar = targetSelectorHtml(null);
  assert.match(bar, /选择落点/);
  assert.doesNotMatch(bar, /<select|<input|生成草稿/);
  assert.match(targetSelectorHtml({ kind: 'Rule', scope: 'global', name: 'r1' }), /落到：.*r1/);
});

test('#232 会话页不再出现「无在册关联」死文案（头部由目标入口接管），其他调用面保持原空态', () => {
  const store = { tasks: () => [], events: () => [] };
  assert.equal(sessBacklinksHtml(store, 's-1', { unbound: false }), '');
  assert.match(sessBacklinksHtml(store, 's-1'), /无在册关联/, '默认调用面保持 #V-10 诚实空态');
});

test('#232 生成草稿：Proposal=frontmatter markdown；WorkflowDesign=YAML；都带真实对话内容', () => {
  const nodes = [
    { kind: 'user', seq: 1, text: '创建一个每日巡检 workflow' },
    { kind: 'assistant', seq: 2, text: '建议每日 09:00 拉取运行记录并出报告。' },
  ];
  const wf = targetDraftPayload({ kind: 'WorkflowDesign', scope: 'global', name: '' }, nodes, 'sc-abcdef123456');
  assert.equal(wf.kind, 'WorkflowDesign');
  assert.equal(wf.name, defaultDraftName('WorkflowDesign', 'sc-abcdef123456'));
  assert.match(wf.name, /^workflow-/);
  assert.match(wf.content, /^apiVersion: core\/v1/);
  assert.match(wf.content, /kind: WorkflowDesign/);
  assert.match(wf.content, /每日巡检 workflow/);
  assert.match(wf.content, /每日 09:00 拉取运行记录/);
  assert.equal(wf.fieldManager, 'console:chat', '草稿来源可追溯');
  assert.equal(wf.reasonRef, 'chat:sc-abcdef123456');

  const prop = targetDraftPayload({ kind: 'Proposal', scope: 'global', name: 'daily' }, nodes, 'sc-1');
  // 2026-12-17 用户实证「Task 稿缺 title 批准必败」：Proposal/Task 稿改对象 YAML——scheme
  // 必填段（title/status）齐备，批准 apply 不再 400（DocReview 徽标永不消的根因）。
  assert.match(prop.content, /^apiVersion: core\/v1\nkind: Proposal\n/);
  assert.match(prop.content, /name: "daily"/);
  assert.match(prop.content, /title: "daily"/);
  assert.match(prop.content, /status: draft/);
  assert.match(prop.content, /summary: \|/);
  assert.match(prop.content, /每日巡检 workflow/);
  assert.match(prop.content, /每日 09:00 拉取运行记录/);

  const task = targetDraftPayload({ kind: 'Task', scope: 'global', name: 'task-x' }, nodes, 'sc-1');
  assert.match(task.content, /kind: Task/);
  assert.match(task.content, /title: "task-x"/);
  assert.match(task.content, /status: draft/);
});

test('#232 自动定稿时机：本轮 turn/end 正常完成才落草稿（不在首条回复/失败中断时抢跑）', () => {
  const reply = { kind: 'assistant', seq: 2, text: '设计说明' };
  assert.equal(autoLandReady([{ kind: 'user', seq: 1, text: '创建 workflow' }, reply]), false,
    '只有助手首条回复=过程稿，等本轮收口');
  assert.equal(autoLandReady([{ kind: 'user', seq: 1, text: '创建 workflow' }, reply,
    { kind: 'turntail', seq: 3, reason: 'completed' }]), true);
  assert.equal(autoLandReady([reply, { kind: 'turntail', seq: 3, reason: 'interrupted' }]), false,
    '中断不自动写面');
  assert.equal(autoLandReady([{ kind: 'turntail', seq: 3, reason: 'completed' }]), false,
    '零助手正文不写空草稿');
});

test('#232 定稿写面：走既有 saveDraft（POST /v1/drafts），端口异常收敛为 ok=false', async () => {
  const seen = [];
  const api = { saveDraft: async (p) => { seen.push(p); return { ok: true, data: { action: 'staged' } }; } };
  const r = await saveFinalizedDraft(api, { kind: 'Proposal', name: 'daily' },
    [{ kind: 'user', text: '需求' }, { kind: 'assistant', text: '设计说明（#370 设计段非空）' }], 'sc-1');
  assert.equal(r.ok, true);
  assert.equal(seen.length, 1);
  assert.equal(seen[0].kind, 'Proposal');
  assert.equal(seen[0].name, 'daily');
  assert.match(seen[0].content, /summary: \|/);
  assert.match(seen[0].content, /title: "daily"/);
  assert.equal(seen[0].fieldManager, 'console:chat');

  const bad = await saveFinalizedDraft(null, { kind: 'Proposal' }, [], 'sc-1');
  assert.equal(bad.ok, false, '写面缺席=显式失败（不假装已保存）');
  const boom = await saveFinalizedDraft({ saveDraft: async () => { throw new Error('net'); } }, { kind: 'Proposal' },
    [{ kind: 'assistant', text: '设计说明' }], 'sc-1');
  assert.equal(boom.ok, false);
  assert.equal(boom.error, 'net');
});

test('#232 生成草稿产物：去审批（携带草稿锚直达详情）+ 去 docApply 深链（不旁路 Apply）', () => {
  const html = targetArtifactHtml({ kind: 'Proposal', scope: 'global', name: 'daily' });
  assert.match(html, /已生成草稿/);
  // #452 B2：去审批不再裸跳 approvals 清单，而是携带 draftKey 直达 approvalDetail。
  assert.match(html, /data-go="approvals\/draft%7CProposal%7Cglobal%7Cdaily"/);
  assert.doesNotMatch(html, /data-go="approvals"/);
  assert.match(html, /data-go="doc\/Proposal\/global\/daily"/);
  assert.equal(targetArtifactHtml(null), '');
});

test('#475 paintTarget：composer 下方只有一行落点控件', () => {
  const bar = { innerHTML: '' };
  const el = { querySelector: (sel) => sel === '[data-cc-target-bar]' ? bar : null };
  CHAT.target = { kind: 'Proposal', scope: 'global', name: 'daily' };
  CHAT.artifact = null;
  paintTarget(el);
  assert.match(bar.innerHTML, /落到：.*daily/);
  assert.equal(Array.from(bar.innerHTML.matchAll(/data-cc-target-open/g)).length, 1);
  CHAT.target = null;
  paintTarget(el);
  assert.match(bar.innerHTML, /选择落点/);
});

test('task receipt cannot reuse a previous completed draft turn', () => {
  const history = [{kind:'assistant',text:'prior design'}, {kind:'turntail',reason:'completed'}, {kind:'user',text:'new request'}];
  assert.equal(autoLandReady(history),false);
  assert.equal(autoLandReady([...history,{kind:'assistant',text:'receipt',receipt:'assistant/task'}, {kind:'turntail',reason:'completed'}]),false);
  assert.equal(targetFromText('提交任务 修改 Workflow 和文档'),null);
  assert.equal(targetFromText('预检任务 更新设计文档'),null);
});

test('explicit talk cannot infer a workflow or document destination', () => {
  assert.equal(targetFromText('纯聊天，说明如何创建工作流'), null);
  assert.equal(targetFromText('/chat 创建一个工作流'), null);
});
