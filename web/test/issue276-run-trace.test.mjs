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
  rawSessionIdChip,
} from '../src/screens/run-trace.js';
import { wfRunStepsArtifactsHtml, wfNodeHistoryLinks, wfNodesByPhase } from '../src/screens/workflow-parts.js';
// #285 run 视图节点行单点纯函数（产物映射 / note 格式化 / 中文徽标 / 自耗时 / bind 判决）。
import {
  runNodeArtifactsOf, runNodeNoteHtml, runNodeStateBadge, runNodeDurationsOf, runBindVerdictsHtml,
} from '../src/screens/run-trace.js';
// #282 run 时长 / token 统计（列表列 + 详情统计卡同源单点）。
import { runTokensTotalOf, runDurationOf, runStatsCardHtml } from '../src/screens/run-trace.js';
import { wfRunsHtml } from '../src/screens/workflow-parts.js';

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

test('#276 ⑤b raw session sessionId 下钻入口：真实 session-* 出 #/headless/:sid chip，任务锚不出', () => {
  const html = runRawSessionsHtml(SAMPLE_RUN, SAMPLE_TRACE);
  assert.match(html, /data-go="headless\/session-dev-276"/);
  assert.match(html, /下钻会话/);
  // 任务锚（inner:/pid: 等非 dsh 会话 id）不出 chip——只退回原文展示。
  assert.equal(rawSessionIdChip('inner:report'), '');
  assert.equal(rawSessionIdChip('pid:12345'), '');
  assert.equal(rawSessionIdChip(''), '');
  const chipHtml = rawSessionIdChip('session-dev-276');
  assert.match(chipHtml, /headless\/session-dev-276/);
});

/* ── #285 bug(run 视图)：产物单点映射 / note 链接化 / 中文状态徽标 / 节点自耗时 / bind 判决 ── */

// #285 复现样本：run26597 收敛批（merge-results 结构化 note / docs-DB 扫出的无主产物）。
const R285_RUN = {
  run: 26597, workflow: 'gh-issue-trigger', status: 'converged', phase: 'Reporting',
  startedAt: '2026-12-05T22:00:00Z',
  history: [
    { from: 'Idle', to: 'Analyzing', on: 'advance', at: '2026-12-05T22:00:00Z' },
    { from: 'Analyzing', to: 'AwaitingApproval', on: 'worth_fixing', at: '2026-12-05T22:01:00Z', note: '判定 1 fix / 1 defer' },
    { from: 'AwaitingApproval', to: 'Executing', on: 'grant-remembered', at: '2026-12-05T22:01:10Z' },
    { from: 'Executing', to: 'Reporting', on: 'advance', at: '2026-12-05T22:03:00Z',
      note: '{"parentRun":26597,"children":[{"run":26599,"itemKey":"268","status":"converged"},{"run":26600,"itemKey":"269","status":"failed"}],"action":"merge"}' },
  ],
};
const R285_NODES = [
  { key: 'gh-issue-fetch', name: 'gh-issue-fetch', phase: 'Idle', unit: '' },
  { key: 'batch-judge', name: 'batch-judge', phase: 'Analyzing', unit: 'agent' },
  { key: 'approval-gate', name: 'approval-gate', phase: 'AwaitingApproval', unit: '' },
  { key: 'merge-results', name: 'merge-results', phase: 'Reporting', unit: 'service' },
];
const R285_TRACE = {
  run: R285_RUN,
  artifacts: [
    // 显式 node：只挂 batch-judge。
    { node: 'batch-judge', phase: 'Analyzing', kind: 'WorkflowPlan', scope: 'global', name: 'plan-run26597', role: 'defer', summary: 'judge: bind → needs-friddle' },
    // docs-DB 扫描产物（无 node 无 phase）：名称唯一命中 merge-results；其余落 run 级一次。
    { kind: 'DocumentDiff', scope: 'global', name: 'inneragent-merge-results-run26597', role: 'artifact' },
    { kind: 'DocumentDiff', scope: 'global', name: 'inneragent-approval-run26597', role: 'verdict' },
    { kind: 'DocumentDiff', scope: 'global', name: 'trustgate-batch-judge-run26597', role: 'artifact' },
  ],
  relations: { issues: [
    { repo: 'core_system_workservice', key: '268', number: 268, action: 'defer', title: 'bind 项',
      reason: 'judge: bind | 依据: 证据不足；needs-friddle + @friddle 人工裁决（自动化面不动作）' },
    { repo: 'core_system_workservice', key: '269', number: 269, action: 'defer', title: '普通暂缓', reason: '低价值不修' },
  ] },
};

