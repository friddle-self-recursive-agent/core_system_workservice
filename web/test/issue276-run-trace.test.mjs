// issue276-run-trace.test.mjs —— #276 workflow run 全留痕视图机械单测：
//   ① 触发溯源（为什么触发 + 失败因由）；
//   ② 人工介入点独立节点行（审批/代批/授权记忆/答复，含主体+时间+内容）；
//   ③ 节点产物可见（含 defer 判定文档 + raw SessionLog）；
//   ④ 结构化关联图（commit+文件+GitHub 链接 / issue+链接 / 产出文档 / 子 run）；
//   ⑤ raw session 原始对话展开入口与无损原文提取 + 清理开关默认关闭注记。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  runTriggerTraceHtml,
  runInterventionsOf,
  wfRunInterventionRowsHtml,
  runRelationsGraphHtml,
  runRawSessionsHtml,
  extractSessionLogRaw,
} from '../src/screens/run-trace.js';
import { wfRunStepsArtifactsHtml, wfNodeHistoryLinks, wfNodesByPhase } from '../src/screens/workflow-parts.js';

const SAMPLE_RUN = {
  run: 276,
  workflow: 'gh-issue-trigger',
  type: 'GhIssueEvent',
  involved: 'Repository/global/core_system_workservice#276',
  eventId: 'ev-276',
  dedupKey: 'gh:276',
  phase: 'Reporting',
  status: 'converged',
  deliveryStatus: 'pushed',
  startedAt: '2026-12-05T10:00:00Z',
  history: [
    { from: 'Idle', to: 'Analyzing', on: 'advance', at: '2026-12-05T10:00:01Z' },
    { from: 'Analyzing', to: 'AwaitingApproval', on: 'worth_fixing', at: '2026-12-05T10:00:10Z', note: '判定 1 fix / 1 defer' },
    { from: 'AwaitingApproval', to: 'Executing', on: 'grant-remembered', at: '2026-12-05T10:00:11Z', actor: 'grant-memory', note: '授权记忆放行' },
  ],
};

const SAMPLE_TRACE = {
  run: SAMPLE_RUN,
  trigger: {
    type: 'GhIssueEvent',
    involved: 'Repository/global/core_system_workservice#276',
    eventId: 'ev-276',
    dedupKey: 'gh:276',
    route: 'workflows/gh-issue-trigger',
    parentRun: 270,
  },
  interventions: [
    {
      id: 'iv-1',
      kind: 'approval-delegated',
      phase: 'AwaitingApproval',
      actor: 'alice',
      delegatedBy: 'bob',
      at: '2026-12-05T10:01:00Z',
      decision: '代批通过',
      content: '已核对 diff，代 bob 同意继续',
      docRef: 'DocumentDiff/global/inneragent-approval-run276',
    },
    {
      id: 'iv-2',
      kind: 'escalation-answer',
      phase: 'Executing',
      actor: 'friddle',
      at: '2026-12-05T10:02:00Z',
      decision: '人工答复',
      content: '留痕默认全量保存，自动清理开关默认关闭',
    },
  ],
  artifacts: [
    { node: 'batch-judge', phase: 'Analyzing', kind: 'WorkflowPlan', scope: 'global', name: 'plan-run276', role: 'defer', summary: '无批可判 defer' },
    { node: 'developer-system', phase: 'Executing', kind: 'SessionLog', scope: 'global', name: 'session-raw-run276-developer-system', role: 'raw-session' },
  ],
  rawSessions: [
    {
      node: 'developer-system',
      phase: 'Executing',
      sessionId: 'session-dev-276',
      docKind: 'SessionLog',
      docScope: 'global',
      docName: 'session-raw-run276-developer-system',
      sourcePath: '/home/friddle/logs/service-gh-issue-trigger_276_developer-system.log',
      bytes: 4096,
      capturedAt: '2026-12-05T10:05:00Z',
    },
  ],
  relations: {
    commits: [
      {
        sha: 'abcdef1234567890',
        short: 'abcdef1',
        repo: 'core_system_workservice',
        branch: 'agent/issue-276',
        message: 'fix: workflow run 全留痕 #276',
        url: 'https://github.com/friddle-self-recursive-agent/core_system_workservice/commit/abcdef1234567890',
        files: ['internal/workflow/trace276.go', 'web/src/screens/run-trace.js'],
      },
    ],
    issues: [
      {
        repo: 'core_system_workservice',
        number: 276,
        key: '276',
        title: 'workflow run 全留痕',
        action: 'fix',
        url: 'https://github.com/friddle-self-recursive-agent/core_system_workservice/issues/276',
      },
    ],
    docs: [
      { kind: 'WorkflowPlan', scope: 'global', name: 'plan-run276', role: 'defer' },
      { kind: 'SessionLog', scope: 'global', name: 'session-raw-run276-developer-system', role: 'raw-session' },
    ],
    parentRun: 270,
    subRuns: [{ run: 277, workflow: 'builtin-devops-core', itemKey: '276', status: 'converged' }],
  },
  cleanupPolicy: {
    enabled: false,
    workflow: 'runtime-artifact-cleanup',
    retentionDays: 30,
  },
};

