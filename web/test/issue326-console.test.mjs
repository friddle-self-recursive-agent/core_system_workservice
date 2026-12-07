/* issue326-console.test.mjs —— #326 console run 详情页 P0/P1 验收锚（每条词形机械可测）：
 * P0-1 审批动线：待审批 run 详情页内联批准/驳回 + 「去审批」深链带 run 号预筛；
 * P0-2 状态一致：grant-memory 自动放行后详情/卡片翻「已自动放行 · 续行中」，控制卡不残留人工介入观感；
 * P0-3 人工介入重构：常规等待态=一行说明；急救刀仅卡死态；结构化表单+diff 预览；
 * P1-4 空态收敛：未达节点折叠一行汇总；空态单行灰字；
 * P1-5 黑话翻译：DocumentDiff/聚合键/rv 一致等词形人话化；
 * P1-6 节点横向时间线（到达亮/未达灰/失败红/挂起黄）；
 * P1-7 token 无记录=「—」。
 */
import test from 'node:test';
import assert from 'node:assert/strict';
import { runApprovalSectionHtml } from '../src/screens/run-approval.js';
import { manualControlCardHtml } from '../src/screens/run-control.js';
import {
  autoReleaseOf, waitSummaryOf, runRescueActionsOf,
  runNodeTimelineHtml, runNodeTimelineStateOf, runNodeOverviewHtml, runStatusChipHtml,
} from '../src/screens/run-status.js';
import { wfRunStepsArtifactsHtml } from '../src/screens/workflow-parts.js';
import { runStatsCardHtml, runTriggerTraceHtml } from '../src/screens/run-trace.js';
import { humanWord } from '../src/core/human-words.js';

const storeOf = (events, runs = []) => ({
  events: () => events,
  runs: () => runs,
  objects: () => [],
  proposals: () => [],
});

/* ---------- P0-1 审批动线 ---------- */
test('#326 P0-1 待审批 run：内联批准/驳回 + 去审批深链带 run 号', () => {
  const run = { run: 28546, status: 'suspended', phase: 'AwaitingApproval', suspendWhy: '', workflow: 'wf-x', owner: 'global' };
  const store = storeOf([{ type: 'ApprovalNeeded', run: 28546, involved: 'Workflow/global/wf-x', ts: '2026-12-07T10:00:00Z' }]);
  const html = runApprovalSectionHtml(run, store, (k) => k);
  assert.ok(html.includes('data-gate-act="grant"'), '内联批准按钮');
  assert.ok(html.includes('data-gate-act="reject"'), '内联驳回按钮');
  assert.ok(html.includes('approvals/28546'), '深链带 run 号预筛');
  assert.ok(html.includes('待审批'));
});

/* ---------- P0-2 状态一致（grant-memory 自动放行） ---------- */
test('#326 P0-2 grant-memory 放行：详情翻「已自动放行 · 续行中」，不出人工介入卡', () => {
  const run = {
    run: 28368, status: 'suspended', phase: 'Executing', suspendWhy: 'service', workflow: 'wf-y',
    history: [
      { from: 'Planning', to: 'Executing', at: '2026-12-07T10:00:00Z' },
      { from: 'Executing', to: 'Executing', on: 'grant-remembered', at: '2026-12-07T10:05:00Z', actor: 'grant-memory', note: '授权记忆放行' },
    ],
  };
  const auto = autoReleaseOf(run);
  assert.ok(auto, '自动放行检测命中');
  assert.equal(auto.kind, 'grant-remembered');
  assert.ok(auto.headline.includes('已自动放行'), 'headline 词形');
  const chipHtml = runStatusChipHtml(run, (k) => k);
  assert.ok(chipHtml.includes('已自动放行'), 'hero 徽标翻面');
  assert.ok(chipHtml.includes('续行中'), '翻面词含续行中');
  assert.deepEqual(runRescueActionsOf(run), [], '自动放行 run 不出急救动作');
  assert.equal(manualControlCardHtml(run, (k) => k).includes('data-run-manual'), false, '自动放行 run 不出人工介入按钮');
  const ws = waitSummaryOf(run, (k) => k);
  assert.equal(ws.autoReleased, true);
  assert.equal(ws.needAction, false);
});

test('#326 P0-2 人工批准后不算自动放行（末行 ApprovalGranted 压住）', () => {
  const run = {
    run: 1, status: 'suspended', phase: 'Executing', suspendWhy: 'service',
    history: [
      { from: 'Executing', to: 'Executing', on: 'grant-remembered', at: '2026-12-07T10:00:00Z', actor: 'grant-memory' },
      { from: 'Executing', to: 'Executing', on: 'ApprovalNeeded', at: '2026-12-07T11:00:00Z' },
    ],
  };
  assert.equal(autoReleaseOf(run), null);
});

/* ---------- P0-3 人工介入控制重构 ---------- */
test('#326 P0-3 常规等待态：一行「此刻发生了什么 + 无需操作」，急救刀折叠', () => {
  const run = { run: 2, status: 'suspended', phase: 'Executing', suspendWhy: 'service' };
  const ws = waitSummaryOf(run, (k) => k);
  assert.ok(ws.text.includes('等待 service 会话回执'), '状态说明词形');
  assert.ok(ws.text.includes('无需操作'), '你需不需要动手');
  assert.deepEqual(runRescueActionsOf(run), [], '急救刀常规等待态不出');
  const html = manualControlCardHtml(run, (k) => k);
  assert.ok(!html.includes('data-run-manual'), '无急救按钮');
  assert.ok(!html.includes('<textarea'), '裸 JSON textarea 退役');
});

