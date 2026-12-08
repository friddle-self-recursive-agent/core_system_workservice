/* issue358-report-archive-ui.test.mjs —— #358 归档报告只读人读视图 + 会话发散入口锚测。
 * 零 DOM 纯函数直测：
 *   ① 归档报告词形识别（新旧两代名都认，非 DocumentDiff 不误伤）；
 *   ② run 归属只读 spec.run（不猜名字前缀）+ 执行结论切「做了什么/结果/下一步建议」；
 *   ③ 只读人读卡：无 Apply/改判/草稿/历史/AI 修文档编辑族 UI，YAML 折叠「原文」；
 *   ④ 四类跳转齐备（run / SessionLog / 关联 DocumentDiff 去重 / 议题）+ 发散按钮；
 *   ⑤ 发散注入正文含 core/trigger-* 标签 + 回链原报告 + 报告正文 + 关联产物；
 *   ⑥ relation 回链读侧：只认 target 绑定回原报告的会话。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  isReportArchiveObject,
  splitReportSections,
  parseReportArchive,
  dedupArtifacts,
  divergedSessionsOf,
  divergenceContextTextOf,
  reportArchiveViewHtml,
} from '../src/screens/report-archive-view.js';

const REPORT_YAML = `apiVersion: core/v1
kind: DocumentDiff
metadata: {name: inneragent-report-archive-run29283, scope: global, labels: {core/origin: workflow-engine}}
spec:
  target: Workflow/global/builtin-devops-core
  run: 29283
  agent: ops_core_inner_agent
  node: report-archive
  op: archive-report
  verdict: |
    做了什么：把归档报告改成只读人读卡，并加四类跳转。
    结果：build/vet 绿，锚测 10/10。
    下一步建议：merge 落 main 后关单。
`;

const TRACE = {
  run: { run: 29283, workflow: 'builtin-devops-core', phase: 'Reporting', status: 'converged' },
  rawSessions: [
    { node: 'developer-system', docName: 'session-raw-run29283-developer-system', sessionId: 'session-a', capturedAt: '2026-12-08T04:00:00Z' },
    { node: 'verify', docName: 'session-raw-run29283-verify', sessionId: 'session-b', capturedAt: '2026-12-08T04:05:00Z' },
    { node: 'developer-system', docName: 'session-raw-run29283-developer-system', sessionId: 'session-a' }, // 重复→去重
  ],
  artifacts: [
    { kind: 'DocumentDiff', name: 'inneragent-report-archive-run29283', role: 'summary' }, // 自身→排除
    { kind: 'DocumentDiff', name: 'inneragent-approval-run29283', role: 'verdict' },
    { kind: 'DocumentDiff', name: 'inneragent-approval-run29283', role: 'verdict' }, // 重复→去重
    { kind: 'AcceptanceDoc', name: 'acceptance-builtin-devops-core-run29283' }, // 非 DD→排除
  ],
  relations: { issues: [{ repo: 'core_system_workservice', number: 358, title: '归档报告只读化' }] },
};

test('#358 ① 归档报告词形识别（新旧两代）', () => {
  assert.equal(isReportArchiveObject({ kind: 'DocumentDiff', name: 'inneragent-report-archive-run29283' }), true);
  assert.equal(isReportArchiveObject({ kind: 'DocumentDiff', name: 'inneragent-report-archive-workflow-global-builtin-devops-core' }), true, '旧代锚名仍认');
  assert.equal(isReportArchiveObject({ kind: 'DocumentDiff', name: 'inneragent-doc-apply-run29283' }), false, '其它 inner 稿不误伤');
  assert.equal(isReportArchiveObject({ kind: 'SessionLog', name: 'inneragent-report-archive-run29283' }), false, '非 DD 不误伤');
  assert.equal(isReportArchiveObject(null), false);
});

test('#358 ② run 归属只读 spec.run + 结论分段', () => {
  const m = parseReportArchive(REPORT_YAML, { kind: 'DocumentDiff', scope: 'global', name: 'inneragent-report-archive-run29283' });
  assert.equal(m.run, 29283, 'run 来自 spec.run');
  assert.equal(m.workflow, 'builtin-devops-core');
  assert.equal(m.node, 'report-archive');
  assert.equal(m.sections.length, 3);
  assert.deepEqual(m.sections.map((s) => s.label), ['做了什么', '结果', '下一步建议']);
  assert.match(m.sections[0].body, /只读人读卡/);

  const flat = parseReportArchive('spec: {run: 1, verdict: 一句话结论}', {});
  assert.equal(flat.run, 1);
  assert.deepEqual(flat.sections.map((s) => s.label), ['执行结论'], '无标记=整段归入执行结论');
});

test('#358 ③ 只读卡无编辑族 UI + YAML 折叠原文', () => {
  const m = parseReportArchive(REPORT_YAML, { scope: 'global', name: 'inneragent-report-archive-run29283' });
  const html = reportArchiveViewHtml(m, REPORT_YAML, { trace: TRACE });
  assert.match(html, /data-ra-screen/, '走专用只读屏');
  assert.match(html, /归档产物 · 只读/);
  for (const ban of ['data-ed-tab', 'data-ed-apply', 'data-ed-textarea', '改判', '单稿', 'AI 修文档', 'data-ed-detail']) {
    assert.ok(!html.includes(ban), '不得出现编辑族 UI: ' + ban);
  }
  assert.match(html, /<details class="ra-raw"/, '机器 YAML 折叠进原文');
  assert.match(html, /原文（归档 YAML · 只读）/);
  assert.match(html, /做了什么/, '人读段上屏');
});

test('#358 ④ 四类跳转齐备 + 发散按钮', () => {
  const m = parseReportArchive(REPORT_YAML, { scope: 'global', name: 'inneragent-report-archive-run29283' });
  const html = reportArchiveViewHtml(m, REPORT_YAML, { trace: TRACE });
  // ① run 卡
  assert.match(html, /wf\/builtin-devops-core\/r\/29283/, 'run 卡跳运行详情');
  // ② SessionLog（developer / verify 各一，重复项被去重）
  assert.match(html, /SessionLog\/global\/session-raw-run29283-developer-system/, 'developer SessionLog');
  assert.match(html, /SessionLog\/global\/session-raw-run29283-verify/, 'verify SessionLog');
  assert.equal((html.match(/session-raw-run29283-developer-system/g) || []).length, 1, 'SessionLog 去重');
  // ③ 关联 DocumentDiff（排除自身、去重）
  assert.match(html, /DocumentDiff\/global\/inneragent-approval-run29283/, '关联产物 chip');
  assert.equal((html.match(/data-go="doc\/DocumentDiff\/global\/inneragent-approval-run29283"/g) || []).length, 1, '关联产物 chip 去重');
  assert.ok(!html.includes('acceptance-builtin-devops-core-run29283'), '非 DocumentDiff 不上关联产物清单');
  // ④ 议题
  assert.match(html, /issues\/core_system_workservice\/358/, '议题跳转');
  // 发散按钮
  assert.match(html, /data-ra-diverge/, '发散入口按钮');
  assert.match(html, /以此报告为上下文发起新会话/);
});

test('#358 ⑤ 发散注入正文 = 报告上下文包 + 标签 + 回链', () => {
  const m = parseReportArchive(REPORT_YAML, { scope: 'global', name: 'inneragent-report-archive-run29283' });
  const docs = dedupArtifacts(TRACE.artifacts.filter((a) => a.kind === 'DocumentDiff'), m.name);
  const text = divergenceContextTextOf(m, { relatedDocs: docs });
  assert.match(text, /core\/trigger-doc: inneragent-report-archive-run29283/);
  assert.match(text, /core\/trigger-run: 29283/);
  assert.match(text, /run 锚: wf\/builtin-devops-core\/r\/29283/);
  assert.match(text, /回链原报告: #\/doc\/DocumentDiff\/global\/inneragent-report-archive-run29283/);
  assert.match(text, /归档报告正文：/);
  assert.match(text, /只读人读卡/);
  assert.match(text, /关联产物清单（去重）：/);
  assert.match(text, /inneragent-approval-run29283/);
});

test('#358 ⑥ relation 回链读侧只认 target 绑定回原报告的会话', () => {
  const sessions = [
    { sessionId: 'session-new-1', title: '发散一', target: { kind: 'DocumentDiff', name: 'inneragent-report-archive-run29283' }, updatedAt: 100 },
    { sessionId: 'session-other', title: '无关', target: { kind: 'DocumentDiff', name: 'inneragent-doc-apply-run29283' }, updatedAt: 999 },
    { sessionId: 'session-no-target', title: '无绑定' },
  ];
  const got = divergedSessionsOf(sessions, 'inneragent-report-archive-run29283');
  assert.deepEqual(got.map((s) => s.id), ['session-new-1'], '只保留回链本报告的会话');
});
