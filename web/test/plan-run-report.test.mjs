import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readPlanRunReport, planReportHtml, reportHeading } from '../src/screens/plan-run-report.js';

const markdown = '# Acceptance\n\nEvidence <script>throw 1</script>\n';
const digest = createHash('sha256').update(markdown).digest('hex');

test('jump to the development section skips historical runs with the same prefix', () => {
  const root = { querySelectorAll: () => [{ textContent: 'run 112' }, { textContent: '本轮（run 11）' }] };
  assert.equal(reportHeading(root, 11)?.textContent, '本轮（run 11）');
  assert.equal(reportHeading(root, 1), null);
});

function fixture() {
  const involved = 'ChangePlan/sample/ch-7';
  const stages = ['development', 'deployment', 'verification'].map((kind, i) => ({
    system: 'sample', kind, run: i + 1, workflow: 'Workflow/sample/' + kind, state: 'Succeeded',
  }));
  const plan = { kind: 'ChangePlan', metadata: { scope: 'sample', name: 'ch-7' },
    status: { stages }, spec: { target: 'DesignDoc/sample/<input>' } };
  const traces = stages.map(s => ({ run: {
    involved, run: s.run, status: 'converged', workflow: s.kind, workflowScope: 'sample',
  } }));
  traces[0].artifacts = [{ kind: 'NodeResult', summary: JSON.stringify({
    summary: 'regression covered\n\n{"verdict":"advance"}\n[dec',
  }) }];
  traces[2].run.verify = { ok: true, passChecks: 1,
    findings: [{ rule: 'cases', severity: 'pass', message: 'evidence sha256=' + digest }] };
  const doc = { kind: 'AcceptanceDoc', spec: { plan: involved, run: 3, workflow: 'verification',
    markdown, synopsis: 'fixed range' } };
  const api = {
    object: async (kind, scope, name) => {
      const item = { 'ChangePlan/sample/ch-7': plan, 'AcceptanceDoc/global/acceptance-run3': doc }[[kind, scope, name].join('/')];
      return { ok: !!item, data: { content: JSON.stringify(item) } };
    },
    workflowRunTrace: async id => ({ ok: !!traces[id - 1], data: traces[id - 1] }),
  };
  return { api, stages, traces, doc };
}

test('each stage links to a digest-checked report from the same change plan', async () => {
  const { api, stages, traces } = fixture();
  stages.push({ ...stages[2], unit: 'another', run: 5 });
  for (const trace of traces) {
    const model = await readPlanRunReport(api, trace);
    assert.equal(model.passed, true);
    assert.equal(model.archive.markdown, markdown);
    const summary = planReportHtml(model);
    assert.match(summary, /汇总结果/);
    assert.match(summary, /fixed range/);
    assert.match(summary, /verification\/r\/3/);
    assert.ok(summary.includes('/r/' + trace.run.run + '?tab=acceptance'));
    assert.doesNotMatch(summary, /<input>|data-plan-archive|\/r\/5/);
    const full = planReportHtml(model, true);
    assert.match(full, /data-report-download/);
    assert.match(full, /Evidence/);
    assert.doesNotMatch(full, /<script>/);
  }
});

test('failed deployment and empty verification never become acceptance from developer summary', async () => {
  const { api, stages, traces } = fixture();
  stages[2].run = 0;
  stages[2].state = 'AwaitingApproval';
  traces[1].run.status = 'failed';
  traces[1].artifacts = [{ kind: 'AgentSessionReceipt', summary: '{"summary":"release blocked"}' }];
  const model = await readPlanRunReport(api, traces[0]);
  const html = planReportHtml(model);
  assert.match(html, /release blocked/);
  assert.match(html, /regression covered/);
  assert.doesNotMatch(html, /独立验收通过|verdict|fixed range/);
});

test('discard a different plan, workflow, unit or superseded stage', async () => {
  const { api, traces, stages } = fixture();
  traces[2].run.involved = 'ChangePlan/sample/another';
  assert.equal((await readPlanRunReport(api, traces[0])).archive, null);
  traces[2].run.involved = traces[0].run.involved;
  traces[2].run.workflow = 'outside';
  assert.equal((await readPlanRunReport(api, traces[0])).archive, null);
  stages[0].run = 4;
  assert.equal(await readPlanRunReport(api, traces[0]), null);
  assert.equal(await readPlanRunReport(api, { run: { involved: 'Task/sample/item' } }), null);
});

test('independent verdicts require a matching terminal result and are distinct from archive availability', async () => {
  const { api, doc, traces } = fixture();
  for (const change of [{ markdown: 'altered' }, { run: 6 }, { plan: 'other' }, { workflow: 'other' }]) {
    const original = doc.spec;
    doc.spec = { ...original, ...change };
    const html = planReportHtml(await readPlanRunReport(api, traces[0]), true);
    assert.match(html, /不一致/);
    assert.doesNotMatch(html, /fixed range|data-report-download/);
    doc.spec = original;
  }
  traces[2].run.verify.ok = false;
  assert.equal((await readPlanRunReport(api, traces[0])).passed, false);
  traces[2].run.verify.ok = true;
  traces[2].run.status = 'suspended';
  assert.equal((await readPlanRunReport(api, traces[0])).passed, false);
  api.workflowRunTrace = async () => { throw new Error('unreadable'); };
  const model = await readPlanRunReport(api, traces[0]);
  assert.match(planReportHtml(model), /暂不可读/);
  assert.equal(model.archive, null);
});

