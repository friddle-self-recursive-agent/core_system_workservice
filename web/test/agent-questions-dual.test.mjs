/* agent-questions-dual.test.mjs —— 人机协同·智能体提问双来源合并与统一作答面（2026-12-17）。
 * ① connectorRowsOf：cored /v1/agent-questions 载荷 → 行形态（settled 剔除、锚保留）；
 * ② mergeQuestionRows：callId 去重、session 行优先；
 * ③ submitCoreAnswer / submitQuestionAnswer（connector 行）→ POST /v1/agent-questions/{callId}/answer；
 * ④ questionDetailHtml：connector 行亮「打开终端续行」入口（openBrowser+terminalRoute 在场）。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { setLocale } from '../src/core/i18n.js';
import {
  connectorRowsOf, mergeQuestionRows, submitQuestionAnswer, questionDetailHtml,
  questionState, invalidateQuestions, loadPendingQuestions, replaceConnectorQuestions, agentQuestionsPanelHtml,
} from '../src/screens/agent-questions.js';

setLocale('zh');

const pendingPayload = {
  items: [
    { callId: 'call-c1', source: 'connector', agent: 'Agent/global/codex', connector: 'connectops-agent-codex',
      resumeKey: 'abc', run: 42, workflow: 'review', node: 'judge', openBrowser: true,
      terminalRoute: 'agent-terminal=42/xxx', askAt: 1700000000000,
      questions: [{ id: 'q1', question: '部署到哪个环境？', options: [{ label: 'staging' }] }] },
    { callId: 'call-c2', questions: [{ id: 'q1', question: 'x' }], answers: [{ id: 'q1', selected: ['y'] }], settled: true },
  ],
};

test('connectorRowsOf：settled 剔除，pending 行锚齐全', () => {
  const rows = connectorRowsOf(pendingPayload);
  assert.equal(rows.length, 1);
  const row = rows[0];
  assert.equal(row.callId, 'call-c1');
  assert.equal(row.source, 'connector');
  assert.equal(row.key, 'cq|call-c1');
  assert.equal(row.openBrowser, true);
  assert.equal(row.terminalRoute, 'agent-terminal=42/xxx');
  assert.equal(row.questions.length, 1);
  assert.equal(connectorRowsOf({ items: [] }).length, 0);
  assert.equal(connectorRowsOf(null).length, 0);
});

test('mergeQuestionRows：session 行优先，connector 去重', () => {
  const sessionRow = { callId: 'call-c1', sessionId: 'sc-1', source: 'session' };
  const connectorRow = { callId: 'call-c1', source: 'connector' };
  const extra = { callId: 'call-other', source: 'connector' };
  const merged = mergeQuestionRows([sessionRow], [connectorRow, extra]);
  assert.equal(merged.length, 2);
  assert.equal(merged[0], sessionRow);
  assert.equal(merged[1], extra);
});

test('connector 行作答走 POST /v1/agent-questions/{callId}/answer', async () => {
  const orig = globalThis.fetch;
  const calls = [];
  globalThis.fetch = async (path, opts = {}) => {
    calls.push(path + ' ' + (opts.method || 'GET') + ' ' + String(opts.body || ''));
    if (path === '/v1/agent-questions/call-c1/answer') {
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, resumed: true, answerText: '回答：staging' }) };
    }
    throw new Error('unexpected fetch ' + path);
  };
  try {
    const row = { callId: 'call-c1', source: 'connector', sessionId: '', questions: [{ id: 'q1', question: 'x' }] };
    const res = await submitQuestionAnswer(null, row, [{ id: 'q1', selected: ['staging'] }]);
    assert.equal(res.ok, true);
    assert.equal(res.resumed, true);
    assert.equal(calls.length, 1);
    assert.match(calls[0], /\/v1\/agent-questions\/call-c1\/answer POST/);
    assert.match(calls[0], /"answers":\[\{"id":"q1","selected":\["staging"\]\}\]/);
    // resumed=false → 诚实续行缺口形态。
    globalThis.fetch = async (path) => {
      if (path === '/v1/agent-questions/call-c1/answer') {
        return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, resumed: false, answerText: 't', resumeError: 'worker 未等到' }) };
      }
      throw new Error('unexpected fetch ' + path);
    };
    const res2 = await submitQuestionAnswer(null, row, [{ id: 'q1', selected: ['staging'] }]);
    assert.equal(res2.ok, true);
    assert.equal(res2.resumed, false);
  } finally {
    globalThis.fetch = orig;
  }
});

test('connector 行详情亮「打开终端续行」入口（openBrowser+terminalRoute）', () => {
  const row = connectorRowsOf(pendingPayload)[0];
  const html = questionDetailHtml(row);
  assert.match(html, /打开终端续行/);
  assert.match(html, /agent-terminal=42\/xxx/);
  assert.match(html, /connectops-agent-codex/);
  // 无 openBrowser/terminalRoute=不渲染死入口。
  const plain = questionDetailHtml({ ...row, openBrowser: false, terminalRoute: '' });
  assert.doesNotMatch(plain, /打开终端续行/);
});

test('无会话的恢复询问可在重绘后作答，刷新时移除已决行', async t=>{
  invalidateQuestions();
  t.after(invalidateQuestions);
  const rows=connectorRowsOf({items:[{callId:'recover-42',run:42,source:'lifecycle',
    workflow:'release',node:'ship',questions:[{id:'recovery',question:'如何恢复？',options:[{label:'重新派发'}]}]}]});
  const host={sessions:async()=>[],transcript:async()=>[]};
  await loadPendingQuestions(host,{force:true});
  replaceConnectorQuestions({ok:true,rows});
  assert.match(agentQuestionsPanelHtml(questionState()),/重新派发/);
  await loadPendingQuestions(host,{force:true});
  assert.equal(questionState().rows.length,1);
  assert.equal(questionState().rows[0].questionSource,'lifecycle');
  await loadPendingQuestions({...host,sessions:async()=>{throw new Error('offline');}},{force:true});
  assert.match(agentQuestionsPanelHtml(questionState()),/提交回答/);
  replaceConnectorQuestions({ok:true,rows:[]});
  assert.equal(questionState().rows.length,0);
  await loadPendingQuestions(host,{force:true});
  replaceConnectorQuestions({ok:false,reason:'offline'});
  assert.match(agentQuestionsPanelHtml(questionState()),/工作流询问读取失败/);
});

test('回答只移除当前询问，短暂故障保留余项，空快照与权限失效清除列表', async t => {
  const { bindQuestionActions, loadConnectorQuestions } = await import('../src/screens/agent-questions.js');
  const oldFetch = globalThis.fetch;
  invalidateQuestions();
  t.after(() => { globalThis.fetch = oldFetch; invalidateQuestions(); });
  const rows = connectorRowsOf({items:Array.from({length:8}, (_,i)=>({...pendingPayload.items[0],callId:'q-'+i}))});
  replaceConnectorQuestions({ok:true,rows});
  let click;
  const button = {getAttribute:()=>rows[2].key, addEventListener:(_,f)=>{click=f;}};
  const root = {querySelectorAll:s=>s==='[data-aq-send]'?[button]:s.endsWith(':checked')?[{dataset:{aqQ:'q1'},value:'staging'}]:[]};
  const respond = (status, value)=>{globalThis.fetch=async()=>({status,ok:status===200,text:async()=>value});};
  respond(200,'{"ok":true}');
  bindQuestionActions({},root,questionState(),null,()=>{});
  await click();
  const remaining = rows.filter((_,i)=>i!==2);
  assert.deepEqual(questionState().rows,remaining);
  for (const [status,body] of [[503,'{}'],[200,'<html>'],[200,'{}']]) {
    respond(status,body);
    replaceConnectorQuestions(await loadConnectorQuestions());
    assert.deepEqual(questionState().rows,remaining);
    assert.match(agentQuestionsPanelHtml(questionState()),/工作流询问读取失败/);
  }
  respond(200,'{"items":[]}');
  replaceConnectorQuestions(await loadConnectorQuestions());
  assert.equal(questionState().rows.length,0);
  replaceConnectorQuestions({ok:true,rows});
  respond(403,'{}');
  replaceConnectorQuestions(await loadConnectorQuestions());
  assert.equal(questionState().rows.length,0);
});

test('工作流摘要保留原始询问和选项，并按纯文本展示', () => {
  const [row]=connectorRowsOf({items:[{callId:'abc',run:1,contextSummary:'<b>执行失败</b>',questions:[
    {id:'recovery',question:'是否继续？',detail:'原始证据',options:[{label:'停止'}]}]}]});
  const html=questionDetailHtml(row);
  assert.match(html,/&lt;b&gt;执行失败/);
  assert.match(html,/查看原始说明/);
  assert.match(html,/原始证据/);
  assert.match(html,/是否继续/);
  assert.match(html,/value="停止"/);
});
