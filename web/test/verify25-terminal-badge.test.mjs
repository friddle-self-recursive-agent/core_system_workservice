/* verify25 —— #25 相位链终态词出链复核：
 * Failed 不占相位链节点位；状态词计数只进徽标；线性链与 YAML 分叉图两条路径同口径。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { wfNodeGraphHtml } from '../src/screens/workflows.js';
import { wfGraphHtml, defaultLoopSpec } from '../src/screens/workflow-config.js';

const PHASES = ['log-event', 'agent-judge', 'approval-gate', 'doc-apply', 'developer-system', 'verify', 'deploy-system', 'report-archive'];

test('#25 线性相位链：Failed 不冒充末站，当前/到过不跨词域', () => {
  const wf = { phases: PHASES.concat(['Failed']) };
  const runs = Array.from({ length: 21 }, (_, i) => ({
    status: 'failed', phase: 'Failed',
    history: [{ to: 'log-event' }, ...(i < 19 ? [{ to: 'agent-judge' }] : [])],
  }));
  const html = wfNodeGraphHtml(wf, runs);
  assert.doesNotMatch(html, /data-wf-node="Failed"|pg-name">Failed/, '终态词不占链上节点');
  assert.match(html, /data-wf-node="report-archive"/, '链末站=真实相位');
  assert.match(html, /wf-terminal-badge[\s\S]*failed ×21/, '状态词计数并入独立徽标');
  assert.doesNotMatch(html, /当前 21/, '终态计数不冒充相位当前数');
  assert.match(html, /到过 19/, '相位到过数仍只按相位 history 统计');
});

test('#25 状态字段兼容 state=failed 也并入徽标，不另造相位', () => {
  const wf = { phases: PHASES };
  const runs = [{ state: 'failed', phase: 'Failed', history: [] }];
  const html = wfNodeGraphHtml(wf, runs);
  assert.match(html, /failed ×1/, 'state=failed 仍是终态徽标');
  assert.doesNotMatch(html, /data-wf-node="Failed"/);
});

test('#25 YAML 分叉图路径：转出 Failed 的边不生成链上/侧轨节点，徽标仍在', () => {
  const cfg = defaultLoopSpec('core-system-developer-loop', {});
  const rawYaml = [
    'spec:',
    '  phases: [' + PHASES.concat(['Failed']).join(', ') + ']',
    '  transitions:',
    ...cfg.transitions.map((t) => '    - {from: ' + t.from + ', on: ' + t.on + ', to: ' + t.to + '}'),
  ].join('\n');
  const wf = { phases: PHASES.concat(['Failed']), rawYaml };
  const html = wfNodeGraphHtml(wf, [{ status: 'failed', phase: 'Failed' }]);
  assert.match(html, /wf-graph/, '分叉图路径确实被走到');
  assert.doesNotMatch(html, /data-graph-node="Failed"|wf-graph-side[^>]*>[\s\S]{0,300}Failed/, '终态不出链上/侧轨节点');
  assert.match(html, /wf-terminal-badge[\s\S]*failed ×1/);

  const graph = wfGraphHtml(PHASES.concat(['Failed']), cfg.transitions);
  assert.doesNotMatch(graph, /data-graph-node="Failed"/, '图函数本身也不画 Failed');
  assert.doesNotMatch(graph, /ApprovalRejected/, '终态边不进图');
});

test('#25 零终态 run 不出空徽标；正常相位统计不受影响', () => {
  const wf = { phases: PHASES };
  const html = wfNodeGraphHtml(wf, [{ status: 'running', phase: 'verify', history: [{ to: 'log-event' }] }]);
  assert.doesNotMatch(html, /wf-terminal-badge/, '零失败不出 failed ×0 空徽标');
  assert.match(html, /当前 1/, '真实相位当前数仍在');
  assert.match(html, /到过 1/, '真实相位到过数仍在');
});