test('#276 ① runTriggerTraceHtml：展示触发事件/锚/事件深链/父 run 与交付状态', () => {
  const html = runTriggerTraceHtml(SAMPLE_RUN, SAMPLE_TRACE);
  assert.match(html, /触发溯源/);
  assert.match(html, /GhIssueEvent/);
  assert.match(html, /event\/ev-276/);
  assert.match(html, /parent run #270/);
  assert.match(html, /交付 pushed/);
});

test('#276 ② 人工介入点一等节点：代批 + 授权记忆 + 人工答复均含主体+时间+内容', () => {
  const ivs = runInterventionsOf(SAMPLE_RUN, { events: () => [] }, SAMPLE_TRACE);
  assert.equal(ivs.length, 3, '应含代批 + 授权记忆 + 人工答复三条介入点');
  const html = wfRunInterventionRowsHtml(ivs);
  assert.match(html, /data-rn-intervention="iv-1"/);
  assert.match(html, /alice（代 bob）/);
  assert.match(html, /已核对 diff，代 bob 同意继续/);
  assert.match(html, /grant-memory/);
  assert.match(html, /friddle/);
  assert.match(html, /留痕默认全量保存，自动清理开关默认关闭/);
});

test('#276 ③ wfRunStepsArtifactsHtml：节点显式产物（defer + raw session）与人工介入独立行同屏可见', () => {
  const nodes = [
    { key: 'batch-judge', name: 'batch-judge', phase: 'Analyzing', unit: 'agent', op: 'judge-issues-batch' },
    { key: 'developer-system', name: 'developer-system', phase: 'Executing', unit: 'service' },
  ];
  const links = wfNodeHistoryLinks(SAMPLE_RUN, wfNodesByPhase(nodes));
  const html = wfRunStepsArtifactsHtml(SAMPLE_RUN, nodes, links, [], SAMPLE_TRACE, { events: () => [] });
  assert.match(html, /WorkflowPlan\/plan-run276/);
  assert.match(html, /SessionLog\/session-raw-run276-developer-system/);
  assert.match(html, /data-run-interventions-nodes/);
  assert.match(html, /wfv-human-node/);
});

test('#276 ④ runRelationsGraphHtml：commit+文件+链接 / issue+链接 / 文档 / 运行链完整呈现', () => {
  const html = runRelationsGraphHtml(SAMPLE_RUN, SAMPLE_TRACE, []);
  assert.match(html, /abcdef1 ↗/);
  assert.match(html, /internal\/workflow\/trace276\.go/);
  assert.match(html, /core_system_workservice#276/);
  assert.match(html, /doc\/WorkflowPlan\/global\/plan-run276/);
  assert.match(html, /sub #277/);
});

test('#276 ⑤ runRawSessionsHtml & extractSessionLogRaw：原始对话展开入口 + 原文无损提取 + 清理关闭注记', () => {
  const html = runRawSessionsHtml(SAMPLE_RUN, SAMPLE_TRACE);
  assert.match(html, /data-raw-sess-toggle="session-raw-run276-developer-system"/);
  assert.match(html, /展开原始对话/);
  assert.match(html, /关闭（默认全量留痕）/);
  assert.match(html, /runtime-artifact-cleanup/);

  const yamlDoc = 'apiVersion: core/v1\nkind: SessionLog\nspec:\n  format: raw\n  raw: |\n    line one\n    line two\n';
  const raw = extractSessionLogRaw(yamlDoc);
  assert.equal(raw, 'line one\nline two\n');
});
