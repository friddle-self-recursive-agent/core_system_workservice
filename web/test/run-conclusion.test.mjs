import assert from 'node:assert/strict';
import { test } from 'node:test';
import { runChatLink } from '../src/screens/run-identity.js';
import { runAcceptanceIndexHtml } from '../src/screens/run-acceptance-index.js';
import { runConclusion } from '../src/screens/run-conclusion.js';
import { runSummaryHtml } from '../src/screens/workflow-run-detail.js';
import { wfRunRowHtml } from '../src/screens/workflow-runs-ui.js';
import { consoleDom } from './helpers/console-dom.mjs';

const origin = 'Session/cored/sc-test-origin';
const final = {
  totals: { note: 'Counted separately by method.' },
  contextFeedback: { handoff: 'Found 8 records.' },
  evidenceGaps: ['Check the fallback.', '<img src=x>'],
};
const answer = '\x60\x60\x60json\n' + JSON.stringify(final) + '\n\x60\x60\x60\n[decision:advance]';
const run = {run: 11, workflow: 'test', status:'converged', involved:origin, sessionId:'worker-session',
  llmSnapshots: [{ node: 'analyze', kind: 'connector-agent', user: 'private input', agentReply: answer }] };
const trace = { artifacts: [
  { node:'read', kind:'NodeResult', role:'result', summary:'{"verified":true}' },
  { node:'analyze', kind:'AgentReport', summary: answer.slice(0, 35) },
] };

test('the complete answer is summarized above intermediate checks without promoting them to acceptance', t => {
  const {app} = consoleDom(t);
  app.innerHTML = runAcceptanceIndexHtml(run, trace);
  const lead = app.querySelector('[data-run-conclusion]');
  assert.equal(lead.querySelector('.run-conclusion-lead').textContent, final.contextFeedback.handoff);
  assert.match(lead.textContent, /Counted separately/);
  assert.equal(lead.querySelectorAll('li').length, 2);
  assert.equal(lead.querySelector('img'),null);
  assert.equal(lead.querySelector('pre').textContent,answer);
  assert.doesNotMatch(app.textContent,/private input|验收通过/);
  assert.match(app.textContent,/节点校验通过/);
  app.innerHTML = runSummaryHtml(run,trace,new Map());
  assert.match(app.querySelector('.run-summary-result').textContent,/Found 8/);
  assert.doesNotMatch(app.textContent,/验收通过/);
});

test('source chat is reachable from the list and run, while worker IDs and ambiguous anchors are ignored', () => {
  for (const html of [wfRunRowHtml(run), runSummaryHtml(run,trace,new Map()), runChatLink({}, {trigger:{involved:origin}})]) {
    assert.match(html,/href="#\/session\/sc-test-origin"/);
    assert.doesNotMatch(html,/session\/worker-session/);
  }
  for (const involved of ['', 'Session/cored/../../other',origin+'?next=x','Document/cored/sc-test',origin+',Session/cored/sc-2']) {
    assert.equal(runChatLink({...run,involved}),'');
  }
  assert.equal(runChatLink(run, {trigger:{involved:origin+'2'}}),'');
});

test('new failures, blocked results and cancellations override optimistic summaries', () => {
  assert.equal(runConclusion({...run,verify:{ok:false,note:'failed verification'}},trace).summary,'failed verification');
  assert.equal(runConclusion({...run,status:'failed',failureReason:'timed out'},trace).summary,'timed out');
  const failure = { ...run, llmSnapshots: [{node:'analyze', agentReply:'{"result":{"status":"blocked","reason":"missing input"}}'}] };
  assert.equal(runConclusion(failure,trace).summary,'missing input');
  assert.equal(runConclusion({...run,status:'canceled'},trace).summary,'运行已取消');
  assert.equal(runConclusion({...run,status:'running'},trace),null);
});

test('truncation and empty final attempts cannot silently reuse old results', () => {
  const snapshot = {node:'analyze',kind:'connector-agent',responseAbsent:'timeout'};
  const retry = {...run,llmSnapshots:[...run.llmSnapshots,snapshot]};
  assert.doesNotMatch(runAcceptanceIndexHtml(retry,trace),/Found 8/);
  assert.match(runAcceptanceIndexHtml({...run,llmSnapshots:[]},trace),/结果不完整/);
  assert.equal(runConclusion({...run,llmSnapshots:[{node:'analyze',kind:'connector-agent',response:'A short reply.'}]},trace).summary,'A short reply.');
});

test('a complete fenced report followed by commentary retains its reason and evidence gaps', () => {
  const report = {result:{status:'blocked',reason:'No matching evidence',gaps:{source:'Missing commit'}}};
  const agentReply = '\x60\x60\x60json\n'+JSON.stringify(report)+'\n\x60\x60\x60\nAdditional notes\n[decision:blocked]';
  const result = runConclusion({...run,status:'failed',llmSnapshots:[{node:'analyze',agentReply}]},trace);
  assert.equal(result.summary,'No matching evidence');
  assert.deepEqual(result.gaps,['Missing commit']);
  assert.equal(result.partial,false);
});
