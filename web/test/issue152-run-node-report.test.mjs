/* issue152-run-node-report.test.mjs —— #152 run 节点类型化交互报告验收（纯函数 + 源码锚）：
 * 同一纵向节点组件，按 unit 类型给不同报告面：agent=执行报告+运行 session /
 * approval-gate=审批人+判决文档+判定时刻 / nodeExecute(repo-push)=op 执行日志；
 * 映射声明化可插拔，报告数据全部来自既有真实投影，缺席显式空态。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  WF_NODE_REPORT_FACES, wfNodeReportFace, wfNodeReportHtml, wfNodeDrawerHtml,
} from '../src/screens/workflow-parts.js';
import { wfNodeHistoryRows, wfApprovalEventOf } from '../src/screens/workflow-node-report.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const RUN = {
  workflow: 'gh-issue-trigger', run: 412, owner: 'global', phase: 'Executing', status: 'suspended', suspendWhy: 'connectops',
  history: [
    { from: 'Idle', to: 'Analyzing', on: 'advance', at: '2026-12-01T10:00:00Z' },
    { from: 'Analyzing', to: 'Executing', on: 'inner-resume', at: '2026-12-01T10:10:00Z', note: 'batch-judge：3 项 fix，1 项 defer' },
    { from: 'Executing', to: 'Executing', on: 'connectops-run', at: '2026-12-01T10:20:00Z' },
    { from: 'Executing', to: 'Reporting', on: 'connectops-resume', at: '2026-12-01T10:30:00Z', note: 'repo-push 回执成功（pushed，exit 0）' },
  ],
};
const links = { sessionOf: new Map([['batch-judge', 'session-judge-412']]), lastAt: new Map(), hit: new Set() };
const events = [
  { type: 'ApprovalGranted', source: 'agent', run: 412, involved: 'Workflow/global/gh-issue-trigger', ts: '2026-12-01T10:20:30Z' },
  { type: 'ApprovalNeeded', source: 'agent', run: 412, involved: 'Workflow/global/gh-issue-trigger', ts: '2026-12-01T10:00:00Z' },
];

test('#152 映射声明化：unit 优先，agent 先于 judge 词形，approval/nodeExecute 可插拔', () => {
  assert.deepEqual(Object.keys(WF_NODE_REPORT_FACES).sort(), ['agent', 'approval', 'generic', 'nodeExecute']);
  assert.equal(wfNodeReportFace({ name: 'batch-judge', unit: 'agent' }).key, 'agent', 'agent 节点即使带 judge 词形仍=执行报告');
  assert.equal(wfNodeReportFace({ name: 'approval-gate', unit: 'gate' }).key, 'approval');
  assert.equal(wfNodeReportFace({ name: 'gate', phase: 'AwaitingApproval' }).key, 'approval', '相位兜底');
  assert.equal(wfNodeReportFace({ name: 'repo-push', unit: 'connectops' }).key, 'nodeExecute');
  assert.equal(wfNodeReportFace({ name: 'repo-push', unit: 'nodeExecute' }).key, 'nodeExecute', '独立 nodeExecute 单元同面');
  assert.equal(wfNodeReportFace({ name: 'release', unit: '' }).key, 'nodeExecute', 'unit 缺席=name 兜底');
  assert.equal(wfNodeReportFace({ name: 'mystery', unit: 'future-kind' }).key, 'generic', '未知 unit=通用面不抛');
});

test('#152 agent 面：执行报告（回执行留痕）+运行 session 深链；快照缺席=显式不编造小结', () => {
  const node = { key: 'batch-judge', name: 'batch-judge', phase: 'Analyzing', unit: 'agent', op: 'judge-issue' };
  assert.deepEqual(wfNodeHistoryRows(RUN, node).map((h) => h.note), ['batch-judge：3 项 fix，1 项 defer']);
  const html = wfNodeReportHtml(RUN, node, links, [], { events });
  assert.match(html, /data-rn-report="agent"/);
  assert.match(html, /报告 · 执行报告/);
  assert.match(html, /data-go="session\/session-judge-412"/, '运行 session 真锚可点');
  assert.match(html, /data-rn-report-session="batch-judge"/, '报告 session 注水锚（宿主日志路径兜底同源）');
  assert.match(html, /batch-judge：3 项 fix，1 项 defer/, '回执行人话摘要上屏');
  assert.match(html, /本节点未留 LLM 调用快照——只读转录与事件账为准，不编造小结。/);
  const drawer = wfNodeDrawerHtml(RUN, node, links, [], { events });
  assert.match(drawer, /② 只读会话/, 'agent 保留会话层');
  assert.match(drawer, /③ 日志/, 'agent 保留日志层');
});

test('#152 approval 面：审批人（自动/人工）+判决时刻+DocumentDiff 在册锚；不拉会话/日志层', () => {
  const node = { key: 'approval-gate', name: 'approval-gate', phase: 'AwaitingApproval', unit: 'gate' };
  const objects = [{ kind: 'DocumentDiff', scope: 'global', name: 'inneragent-approval-run412', rv: 1 }];
  assert.equal(wfApprovalEventOf(RUN, events).type, 'ApprovalGranted', '新→旧取本 run 最新审批族事件');
  const html = wfNodeReportHtml(RUN, node, links, objects, { events });
  assert.match(html, /data-rn-report="approval"/);
  assert.match(html, /判决：已批准/);
  assert.match(html, /审批人：自动审批（mode=agent）/);
  assert.match(html, /判定时刻 2026-12-01T10:20:30/);
  assert.match(html, /data-go="doc\/DocumentDiff\/global\/inneragent-approval-run412"/, '判决文档在册可点');
  const drawer = wfNodeDrawerHtml(RUN, node, links, objects, { events });
  assert.doesNotMatch(drawer, /② 只读会话/, 'approval 面不铺会话层（类型化裁剪）');
  assert.doesNotMatch(drawer, /③ 日志/, 'approval 面不铺日志层');
  const human = wfNodeReportHtml(RUN, node, links, objects, { events: [{ ...events[0], source: 'human' }] });
  assert.match(human, /审批人：console-operator（人工）/);
  const absent = wfNodeReportHtml(RUN, node, links, [], { events: [] });
  assert.match(absent, /审批记录尚未投影/);
  assert.match(absent, /不在册——未生成或未登记（不表示已有判决）/);
  const autoAbsent = wfNodeReportHtml({ ...RUN, approvalMode: 'agent' }, node, links, [], { events: [] });
  assert.match(autoAbsent, /自动审批（mode=agent）/, '策略投影仍给自动审批身份');
});

test('#152 nodeExecute 面：op 执行日志（history 原文：成功/失败/退出码）；零命中=显式空态；不拉会话层', () => {
  const node = { key: 'repo-push', name: 'repo-push', phase: 'Executing', unit: 'connectops', op: 'repo-push', connector: 'connectops-gh' };
  const html = wfNodeReportHtml(RUN, node, links, [], { events });
  assert.match(html, /data-rn-report="nodeExecute"/);
  assert.match(html, /op 调用：connectops-gh\/repo-push/);
  assert.match(html, /结果：成功/);
  assert.match(html, /data-rn-exec="repo-push"/);
  assert.match(html, /repo-push 回执成功（pushed，exit 0）/, '回执行 Note 原文上屏（输出尾行/退出码同源）');
  const failed = wfNodeReportHtml({ ...RUN, history: [{ from: 'Executing', to: 'Executing', on: 'connectops-error', at: '2026-12-01T10:40:00Z', note: 'push 失败：non-fast-forward' }] }, node, links, [], { events: [] });
  assert.match(failed, /结果：失败/);
  assert.match(failed, /push 失败：non-fast-forward/);
  const empty = wfNodeReportHtml(RUN, { ...node, phase: 'Deploying' }, links, [], { events: [] });
  assert.match(empty, /窗口内无该节点执行日志——未生成\/未登记/);
  const drawer = wfNodeDrawerHtml(RUN, node, links, [], { events });
  assert.doesNotMatch(drawer, /② 只读会话/, 'nodeExecute 面不铺会话层');
  assert.match(drawer, /③ 日志/, '保留完整事件账日志层');
});

test('#152 源码锚：runScreen 注入事件账与 history；拆分件经 workflow-parts re-export；行数红线', () => {
  const src = readFileSync(new URL('../src/screens/workflows.js', import.meta.url), 'utf8');
  assert.match(src, /wfNodeDrawerHtml\(run,[\s\S]*?ctx\.store\.objects\(\),\s*\{ events: ctx\.store\.events\(\) \}/);
  assert.match(src, /data-rn-report-session/, 'runScreen 注水报告 session/宿主日志路径');
  const parts = readFileSync(new URL('../src/screens/workflow-parts.js', import.meta.url), 'utf8');
  assert.match(parts, /from '\.\/workflow-node-report\.js'/, '拆分件经 workflow-parts re-export');
  assert.ok(parts.split('\n').length <= 801, 'R-ENG-7 800 行红线');
  const report = readFileSync(new URL('../src/screens/workflow-node-report.js', import.meta.url), 'utf8');
  assert.match(report, /export const WF_NODE_REPORT_RULES/, '映射规则声明在报告拆分件单点');
  const canvas = readFileSync(new URL('../src/screens/run-canvas.js', import.meta.url), 'utf8');
  assert.match(canvas, /RC_STEP_GAP|纵向/, '同一纵向节点组件（#150 TB 布局）');
  const gate = readFileSync(new URL('../check-deploy-sync.mjs', import.meta.url), 'utf8');
  assert.match(gate, /\{ issue: 152,[^\n]*token: 'data-rn-report'/, '部署同步闸含 #152 可判定标记');
  const sync = readFileSync(new URL('../DEPLOY_SYNC.md', import.meta.url), 'utf8');
  assert.match(sync, /\| #152 run 节点类型化报告/, '同步闸清单有 #152 行');
});
