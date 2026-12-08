/* issue345-bind-friddle.test.mjs —— issue #345：需人工裁决词形 → bind-friddle 审批项：
 * ① bindItemsOf 把 plan 项 bindProposal/bindTitle/bindOptions 投影到审批卡；
 * ② bind-friddle 草稿状态/理由翻转（批准 approved / 驳回 rejected+decisionReason）；
 * ③ bind 卡渲染保留裁决点与审批锚。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bindItemsOf, ignored } from '../src/screens/approvals-model.js';
import { flipBindFriddleStatus, setBindFriddleOption, itemHtml, sessionWriteCap } from '../src/screens/approvals.js';

const plan = (n, items) => 'apiVersion: core/v1\nkind: WorkflowPlan\nmetadata:\n  name: plan-run' + n + '\n  scope: global\nspec:\n  workflow: gh-issue-trigger\n  run: ' + n + '\n  decision: ignore\n  summary: x\n  items:\n' + items.map((it) => '    - ' + JSON.stringify(it) + '\n').join('');

test('#345 bind 项投影裁决点/审批锚/可选方案', () => {
  const it = {
    key: '336', title: '分叉收敛', action: 'defer',
    reason: 'needs-friddle + @friddle 人工裁决（bind-friddle 已入审批中心）；judge: bind | 依据: §3',
    involved: 'Repository/global/core_system_workservice#336',
    bindFriddle: true,
    bindProposal: 'draft:Proposal/global/bind-friddle-core-system-workservice-336',
    bindTitle: 'core_design main 分叉收敛需人工裁决',
    bindOptions: ['以本地为准强推', 'rebase 远端', '双向保留'],
  };
  const got = bindItemsOf([{ kind: 'WorkflowPlan', scope: 'global', name: 'plan-run29141', content: plan(29141, [it]) }], [], ignored);
  assert.equal(got.length, 1);
  assert.equal(got[0].bind.proposal, 'draft:Proposal/global/bind-friddle-core-system-workservice-336');
  assert.equal(got[0].bind.title, it.bindTitle);
  assert.deepEqual(got[0].bind.options, it.bindOptions);
});

test('#345 flipBindFriddleStatus 批准/驳回状态与理由', () => {
  const content = `apiVersion: core/v1
kind: Proposal
metadata: {name: bind-friddle-core_system_workservice-336, scope: global}
spec:
  title: bind-friddle 裁决
  status: approved
  bindFriddle:
    rulingPoint: 分叉策略
    selectedOption: "rebase 远端"
    decisionReason: ""
`;
  const submitted = content.replace('status: approved', 'status: submitted');
  const approved = flipBindFriddleStatus(submitted, 'approved', '');
  assert.match(approved, /status: approved/);
  const rejected = flipBindFriddleStatus(content, 'rejected', '无需改码，配置层解决');
  assert.match(rejected, /status: rejected/);
  assert.match(rejected, /decisionReason: "无需改码，配置层解决"/);
  assert.equal(flipBindFriddleStatus('spec:\n  status: draft\n', 'approved', ''), null, '非 bind-friddle 状态形态不翻转');
  assert.equal(flipBindFriddleStatus(content, 'approved', ''), null, '同状态无变化=诚实失败');
});

test('#345 bind 裁决卡渲染携带裁决点与审批按钮', () => {
  sessionWriteCap.state = 'ok';
  const it = {
    kind: 'bind', key: 'bind|plan-run29141|336',
    bind: {
      plan: 'plan-run29141', run: 29141, issue: '336',
      title: 'core_design main 分叉收敛需人工裁决',
      reason: 'needs-friddle + @friddle 人工裁决；judge: bind',
      involved: 'Repository/global/core_system_workservice#336',
      proposal: 'draft:Proposal/global/bind-friddle-core-system-workservice-336',
      options: ['以本地为准强推', 'rebase 远端', '双向保留'],
    },
  };
  const store = { drafts: () => [], runs: () => [], proposals: () => [], events: () => [] };
  const html = itemHtml({ store }, it, 0, false, true);
  assert.match(html, /data-ap-bind-decision="approve"/);
  assert.match(html, /data-ap-bind-decision="reject"/);
  assert.match(html, /分叉收敛需人工裁决/);
  assert.match(html, /data-ap-bind-option/);
  assert.match(html, /rebase 远端/);
  const marked = setBindFriddleOption(`spec:\n  bindFriddle:\n    selectedOption: ""\n`, 'rebase 远端');
  assert.match(marked, /selectedOption: "rebase 远端"/);
  sessionWriteCap.state = 'unknown';
});