test('maintenance and bootstrap reports follow the same plan through verification',async()=>{
  const {api,stages,traces}=fixture();
  stages[0].kind='bootstrap';
  stages[1].kind='operations';
  const report=await readPlanRunReport(api,traces[1]);
  assert.equal(report.passed,true);
  const html=planReportHtml(report,true);
  assert.match(html,/初始化 #1/);
  assert.match(html,/维护 #2/);
  assert.match(html,/独立验收 #3/);
});

test('acceptance report surfaces readable verification evidence, screenshots and deployment facts', async () => {
  const plan = { kind: 'ChangePlan', metadata: { scope: 'sample', name: 'ch-9' },
    status: { stages: [{ system: 'shop', kind: 'verification', run: 9, workflow: 'Workflow/sample/verify', state: 'Succeeded', unit: 'u' }] },
    spec: { target: 'ServiceDesc/sample/shop' } };
  const verifyDoc = { kind: 'VerifyReport', spec: { run: 9, target: 'https://shop.dev', summary: { pages: 1, ok: 1 },
    pages: [{ route: '#/home', verdict: 'ok', screenshot: '/tmp/page-audit/01-home.png',
      findings: [{ dimension: 'layout', severity: 'P2', what: '边距偏小', evidence: '实测 4px' }] }] } };
  const trace = { run: { involved: 'ChangePlan/sample/ch-9', run: 9, status: 'converged', workflow: 'verify', workflowScope: 'sample',
      verify: { ok: true, passChecks: 1, findings: [{ rule: 'ui-home', severity: 'pass', message: 'evidence sha256=' + 'a'.repeat(64),
        evidence: '首页可打开，登录入口可见', screenshots: ['/tmp/page-audit/02-home.png'] }] } },
    artifacts: [
      { kind: 'VerifyReport', scope: 'global', name: 'verify-report-run9' },
      { kind: 'NodeResult', role: 'result', summary: JSON.stringify({
        summary: JSON.stringify({ deployments: { shop: { ok: true, health: 200 } }, commit: 'abcdef1234567890' }) }) },
    ],
    rawSessions: [{ docKind: 'SessionLog', docScope: 'global', docName: 'session-raw-run9' }] };
  const api = {
    object: async (kind, scope, name) => {
      const found = { 'ChangePlan/sample/ch-9': plan, 'VerifyReport/global/verify-report-run9': verifyDoc }[[kind, scope, name].join('/')];
      return found ? { ok: true, data: { content: JSON.stringify(found) } } : { ok: false };
    },
    workflowRunTrace: async () => ({ ok: false }),
  };
  const model = await readPlanRunReport(api, trace);
  assert.equal(model.passed, true);
  const html = planReportHtml(model, true);
  assert.match(html, /首页可打开，登录入口可见/);
  assert.match(html, /\/v1\/assets\/tmp\/page-audit\/02-home\.png/);
  assert.match(html, /边距偏小/);
  assert.match(html, /实测 4px/);
  assert.match(html, /\/v1\/assets\/tmp\/page-audit\/01-home\.png/);
  assert.match(html, /部署正常（健康 200）/);
  assert.match(html, /原始会话/);
});

test('digest-only receipts are shown honestly instead of as opaque evidence', async () => {
  const plan = { kind: 'ChangePlan', metadata: { scope: 'sample', name: 'ch-10' },
    status: { stages: [{ system: 'shop', kind: 'verification', run: 10, workflow: 'Workflow/sample/verify', state: 'Succeeded', unit: 'u' }] },
    spec: { target: 'ServiceDesc/sample/shop' } };
  const trace = { run: { involved: 'ChangePlan/sample/ch-10', run: 10, status: 'converged', workflow: 'verify', workflowScope: 'sample',
      verify: { ok: true, passChecks: 1, findings: [{ rule: 'cases', severity: 'pass', message: 'evidence sha256=' + 'b'.repeat(64) }] } },
    artifacts: [] };
  const api = { object: async (kind, scope, name) => {
    const found = { 'ChangePlan/sample/ch-10': plan }[[kind, scope, name].join('/')];
    return found ? { ok: true, data: { content: JSON.stringify(found) } } : { ok: false };
  }, workflowRunTrace: async () => ({ ok: false }) };
  const html = planReportHtml(await readPlanRunReport(api, trace), true);
  assert.match(html, /验收器只返回了证据摘要/);
  assert.match(html, /未提供可读验收报告或浏览器截图/);
  assert.match(html, /bbbbbbbbbbbb/);
  trace.run.verify.findings[0].evidence = 'YAML audit 123';
  const detailed = planReportHtml(await readPlanRunReport(api, trace), true);
  assert.match(detailed, /YAML audit 123/);
  assert.match(detailed, /bbbbbbbbbbbb/);
  assert.doesNotMatch(detailed, /只返回了证据摘要|未提供可读验收报告|暂无可读取的验收报告原文/);
});