test('#285 ① runNodeArtifactsOf：显式 node 命中 / 名称唯一命中 / 未定位 run 级一次呈现', () => {
  const { ofNode, unlocated } = runNodeArtifactsOf(R285_RUN, R285_NODES, R285_TRACE);
  // 显式 node：plan-run26597 挂 batch-judge；trustgate-batch-judge 名称唯一命中同节点。
  assert.deepEqual((ofNode.get('batch-judge') || []).map((d) => d.name),
    ['plan-run26597', 'trustgate-batch-judge-run26597']);
  // 名称唯一命中：inneragent-merge-results-run26597 只挂 merge-results，不再全节点复读。
  assert.deepEqual((ofNode.get('merge-results') || []).map((d) => d.name), ['inneragent-merge-results-run26597']);
  // 未定位（名称/相位均无法唯一命中）：落 run 级一次。
  assert.deepEqual(unlocated.map((d) => d.name), ['inneragent-approval-run26597']);
  // approval-gate / gh-issue-fetch 节点不再复读产物。
  assert.equal(ofNode.get('approval-gate'), undefined);
  assert.equal(ofNode.get('gh-issue-fetch'), undefined);
});

test('#285 ② runNodeNoteHtml：merge-results 结构化 note 父/子 run 链接化不裸吐 JSON', () => {
  const note = R285_RUN.history[3].note;
  const html = runNodeNoteHtml(note, 'gh-issue-trigger');
  assert.match(html, /父 run #26597/);
  assert.match(html, /子 run #26599/);
  assert.match(html, /data-go="wf\/gh-issue-trigger\/r\/26599"/);
  assert.doesNotMatch(html, /\{"parentRun"/, '不得裸吐原始 JSON');
  // 普通文本 note 原样转义，不误伤。
  const plain = runNodeNoteHtml('判定 1 fix / 1 defer', 'x');
  assert.match(plain, /判定 1 fix \/ 1 defer/);
});

test('#285 ③ runNodeStateBadge：收敛 run 中文徽标、不残留 Idle、到过=已走过、缺席=未到达', () => {
  const visited = new Set(['batch-judge', 'approval-gate', 'merge-results']);
  // 当前相位 + 在途 run → 人话状态词（等审批/运行中/已挂起），不冒英文相位词。
  const running = { ...R285_RUN, status: 'suspended', suspendWhy: 'approval' };
  assert.match(runNodeStateBadge(running, R285_NODES[3], visited), /等审批/);
  // 收敛 run 的当前相位节点 → 已走过（终态不冒「运行中」）。
  assert.match(runNodeStateBadge(R285_RUN, R285_NODES[3], visited), /已走过/);
  // 到过 → 已走过。
  assert.match(runNodeStateBadge(R285_RUN, R285_NODES[1], visited), /已走过/);
  // 收敛 run 未到过的 Idle 相位 → 未到达（不残留 Idle 徽标）。
  const idle = runNodeStateBadge(R285_RUN, R285_NODES[0], visited);
  assert.match(idle, /未到达/);
  assert.doesNotMatch(idle, /Idle/);
});

test('#285 ④ runNodeDurationsOf：history 相邻差记到前相位节点（末行无后继不计）', () => {
  const durations = runNodeDurationsOf(R285_RUN, R285_NODES);
  // Analyzing 22:00:00→22:01:00 = 60s；AwaitingApproval 22:01:00→22:01:10 = 10s；
  // Executing 22:01:10→22:03:00 = 110s 记不到节点（无 Executing 声明）→ 不出表。
  assert.equal(durations.get('batch-judge'), 60000);
  assert.equal(durations.get('approval-gate'), 10000);
  assert.equal(durations.get('merge-results'), undefined);
});

test('#285 ⑤ runBindVerdictsHtml：defer/bind 判决行 + bind 项人工裁决入口深链 approvals', () => {
  const html = runBindVerdictsHtml(R285_RUN, R285_TRACE);
  assert.match(html, /data-run-bind-verdict="268"/);
  assert.match(html, /bind 需人工裁决/);
  assert.match(html, /data-go="approvals\/26597"/, 'bind 项给人工裁决入口');
  assert.match(html, /needs-friddle/);
  // 纯 defer（非 bind）行不出裁决入口。
  const row269 = html.split('data-run-bind-verdict="269"')[1].split('</div>')[0];
  assert.doesNotMatch(row269, /data-go="approvals/);
  assert.match(html, /defer 暂缓/);
  // 无判决=空串不装卡。
  assert.equal(runBindVerdictsHtml(R285_RUN, { relations: { issues: [] } }), '');
});

test('#285 ⑥ wfRunStepsArtifactsHtml：四件套同屏（产物单点映射 + 中文徽标 + 自耗时 + bind 判决 + run 级未定位产物一次）', () => {
  const links = wfNodeHistoryLinks(R285_RUN, wfNodesByPhase(R285_NODES));
  const html = wfRunStepsArtifactsHtml(R285_RUN, R285_NODES, links, [], R285_TRACE, { events: () => [] });
  assert.match(html, /data-run-bind-verdicts/);
  assert.match(html, /data-run-level-artifacts/);
  assert.match(html, /WorkflowPlan\/plan-run26597/);
  // 产物只出现一次（不再全节点重复错挂）——以可点链接（href）计数：一个产物一枚 chip。
  assert.equal((html.match(/doc\/WorkflowPlan\/global\/plan-run26597/g) || []).length, 1);
  assert.equal((html.match(/doc\/DocumentDiff\/global\/inneragent-merge-results-run26597/g) || []).length, 1);
  // 收敛 run 不残留 Idle 徽标词（相位 chip 的 Idle 词形是声明原文，徽标必须是中文）。
  assert.match(html, /未到达/);
  assert.match(html, /已走过/);
});

/* ── #282 feat(run 视图)：run 运行时长与 token 消耗统计 ── */

const R282_RUN = {
  run: 26601, workflow: 'gh-issue-trigger', status: 'converged', phase: 'Reporting',
  startedAt: '2026-12-05T22:00:00Z',
  history: [
    { from: 'Idle', to: 'Analyzing', on: 'advance', at: '2026-12-05T22:00:00Z' },
    { from: 'Analyzing', to: 'Reporting', on: 'advance', at: '2026-12-05T22:05:00Z' },
  ],
  llmSnapshots: [
    { node: 'batch-judge', at: '2026-12-05T22:00:10Z', tokens: { inputTokens: 1200, outputTokens: 300, cacheReadTokens: 500, cacheWriteTokens: 100 } },
    { node: 'batch-judge', at: '2026-12-05T22:01:10Z', tokens: { inputTokens: 800, outputTokens: 200 } },
    { node: 'merge-results', at: '2026-12-05T22:04:00Z', tokens: { inputTokens: 1000, outputTokens: 500, cacheReadTokens: 0, cacheWriteTokens: 0 } },
  ],
};

test('#282 ① runTokensTotalOf：llmSnapshots 四键域求和（usageTotal 同口径）；缺席=「无记录」不是 0', () => {
  const tok = runTokensTotalOf(R282_RUN);
  assert.equal(tok.input, 3000);
  assert.equal(tok.output, 1000);
  assert.equal(tok.cacheRead, 500);
  assert.equal(tok.cacheWrite, 100);
  assert.equal(tok.total, 4600);
  assert.equal(tok.calls, 3);
  // 无快照=显式无记录。
  assert.equal(runTokensTotalOf({}), null);
  assert.equal(runTokensTotalOf({ llmSnapshots: [{ node: 'x' }] }), null, '有快照但全无 tokens=仍是无记录');
});

test('#282 ② runDurationOf：终态=startedAt→history 末行；挂起=「已挂起 Xm」；缺席=无记录', () => {
  const now = Date.parse('2026-12-05T23:00:00Z');
  const done = runDurationOf(R282_RUN, now);
  assert.equal(done.word, '5m00s');
  assert.equal(done.hanging, false);
  const hung = runDurationOf({ ...R282_RUN, status: 'suspended' }, now);
  assert.equal(hung.hanging, true);
  assert.equal(hung.word, '已挂起 1h00m');
  assert.equal(runDurationOf({}, now).word, '无记录', 'startedAt 缺席=无记录不是 0');
});

test('#282 ③ runStatsCardHtml：详情顶部统计卡——时长+token 总量+分节点明细，缺席显式无记录', () => {
  const html = runStatsCardHtml(R282_RUN);
  assert.match(html, /data-run-stats-card/);
  assert.match(html, /时长 5m00s/);
  assert.match(html, /4,600/);
  assert.match(html, /分节点 token 明细/);
  assert.match(html, /batch-judge/);
  // 缺席 run：无记录不是 0。
  const empty = runStatsCardHtml({ run: 1, status: 'running', startedAt: '2026-12-05T22:00:00Z' });
  assert.match(empty, />—</, '无记录=破折号（#326）');
});

test('#282 ④ wfRunsHtml 列表：token 列（求和/无记录）+ 挂起等待时长词形', () => {
  const taskIdx = new Map();
  const html = wfRunsHtml([R282_RUN, { ...R282_RUN, run: 2, status: 'suspended', suspendWhy: '', startedAt: '2026-12-05T22:00:00Z' }], taskIdx, []);
  assert.match(html, /tok 4,600/);
  assert.match(html, /已挂起/, '挂起中 run 显示已等待时长');
  const none = wfRunsHtml([{ run: 3, workflow: 'x', status: 'running', involved: '' }], taskIdx, []);
  assert.match(none, />—</, 'token 无记录=破折号（#326）');
});