test('#326 P0-3 卡死/超时态：急救刀展开（操作由弹确认承接）', () => {
  const run = { run: 3, status: 'suspended', phase: 'Executing', suspendWhy: 'service', suspendedFor: '2h' };
  assert.deepEqual(runRescueActionsOf(run), ['skip', 'respawn']);
  const html = manualControlCardHtml(run, (k) => k);
  assert.ok(html.includes('data-run-manual="skip"'));
  assert.ok(html.includes('data-plan-title') && html.includes('data-plan-involved'), '计划项 schema 结构化表单');
});

/* ---------- P1-4 空态收敛 ---------- */
test('#326 P1-4 未达节点折叠一行汇总，空态不出「暂无产物」洪水', () => {
  const run = {
    run: 4, workflow: 'wf', status: 'running', phase: 'Executing',
    history: [{ from: 'Planning', to: 'Executing', at: '2026-12-07T10:00:00Z' }],
  };
  const nodes = [
    { key: 'a', name: 'doc-apply', phase: 'Planning' },
    { key: 'b', name: 'exec', phase: 'Executing' },
    { key: 'c', name: 'n3', phase: 'Reporting' },
    { key: 'd', name: 'n4', phase: 'Reporting' },
    { key: 'e', name: 'n5', phase: 'Reporting' },
  ];
  const links = { hit: new Set(['b']), sessionOf: new Map(), lastAt: new Map() };
  const html = wfRunStepsArtifactsHtml(run, nodes, links, [], {}, { events: () => [] });
  assert.ok(html.includes('data-run-unreached-block'), '未达节点折叠块');
  assert.ok(html.includes('4 个未到达的节点'), '一行汇总词形');
  assert.ok(!html.includes('暂无产物'), '无产物节点不出占位文案');
  assert.ok((html.match(/data-rn-node/g) || []).length >= 1, '到达/当前节点仍可点开详情');
});

/* ---------- P1-5 黑话翻译层 ---------- */
test('#326 P1-5 黑话词形人话化（DocumentDiff/聚合键/rv 一致）', () => {
  assert.equal(humanWord('DocumentDiff'), '改动判决');
  const run = { run: 5, workflow: 'wf', status: 'running' };
  const trace = { trigger: { type: 'TriggerFired', dedupKey: 'fanout-key-abc' } };
  const trig = runTriggerTraceHtml(run, trace, (k) => k);
  assert.ok(trig.includes('合并去重标识'), '聚合键→人话');
  assert.ok(trig.includes('title="dedupKey'), '悬浮显示原始标识符');
  const stats = runStatsCardHtml({ run: 6, status: 'running', llmSnapshots: [] }, (k) => k);
  assert.ok(stats.includes('>—</span>'), 'token 无记录=破折号');
});

/* ---------- P1-6 节点横向时间线 ---------- */
test('#326 P1-6 节点时间线：到达亮/未达灰/失败红/挂起黄，点击展开锚在位', () => {
  const run = {
    run: 7, workflow: 'wf', status: 'suspended', phase: 'Executing', suspendWhy: 'service',
    history: [
      { from: 'Planning', to: 'Planning', at: '2026-12-07T09:00:00Z' },
      { from: 'Planning', to: 'Executing', at: '2026-12-07T10:00:00Z' },
      { from: 'Executing', to: 'Verifying', on: 'error', at: '2026-12-07T10:10:00Z' },
    ],
  };
  const nodes = [
    { key: 'a', name: 'plan', phase: 'Planning' },
    { key: 'b', name: 'exec', phase: 'Executing' },
    { key: 'c', name: 'verify', phase: 'Verifying' },
    { key: 'd', name: 'report', phase: 'Reporting' },
  ];
  assert.equal(runNodeTimelineStateOf(run, nodes[0], new Set(['Planning'])), 'reached');
  assert.equal(runNodeTimelineStateOf(run, nodes[1], new Set(['Planning'])), 'suspended');
  assert.equal(runNodeTimelineStateOf(run, nodes[2], new Set(['Planning'])), 'failed');
  assert.equal(runNodeTimelineStateOf(run, nodes[3], new Set()), 'unreached');
  const html = runNodeTimelineHtml(run, nodes, (k) => k);
  assert.ok(html.includes('data-run-node-timeline'), '时间线锚');
  assert.ok(html.includes('rnt-suspended') && html.includes('rnt-failed') && html.includes('rnt-unreached'), '四态词形');
  assert.ok((html.match(/data-rn-node=/g) || []).length === 4, '点击展开复用 data-rn-node 通路');
  const ov = runNodeOverviewHtml(run, nodes, (k) => k);
  assert.ok(ov.includes('1 个未到达的节点'), '未达汇总一行');
});

/* ---------- P1-7 token 无记录=「—」 ---------- */
test('#326 P1-7 token 消耗无记录显示破折号，不出教学文案', () => {
  const html = runStatsCardHtml({ run: 8, status: 'running' }, (k) => k);
  assert.ok(html.includes('>—</span>'), '破折号在位');
  assert.ok(!html.includes('llmSnapshots'), '内部字段名不出 UI');
});
