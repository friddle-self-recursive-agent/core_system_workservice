/* issue353-product-trace.test.mjs —— #353 产物面可复盘机械锚（判据：仅凭产物能还原流程）：
 * ① P0 快照响应面：responseAbsent 显式因由词形 + finishReason + usage token 三元组在
 *    Prompt tab 渲染（normalize 归一三字段）；
 * ② P1 节点终态判词：wfNodeVerdictsHtml 按 node.key/name 匹配出判词卡（word 徽标+因由
 *    mono 全文）；缺席=空串不装卡；
 * ③ P1 briefing 输入面侧车：wfNodeBriefingRef 命中 run<N>-<node>-briefing 词形且不冒充
 *    会话实录锚（wfNodeRawSessionRef 剔除 briefing 词形）；抽屉带「输入面」层；
 * ④ P2 验收证据结构化：runVerifyEvidenceHtml 逐条 ✓/△/✗ 行 + pass/warn/fail 计数徽标；
 *    无 verify 投影=空串。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  normalizeLLMSnapshots, llmPanelHtml,
} from '../src/screens/llmpanel.js';
import { runVerifyEvidenceHtml } from '../src/screens/run-trace.js';
import {
  wfNodeVerdictsHtml, wfNodeRawSessionRef, wfNodeBriefingRef,
} from '../src/screens/workflow-parts.js';

const NODE = { key: 'develop', name: 'develop', phase: 'Executing', unit: 'service' };

test('#353 P0 响应面：responseAbsent/finishReason/usage 归一并在 Prompt tab 渲染', () => {
  const rows = normalizeLLMSnapshots([{
    node: 'batch-judge', kind: 'judge', at: '2026-12-08T08:00:00Z',
    prompt: 'p', promptHash: 'h1',
    responseAbsent: '调用失败——网关瞬态 502/code=0 空 reply 重试 3 次仍不可用（status=0 传输/重试尽）',
    finishReason: 'stop',
    usage: { promptTokens: 1200, completionTokens: 340, totalTokens: 1540, source: 'openai-usage' },
  }]);
  assert.equal(rows[0].responseAbsent.includes('网关瞬态'), true, '缺席因由归一在场');
  assert.equal(rows[0].finishReason, 'stop', '结束因由归一在场');
  assert.equal(rows[0].usage.totalTokens, 1540, 'usage 归一在场');
  const html = llmPanelHtml(rows);
  assert.match(html, /响应缺席/, '缺席徽标在场');
  assert.match(html, /网关瞬态/, '失败因由全文在场');
  assert.match(html, /finish_reason/, '结束因由标注在场');
  assert.match(html, /1,540/, 'token 用量千分位在场');
});

test('#353 P1 节点判词：word 徽标+因由全文随节点卡；缺席=空串', () => {
  const run = { nodeVerdicts: [
    { node: 'develop', phase: 'Executing', word: 'service-failed',
      note: 'service 无可读 issue 原文（core_system_workservice#353 三路全空）', at: '2026-12-08T09:00:00Z' },
  ] };
  const html = wfNodeVerdictsHtml(run, NODE);
  assert.match(html, /节点判词/, '标题在场');
  assert.match(html, /service-failed/, '判别词在场');
  assert.match(html, /三路全空/, '因由全文在场');
  assert.match(html, /data-rn-verdicts/, '机读锚在场');
  assert.equal(wfNodeVerdictsHtml({ nodeVerdicts: [] }, NODE), '', '无判词=空串不装卡');
  assert.equal(wfNodeVerdictsHtml(run, { key: 'verify', name: 'verify' }), '', '他节点判词不串卡');
});

test('#353 P1 briefing 侧车：briefing 词形独立成面、不冒充会话实录', () => {
  const run = { rawSessions: [
    { node: 'develop', docKind: 'SessionLog', docScope: 'global', docName: 'run123-develop-briefing', bytes: 2048 },
    { node: 'develop', docKind: 'SessionLog', docScope: 'global', docName: 'session-raw-run123-develop' },
  ] };
  const brief = wfNodeBriefingRef(run, NODE);
  assert.ok(brief, 'briefing 锚命中');
  assert.match(brief.docName, /-briefing$/, '词形收口');
  const raw = wfNodeRawSessionRef(run, NODE);
  assert.ok(raw, '会话实录锚仍命中');
  assert.equal(/-briefing$/.test(raw.docName), false, '实录锚不再吞 briefing 词形');
  assert.equal(wfNodeBriefingRef({ rawSessions: [] }, NODE), null, '缺席=null');
});

test('#353 P2 验收证据：逐条 ✓/△/✗ + 计数徽标；无 verify=空串', () => {
  const run = { verify: {
    ok: true, auditId: 'a-123', passChecks: 2, unbound: 0,
    note: 'audit ok（auditId=a-123，2 条 checker pass 证据在案）',
    findings: [
      { rule: 'gofmt', severity: 'pass', message: 'checker 通过（mode=code，零 findings）' },
      { rule: 'lint-style', severity: 'pass', message: 'checker 通过（mode=code，零 findings）' },
      { rule: 'r-pub-1', severity: 'warn', file: 'a.go', line: 3, message: '声明漂移' },
    ],
  } };
  const html = runVerifyEvidenceHtml(run);
  assert.match(html, /验收证据/, '标题在场');
  assert.match(html, /<b class="mono">gofmt<\/b>/, 'pass 行在场');
  assert.match(html, /<b class="mono">r-pub-1<\/b>/, 'warn 行在场');
  assert.match(html, /2 pass/, 'pass 计数在场');
  assert.match(html, /a-123/, 'auditId 锚在场');
  assert.equal(runVerifyEvidenceHtml({}), '', '无 verify 投影=空串');
  const failHtml = runVerifyEvidenceHtml({ verify: { ok: false, findings: [
    { rule: 'r-eng-2', severity: 'error', file: 'b.go', line: 9, message: '硬编码' },
  ] } });
  assert.match(failHtml, /<b class="mono">r-eng-2<\/b>/, 'error 行在场');
  assert.match(failHtml, /验收未通过/, '红词形在场');
});
