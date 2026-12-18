import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readFileSync } from 'node:fs';
import { executionSourceText, runSummaryHtml, runSummaryOf, workflowNodesHtml } from '../src/screens/workflow-run-detail.js';
import { detailBodyHtml } from '../src/screens/events.js';
import { workloadHistoryHtml } from '../src/screens/workload-history.js';
import { consoleDom } from './helpers/console-dom.mjs';

const artifact = (node, name, role, summary, kind = 'NodeResult') =>
  ({ node, name, role, kind, summary: JSON.stringify(summary) });
const run = {
  run: 12,
  status: 'converged',
  eventId: 'evt-fixture',
  nodes: [
    { name: 'inspect', phase: 'Inspecting', nodeExecute: 'NodeExecuteOps/global/inspect' },
    { name: 'plan', phase: 'Planning', unit: 'agent' },
    { name: 'execute', phase: 'Executing', unit: 'agent' },
  ],
  history: [{ from: 'Inspecting', to: 'Planning' }, { from: 'Planning', to: 'Executing' }],
  phase: 'Executing',
};
const events = [{ eventId: 'evt-fixture', type: 'DevOpsIncidentRequested', note: '{"reason":"Unhealthy"}' }];
const artifacts = [
  artifact('inspect', 'inspect:planItem', 'planItem', { observed: { ready: 0, desired: 1 } }),
  artifact('inspect', 'inspect:diff', 'diff', { patch: [{ op: 'test' }] }),
];

test('task summaries use the submitted content and keep the original trigger reachable', () => {
  const body = '**检查** \x60服务状态\x60';
  const header = 'routeRecord: title=检查\npreflight=' + 'a'.repeat(64);
  for (const note of ['routeRecord: title=检查\n' + body, header + '\n' + body, header.replace('\n', ' ') + ' ' + body]) {
    const trigger = { eventId: run.eventId, type: 'ChatTaskSubmitted', note };
    const html = runSummaryHtml(run, { trigger }, new Map());
    assert.match(html, /<strong>检查<\/strong>.*<code[^>]*>服务状态<\/code>/);
    assert.match(html, /data-go="event\/evt-fixture"/);
    assert.doesNotMatch(html, /routeRecord|preflight=|run-summary-more/);
    assert.equal(trigger.note, note);
  }
});

test('the three long summaries can be expanded separately without losing evidence', t => {
  const { app } = consoleDom(t);
  const body = '请核对'.repeat(50) + ' **最后一步**';
  const event = { eventId: run.eventId, note: 'routeRecord: title=请核对\n' + body };
  const receipt = artifact('execute', 'receipt', 'result', { summary: '已检查服务 filesTouched: service.md' });
  const failureReason = '未完成\n'.repeat(7) + '<request>';
  app.innerHTML = runSummaryHtml({ ...run, status: 'failed', failureReason }, { events: [event], artifacts: [receipt] }, new Map());
  for (const key of ['problem', 'action', 'result']) {
    const more = app.querySelector('details[data-run-section="summary-' + key + '"]');
    assert.ok(more && !more.open);
    assert.ok(more.querySelector('.run-summary-preview').textContent.length <= 97);
  }
  assert.equal(app.querySelector('.run-summary-problem strong').textContent, '最后一步');
  assert.equal(app.querySelector('.run-summary-action pre').textContent, 'filesTouched: service.md');
  assert.equal(app.querySelector('.run-summary-result p').textContent, failureReason);
  assert.equal(app.querySelectorAll('request').length, 0);
});

test('ordinary event notes stay literal and keep routing-like text in their body', () => {
  const note = '系统日志 <request>\nrouteRecord: title=记录\npreflight=' + 'a'.repeat(64);
  const trace = { events: [{ eventId: run.eventId, note }] };
  assert.equal(runSummaryOf(run, trace, new Map()).problem, note);
  assert.match(runSummaryHtml(run, trace, new Map()), /系统日志 &lt;request&gt;/);
});

