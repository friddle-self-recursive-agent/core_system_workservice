/* issue450-chat-escalate.test.mjs —— #450 G2 非内容型挂起的 chat 呈现（纯函数直测）：
 * ① escalate 停等 run（suspended ∧ Paused ∧ suspendWhy=escalate）在 chat 下游链锚出
 *   「非内容审批——继续=放行派生」具名行（不再与真审批混排冒充文稿审批）；
 * ② 闸挂起（AwaitingApproval 等）出「内容审批」行——两族分词形；
 * ③ 挂起标签不编造：title 在=任务名优先，缺席=workflow #run；
 * ④ 终态 escalate run 出队；零挂起=零行（零噪声不占高）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { setLocale } from '../src/core/i18n.js';
import { normalizeChainAnchor, chainAnchorHtml, suspendedRunRowsOf, suspendRowsHtml } from '../src/screens/chat-m3-chain.js';

setLocale('zh');

const escRun = (no, wf, extra = {}) => ({
  run: no, workflow: wf, owner: 'global', status: 'suspended', phase: 'Paused',
  suspendWhy: 'escalate', involved: 'Workflow/global/' + wf, ...extra,
});
const gateRun = (no, wf, extra = {}) => ({
  run: no, workflow: wf, owner: 'global', status: 'suspended', phase: 'AwaitingApproval',
  involved: 'Workflow/global/' + wf, ...extra,
});

test('#450 G2 ① escalate 停等 run 出「非内容审批——继续=放行派生」具名行', () => {
  const rows = suspendedRunRowsOf([escRun(29100, 'builtin-devops-core')]);
  assert.equal(rows.escalate.length, 1, 'escalate 停等应入非内容审批族');
  assert.equal(rows.gates.length, 0);
  const html = chainAnchorHtml(normalizeChainAnchor([], [escRun(29100, 'builtin-devops-core')], ''));
  assert.match(html, /非内容审批/);
  assert.match(html, /放行派生/);
  assert.match(html, /data-chat-m3-chain="escalate"/);
});

test('#450 G2 ② 闸挂起出「内容审批」行——与 escalate 分词形不混排', () => {
  const rows = suspendedRunRowsOf([gateRun(7, 'w')]);
  assert.equal(rows.gates.length, 1);
  assert.equal(rows.escalate.length, 0);
  const html = chainAnchorHtml(normalizeChainAnchor([], [gateRun(7, 'w')], ''));
  assert.match(html, /内容审批/);
  assert.match(html, /data-chat-m3-chain="gate"/);
  assert.doesNotMatch(html, /非内容审批/);
});

test('#450 G2 ③ 挂起标签不编造：title 优先，缺席=workflow #run', () => {
  const titled = suspendedRunRowsOf([escRun(29100, 'w', { title: '修复 #30664 限速' })]);
  assert.equal(titled.escalate[0].label, '修复 #30664 限速');
  const plain = suspendedRunRowsOf([escRun(29100, 'builtin-devops-core')]);
  assert.equal(plain.escalate[0].label, 'builtin-devops-core #29100');
});

test('#450 G2 ④ 终态 escalate run 出队；非挂起 run 不入两族', () => {
  const rows = suspendedRunRowsOf([
    escRun(1, 'w', { status: 'converged' }),
    escRun(2, 'w', { status: 'failed' }),
    { run: 3, workflow: 'w', status: 'running', phase: 'Executing' },
  ]);
  assert.equal(rows.escalate.length, 0, '终态出队');
  assert.equal(rows.gates.length, 0, '非挂起不入族');
});

test('#450 G2 ⑤ 零挂起=零行（链锚不因空族加行）；空载荷链锚整卡缺席词形不变', () => {
  const html = chainAnchorHtml(normalizeChainAnchor([], [gateRun(7, 'w'), escRun(8, 'v', { status: 'done' })], ''));
  assert.equal(suspendRowsHtml({ escalate: [], gates: [] }), '');
  const empty = chainAnchorHtml(normalizeChainAnchor([{ type: 'DocApplied' }], [], ''));
  assert.doesNotMatch(empty, /suspend-rows/);
  assert.match(html, /suspend-rows/, '有挂起才出行');
});

test('#450 G2 ⑥ 挂起行动作=审批中心深链（不旁路发布链）', () => {
  const html = suspendRowsHtml(suspendedRunRowsOf([escRun(9, 'w')]));
  assert.match(html, /#\/approvals/);
  assert.match(html, /去审批中心处理/);
});
