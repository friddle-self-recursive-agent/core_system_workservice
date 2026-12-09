// issue373-run-steps.test.mjs —— #373 gh-issue-trigger run 详情页去杂机械单测：
//   ① 外链产物（GitHub 回评）只在 run 级出一次——不再逐节点复读（r/29708 五节点各挂一条实证）；
//   ② 节点行一行式 ≤5 元素（相位 chip/通道词/note 原文不占行——进详情抽屉）；
//   ③ 流程步骤按处理人分组排序（组头=处理人：connectops/agent/workflow/gate/service）；
//   ④ 详情卡默认摘要（关键产物在默认面），执行日志原文/透明面板默认折叠（details 内）。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  wfRunStepsArtifactsHtml, wfNodeDrawerHtml, wfNodeHistoryLinks, wfNodesByPhase, wfNodeHandlerOf,
} from '../src/screens/workflow-parts.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const tr = (k) => k;
const storeOf = (events = []) => ({ events: () => events });

const RUN = {
  run: 29708, workflow: 'gh-issue-trigger',
  // 本单锚测外链只出一次的排布词形——仓名解析单点归 #374（这里给真仓锚保证锚测独立成立）。
  involved: 'Repository/global/core_system_workservice#326',
  status: 'converged', phase: 'Feedback',
  history: [
    { from: 'Idle', to: 'Fetching', at: '2026-12-08T02:00:00Z' },
    { from: 'Fetching', to: 'Judging', at: '2026-12-08T02:01:00Z' },
    { from: 'Judging', to: 'Fixing', at: '2026-12-08T02:02:00Z', note: 'decision:defer 1 项' },
    { from: 'Fixing', to: 'Feedback', at: '2026-12-08T02:03:00Z' },
  ],
};
const NODES = [
  { key: 'gh-issue-fetch', name: 'gh-issue-fetch', phase: 'Fetching', op: 'issue-list', unit: 'connectops-gh' },
  { key: 'batch-judge', name: 'batch-judge', phase: 'Judging', op: 'judge' },
  { key: 'fanout-fixes', name: 'fanout-fixes', phase: 'Fixing', op: 'fanout' },
  { key: 'doc-apply', name: 'doc-apply', phase: 'Fixing', op: 'doc-apply' },
  { key: 'issue-feedback', name: 'issue-feedback', phase: 'Feedback', op: 'issue-comment', unit: 'connectops-gh' },
];
const LINKS = wfNodeHistoryLinks(RUN, wfNodesByPhase(NODES));

test('#373 ① 外链产物只在 run 级出一次', () => {
  const html = wfRunStepsArtifactsHtml(RUN, NODES, LINKS, [], {}, storeOf());
  const n = (html.match(/回评（外链）/g) || []).length;
  assert.equal(n, 1, '同一外链 chip 全页只出现 1 次，得 ' + n);
  assert.ok(html.includes('data-run-external-artifacts'), 'run 级外链产物区在位');
  assert.ok(html.includes('core_system_workservice/issues/326'), '外链指向真仓');
});

test('#373 ② 节点行一行式：相位 chip 与 note 原文不占行', () => {
  const html = wfRunStepsArtifactsHtml(RUN, NODES, LINKS, [], {}, storeOf());
  // 相位词 chip（<span class="chip tiny mute">Fetching</span> 等）不再逐节点行铺。
  assert.ok(!/wfv-node[^]*?<span class="chip tiny mute">Fetching<\/span>/.test(html.slice(0, html.indexOf('data-run-handler-group') + 4000) || html), '节点行不带相位 chip');
  assert.ok(!html.includes('decision:defer 1 项</span>'), 'note 原文不直接占节点行');
});

test('#373 ③ 流程步骤按处理人分组（组头=处理人，connectops 在前）', () => {
  const html = wfRunStepsArtifactsHtml(RUN, NODES, LINKS, [], {}, storeOf());
  assert.ok(html.includes('data-run-handler-group="connectops"'), 'connectops 组头');
  assert.ok(html.includes('data-run-handler-group="workflow"'), 'workflow 组头');
  const iConnect = html.indexOf('data-run-handler-group="connectops"');
  const iWf = html.indexOf('data-run-handler-group="workflow"');
  assert.ok(iConnect >= 0 && iWf > iConnect, 'connectops 系先于 workflow 系（用户裁决组序）');
});

test('#373 ③b wfNodeHandlerOf 处理人归类单点', () => {
  assert.equal(wfNodeHandlerOf({ name: 'gh-issue-fetch', op: 'issue-list', unit: 'connectops-gh' }), 'connectops');
  assert.equal(wfNodeHandlerOf({ name: 'approval-gate', op: 'approval-check' }), 'gate');
  assert.equal(wfNodeHandlerOf({ name: 'inner-doc-apply', op: 'agent-apply' }), 'agent');
  assert.equal(wfNodeHandlerOf({ name: 'service-up', op: 'service' }), 'service');
  assert.equal(wfNodeHandlerOf({ name: 'batch-judge', op: 'judge' }), 'workflow');
});

test('#373 ④ 详情卡默认摘要：执行日志/透明面板默认折叠', () => {
  const node = NODES[4];
  const links = { hit: new Set(), lastAt: new Map(), sessionOf: new Map() };
  const html = wfNodeDrawerHtml(RUN, node, links, [], {});
  assert.ok(html.includes('data-rn-drawer-full'), '展开全文 details 在位');
  assert.ok(html.includes('<details'), '折叠词形在位');
  assert.ok(html.includes('① 结果文档（关键产物）'), '关键产物在默认面');
});