test('summary separates a proposed change from a verified rollout', () => {
  const waiting = runSummaryOf({ ...run, status: 'running' }, { events, artifacts }, new Map());
  assert.equal(waiting.problem, '健康探针失败');
  assert.match(waiting.action, /生成.*等待/);
  const verified = artifact('execute', 'execute:result', 'result', {
    verified: true, rolloutConfirmed: true, observed: { ready: 1, desired: 1 },
  });
  const concluded = runSummaryOf(run, { events, artifacts: [...artifacts, verified] }, new Map());
  assert.match(concluded.action, /已应用/);
  assert.match(concluded.verdict, /0\/1 → 1\/1/);
});

test('repair summaries link follow-up runs and distinguish CI from release receipts', () => {
  const followup = {
    type: 'IncidentRepairLinked', note: JSON.stringify({ repair: { run: 15, workflow: 'inner-bug-repair' } }),
  };
  const result = { verified: true, build: { number: 1 }, releases: { test: { verified: true, build: { number: 2 } } } };
  const summary = (result) => runSummaryHtml(run, {
    events: [...events, followup], artifacts: [artifact('verify', 'verify:result', 'result', result)],
  }, new Map());
  assert.match(summary(result), /测试发布通过[\s\S]*构建验收 #1[\s\S]*测试发布 #2/);
  assert.match(summary(result), /wf\/inner-bug-repair\/r\/15/);
  result.releases.production = { verified: false, build: { number: 3 } };
  assert.match(summary(result), /正式发布尚未验证/);
  result.releases.production.verified = true;
  assert.match(summary(result), /正式发布通过[\s\S]*构建验收 #1[\s\S]*测试发布 #2[\s\S]*正式发布 #3/);
  assert.match(summary({ verified: true, deliveryStatus: 'release-unconfigured' }), /验收通过，未配置发布/);
});

test('failed repair shows the original build and later verified release for the same event and commit', () => {
  const repair = { ...run, workflow: 'inner-bug-repair', status: 'failed' };
  const repository = 'https://ci.example.test/team/service';
  const commit = 'a'.repeat(40);
  const receipt = (number, status, commitHash = commit) => ({
    verified: status === 'SUCCESSFUL', build: { number, status, commitHash },
  });
  const plan = artifact('prepare', 'prepare:planItem', 'planItem', { repository, issueNumber: 2 });
  const followup = (id) => ({
    type: 'IncidentRepairLinked', note: JSON.stringify({ repair: { run: id, workflow: repair.workflow } }),
  });
  const trace = {
    events: [...events, followup(12), followup(15)],
    relations: { parentRun: 11, parentWorkflow: 'kube-inner-log-monitor' },
    artifacts: [plan, artifact('verify', 'verify:result', 'result', {
      ...receipt(21, 'SUCCESSFUL'), commit, releases: { test: receipt(20, 'FAILED') },
    })],
  };
  const replayResult = (sha, releaseCommit = sha) => artifact('report', 'report:result', 'result', {
    ...receipt(22, 'SUCCESSFUL', sha), commit: sha, reported: true, issueNumber: 2,
    releases: { test: receipt(20, 'SUCCESSFUL', sha), production: receipt(23, 'SUCCESSFUL', releaseCommit) },
  });
  const replay = { run: { ...repair, run: 15, status: 'converged' }, artifacts: [plan, replayResult(commit)] };
  const resultHtml = (candidate) => runSummaryHtml(repair, trace, new Map(), candidate).split('<h2>验收结果</h2>')[1];
  const html = resultHtml(replay);
  const [original, published] = html.split('data-run-release-followup');
  assert.match(original, /测试发布失败[\s\S]*kube-inner 监控触发 #11/);
  assert.match(original, /~builds\/21[\s\S]*~builds\/20[\s\S]*失败/);
  assert.match(published, /同一提交后续发布 #15[\s\S]*~builds\/22[\s\S]*~builds\/20[\s\S]*~builds\/23/);
  assert.match(published, /~issues\/2[\s\S]*已回写/);
  assert.doesNotMatch(html, /wf\/inner-bug-repair\/r\/12/);
  assert.doesNotMatch(resultHtml({ ...replay, run: { ...replay.run, eventId: 'evt-other' } }), /data-run-release-followup/);
  assert.doesNotMatch(resultHtml({ ...replay, artifacts: [plan, replayResult('b'.repeat(40))] }), /data-run-release-followup/);
  assert.doesNotMatch(resultHtml({ ...replay, artifacts: [plan, replayResult(commit, 'b'.repeat(40))] }), /data-run-release-followup/);
});

test('node view groups a plan doc, event, script revision and exact session at their origin', () => {
  const definitions = [
    ...artifacts,
    { node: 'plan', name: 'plan-fixture', kind: 'PlanDoc', scope: 'team/example', role: 'plan' },
    artifact('inspect', 'inspect:r7', 'source', { name: 'inspect', scope: 'global', revision: 7 }, 'NodeExecutionSource'),
    artifact('execute', 'execute:session', 'session', { sessionId: 'fixture-thread', status: 'failed' }, 'AgentSessionReceipt'),
  ];
  const event = { eventId: 'evt-exact-node', type: 'ExecFailed', node: 'execute', level: 'error', note: '<test error>' };
  const trace = {
    artifacts: definitions,
    events: [...events, event],
    rawSessions: [{ node: 'execute', docName: 'session-fixture', sessionId: 'fixture-thread' }],
  };
  const html = workflowNodesHtml(run, trace, {}, new Map(), { events: () => [] }, '', '');
  const inspect = html.slice(html.indexOf('data-run-node="inspect"'), html.indexOf('data-run-node="plan"'));
  const plan = html.slice(html.indexOf('data-run-node="plan"'), html.indexOf('data-run-node="execute"'));
  const execute = html.slice(html.indexOf('data-run-node="execute"'));
  assert.match(inspect, /执行脚本 · r7/);
  assert.match(inspect, /变更补丁/);
  assert.match(inspect, /<\/details><div class="run-node-settings"><button[^>]+>节点配置/);
  assert.match(plan, /plan-fixture/);
  assert.match(execute, /session-fixture/);
  assert.match(execute, /&quot;status&quot;: &quot;failed&quot;/);
  assert.match(execute, /event\/evt-exact-node/);
  assert.match(execute, /&lt;test error&gt;/);
  assert.equal(html.match(/event\/evt-exact-node/g)?.length, 1);
});

test('source includes the declared raw body or CLI command', () => {
  assert.equal(executionSourceText('spec:\n  implementation:\n    script:\n      body: |\n        printf hello\n'), 'printf hello\n');
  assert.equal(executionSourceText('spec:\n  implementation:\n    cli:\n      command: tool\n      args: ["a b"]\n'), '"tool" "a b"');
});

test('inspect retains the Event link and observation type when the event is missing from the timeline', () => {
  const event = artifact('inspect', 'inspect:event', 'event', {
    id: 'evt-fixture', type: 'DevOpsIncidentRequested', observationType: 'Error', reason: 'dependency-unavailable',
  });
  const html = workflowNodesHtml(run, { events: [], artifacts: [event] }, {}, new Map(), { events: () => [] }, '', '');
  assert.match(html, /data-run-node="inspect"[\s\S]*运维处置请求 · 依赖连接失败[\s\S]*event\/evt-fixture/);
  assert.match(html, /&quot;observationType&quot;: &quot;Error&quot;/);
});

test('monitor excerpt is readable in both views and escaped as text', () => {
  const event = {
    eventId: 'evt-fixture', source: 'connector', type: 'DevOpsIncidentRequested', dedupKey: 'inner-devops:fixture',
    note: JSON.stringify({ group: { fields: { reason: 'application-error' },
      evidence: { source: 'pod-log', message: 'fixture queue refused <request>' } } }),
  };
  const summary = runSummaryHtml({ ...run, eventId: event.eventId }, { events: [event], artifacts }, new Map());
  assert.match(summary, /应用报错/);
  assert.match(summary, /fixture queue refused &lt;request&gt;/);
  const detail = detailBodyHtml(event, []);
  assert.match(detail, /data-incident-evidence[\s\S]*fixture queue refused &lt;request&gt;/);
});

test('the entry gate is reachable and an inherited session stays off the verification node', () => {
  const session = 'fixture-session';
  const historical = {
    run: 772, eventId: 'archive-trigger', phase: 'Reporting', status: 'converged', sessionId: session,
    nodes: [
      { name: 'event', phase: 'Idle', unit: 'gate' },
      { name: 'remediate', phase: 'Executing', unit: 'agent' },
      { name: 'verify', phase: 'Watching', unit: 'nodeExecute' },
      { name: 'report', phase: 'Reporting', unit: 'gate' },
    ],
    history: [
      { from: 'Idle', to: 'Executing', on: 'advance' },
      { from: 'Executing', to: 'Executing', on: 'agentcli-resume', sessionId: session },
      { from: 'Executing', to: 'Watching', on: 'advance' },
      { from: 'Watching', to: 'Watching', on: 'nodeExecute-resume', sessionId: session },
      { from: 'Watching', to: 'Reporting', on: 'verified' },
      { from: 'Reporting', to: 'Reporting', on: 'converged' },
    ],
  };
  const html = workflowNodesHtml(historical, {
    events: [{ eventId: historical.eventId, type: 'DevOpsIncidentRequested' }],
    artifacts: [artifact('remediate', 'remediate:receipt', 'session', { sessionId: session }, 'AgentSessionReceipt')],
  }, {}, new Map(), { events: () => [] }, '', '');
  assert.match(html, /data-run-node-toggle="event"[\s\S]*event\/archive-trigger/);
  assert.match(html, /data-run-node-toggle="report"/);
  assert.doesNotMatch(html, /未到达的节点/);
  assert.equal(html.match(/>Agent 会话<\/summary>/g)?.length, 1);
});

test('workload events link to the monitoring archive even when the live object has disappeared', () => {
  const ref = { kind: 'Deployment', namespace: 'example', name: 'gone' };
  const record = {
    eventId: 'fixture-incident', involved: 'Deployment/example/gone', type: 'DevOpsIncidentRequested',
    source: 'connector', dedupKey: 'inner-devops:fixture',
    note: JSON.stringify({ group: { fields: { workload: 'Deployment/gone', reason: 'application-error' },
      evidence: { source: 'pod-log', message: 'queue stopped' } } }),
  };
  const detail = detailBodyHtml(record, []);
  assert.match(detail, /data-go="workload\/Deployment\/example\/gone"/);
  assert.doesNotMatch(detail, /data-go="obj\/Deployment/);
  const archive = workloadHistoryHtml(ref, [record], { sample: { namespace: 'example', availability: [] } });
  assert.match(archive, /最近采样未找到该工作负载/);
  assert.match(archive, /event\/fixture-incident[\s\S]*queue stopped/);
});

test('a completion event links to its recorded run and the actual workflow', () => {
  const body = detailBodyHtml({
    type: 'OpenAICLISessionCompleted', involved: 'Workflow/global/fixture', run: 772,
    runRef: { run: 772, workflow: 'fixture', workflowScope: 'system', relation: 'target' },
  }, []);
  assert.match(body, /data-go="wf\/fixture\/r\/772"/);
  assert.doesNotMatch(body, /data-go="obj\/Workflow\/global\/fixture"/);
});


test('子任务派发和失败记录使用可读文案', () => {
  const dispatch = {
    run: 797, status: 'failed', phase: 'Failed',
    nodes: [{ name: 'dev-flow', phase: 'Executing', unit: 'workflow' }],
    history: [
      { from: 'Executing', to: 'Executing', on: 'fanout-spawn', note: 'nested:main-codex-development' },
      { from: 'Executing', to: 'Failed', on: 'fanout-failed', note: '子 run 798 失败' },
    ],
  };
  const html = workflowNodesHtml(dispatch, { events: [], artifacts: [] }, {}, new Map(), { events: () => [] }, '', '');
  assert.match(html, /派发子任务/);
  assert.match(html, /子任务 #798 执行失败/);
  assert.doesNotMatch(html, /fanout-(?:spawn|failed)|nested:main-codex-development/);
});

test('只读诊断的结果和流转在归档节点上直接展示', () => {
  const observed = { desired: 1, ready: 1 };
  const archived = {
    run: 796, phase: 'Watching', status: 'converged',
    nodes: [
      { name: 'remediate', phase: 'Executing', unit: 'agent' },
      { name: 'verify', phase: 'Watching', unit: 'nodeExecute' },
    ],
    history: [
      { from: 'Executing', to: 'Executing', on: 'agentcli-resume', note: 'decision:advance' },
      { from: 'Executing', to: 'Watching', on: 'advance' },
    ],
  };
  const trace = { artifacts: [
    artifact('inspect', 'inspect:planItem', 'planItem', { restartRequested: false, observed }),
    artifact('inspect', 'inspect:diff', 'diff', { patch: [] }),
    artifact('remediate', 'remediate:result', 'result', {
      sessionId: 'fixture', decision: 'advance', summary: '目标服务就绪，下游同步仍未确认恢复。\n\n诊断详情',
    }),
    artifact('verify', 'verify:result', 'result', { verified: true, rolloutConfirmed: false, observed }),
  ] };
  const scheme = { spec: { phases: [{ name: 'verify', phase: 'Watching', title: '检查目标工作负载' }] } };
  const summary = runSummaryOf(archived, trace, new Map());
  assert.match(summary.action, /只读诊断，未应用变更/);
  assert.match(summary.verdict, /已核对目标工作负载.*1\/1/);
  assert.doesNotMatch(summary.verdict, /验收通过/);
  const html = workflowNodesHtml(archived, trace, scheme, new Map(), { events: () => [] }, '', '');
  assert.match(html, /data-run-node-conclusion[\s\S]*继续到「检查目标工作负载」[\s\S]*下游同步仍未确认恢复/);
});

test('workflow sources link to the original Issue and exact Event', () => {
  const event = { eventId: 'issue-event', type: 'GitHubIssue', note: JSON.stringify({
    issue: { number: 42, html_url: 'https://github.com/acme/widgets/issues/42' },
  }) };
  const fromIssue = runSummaryHtml({ ...run, eventId: event.eventId }, { events: [event] }, new Map());
  assert.match(fromIssue, /href="https:\/\/github.com\/acme\/widgets\/issues\/42"/);
  assert.match(fromIssue, /data-go="event\/issue-event"/);
  const fromEvent = runSummaryHtml(run, { trigger: { eventId: 'evt-fixture' }, relations: {
    issues: [{ repo: 'acme/widgets', number: 42 }],
  } }, new Map());
  assert.match(fromEvent, /data-go="event\/evt-fixture"/);
  assert.doesNotMatch(fromEvent, /查看来源 Issue/);
});

test('R-UX-17 版型一致：未执行步骤=run-node 卡形态（skipped tone + compact），裸 ul 退役', () => {
  const src = readFileSync(new URL('../src/screens/workflow-run-detail.js', import.meta.url), 'utf8');
  assert.match(src, /run-node-list-compact/, '未执行步骤走 compact run-node 卡');
  assert.match(src, /data-node-tone="skipped"/, 'skipped 色调在册');
  assert.match(src, /未到达/, '状态徽标=未到达');
  assert.doesNotMatch(src, /'<ul>' \+ unvisited/, '裸 ul 形态退役');
});

test('successful retry preserves history without a stale failure verdict', () => {
  const recovered = { ...run, failureReason: '旧失败', history: [
    { from: 'Inspecting', to: 'Inspecting', on: 'agentcli-error' },
    { from: 'Inspecting', to: 'Inspecting', on: 'agentcli-resume' },
    { from: 'Inspecting', to: 'Planning', on: 'advance' },
  ] };
  const trace = { events: [], artifacts: [] };
  const html = workflowNodesHtml(recovered, trace, {}, new Map(), { events: () => [] }, '', '');
  assert.match(html, /重试后完成/);
  assert.doesNotMatch(runSummaryOf(recovered, trace, new Map()).verdict, /旧失败/);
  const fail = {...recovered, status:'failed', history:[{from:'Inspecting',to:'Failed',on:'blocked'}]};
  assert.match(workflowNodesHtml(fail, trace, {}, new Map(), { events: () => [] }, '', ''), /执行异常/);
});

test('collection reports coverage gaps independently of run status', () => {
  const detail = runSummaryOf({ ...run, workflow:'sybran-upstream-collect' }, { events: [], artifacts: [
    artifact('read', 'monitor', 'result', { summary:{'elk-test':{logs:136,status:'ok'}, 'kubernetes-bi':{pods:37,status:'ok',metrics:'forbidden'}, 'clickhouse-bi':{status:'missing-log-table'}} }),
  ] }, new Map());
  assert.match(detail.action, /136 条日志/);
  assert.match(detail.verdict, /无指标权限/);
  assert.match(detail.verdict, /未找到日志表/);
});
