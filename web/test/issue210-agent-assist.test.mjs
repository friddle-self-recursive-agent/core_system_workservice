/* issue210-agent-assist.test.mjs —— #210 审批页→「Agent 辅助」：询问等待 + Workflow 审批双 tab。
 * ①dsh 转录折叠：open/pending/答案/迟答回执四态；②双 tab + 计数徽标 + 独立面板；
 * ③询问数据来自宿主会话投影（pendingInput=question 闸），答案批=销账；
 * ④作答载荷=一题一项，空答拒绝；⑤导航/页名改「Agent 辅助」。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  questionsOfToolCall, questionResultOf, questionReplyCallId,
  pendingQuestionsFromTranscript, questionCount, pendingInputHasQuestion, answerPayloadOf, submitQuestionAnswer,
  invalidateQuestions, loadPendingQuestions,
} from '../src/screens/agent-questions.js';
import { render as approvalsRender } from '../src/screens/approvals.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const NOW = Date.parse('2026-12-01T12:00:00Z');
const call = (callId = 'call-1') => ({
  type: 'tool/call', time: NOW,
  data: { callId, name: 'ask_user_question', arguments: JSON.stringify({ questions: [
    { id: 'q1', question: '用哪个分支？', header: '确认', options: [{ label: 'main' }, { label: 'feat' }] },
    { id: 'q2', question: '还要补测试吗？', multi_select: true, options: [{ label: '要' }, { label: '不要' }] },
  ] }) },
});
const pendingResult = (callId = 'call-1') => ({
  type: 'tool/result', time: NOW + 10,
  data: { callId, content: [{ type: 'text', text: JSON.stringify({ pending: true, callId }) }] },
});
const answerResult = (callId = 'call-1') => ({
  type: 'tool/result', time: NOW + 10,
  data: { callId, content: [{ type: 'text', text: JSON.stringify({ answers: [{ id: 'q1', selected: ['main'] }] }) }] },
});

function draft(name) {
  return { kind: 'Workflow', scope: 'global', name, fieldManager: 'agent:editor', summary: '调整开关', content: 'enabled: true\n', ts: new Date(NOW).toISOString() };
}
function storeOf() {
  return { drafts: () => [draft('gh-issue-trigger')], runs: () => [], proposals: () => [], events: () => [], inbox: () => null };
}
function ctxOf() {
  return {
    store: storeOf(), params: {}, go() {},
    api: {
      draft: async () => ({ ok: true, data: { content: 'enabled: true\n' } }),
      object: async () => ({ ok: false, status: 404 }),
      approvals: async () => ({ ok: true, data: { approvals: [] } }),
    },
  };
}
function fakeEl() {
  return {
    innerHTML: '', isConnected: true,
    querySelector: () => null, querySelectorAll: () => [],
    addEventListener() {}, getAttribute: () => null,
  };
}
function withDom(fn) {
  const prev = { document: globalThis.document, CSS: globalThis.CSS, location: globalThis.location, window: globalThis.window };
  const boxes = new Map();
  globalThis.document = {
    querySelector(sel) {
      if (!boxes.has(sel)) boxes.set(sel, { innerHTML: '', isConnected: true, remove() { this.isConnected = false; } });
      return boxes.get(sel);
    },
    querySelectorAll() { return []; },
  };
  globalThis.CSS = { escape: (s) => String(s) };
  globalThis.location = { hash: '#/approvals' };
  const realNow = Date.now;
  Date.now = () => NOW;
  return Promise.resolve()
    .then(fn)
    .finally(() => {
      Date.now = realNow;
      if (prev.document === undefined) delete globalThis.document; else globalThis.document = prev.document;
      if (prev.CSS === undefined) delete globalThis.CSS; else globalThis.CSS = prev.CSS;
      if (prev.location === undefined) delete globalThis.location; else globalThis.location = prev.location;
      if (prev.window === undefined) delete globalThis.window; else globalThis.window = prev.window;
    });
}

test('#210 ①：ask_user_question tool/call 解析（数组/multi_select/缺参=null）', () => {
  const hit = questionsOfToolCall(call());
  assert.equal(hit.callId, 'call-1');
  assert.equal(hit.questions.length, 2);
  assert.equal(hit.questions[0].header, '确认');
  assert.equal(hit.questions[1].multiSelect, true);
  assert.equal(questionsOfToolCall({ data: { name: 'other', arguments: '{}' } }), null);
  assert.equal(questionsOfToolCall({ data: { name: 'ask_user_question', arguments: 'not-json' } }), null);
});

test('#210 ①：pending 留、答案/失败销账、迟答 user/message 销账', () => {
  const active = pendingQuestionsFromTranscript([call(), pendingResult()]);
  assert.equal(active.length, 1);
  assert.equal(active[0].state, 'continued');
  assert.equal(pendingQuestionsFromTranscript([call(), answerResult()]).length, 0);
  assert.deepEqual(questionResultOf(answerResult()), { callId: 'call-1', state: 'settled' });
  assert.deepEqual(questionResultOf({ data: { callId: 'x', error: { code: 'E' } } }), { callId: 'x', state: 'closed' });
  const reply = { type: 'user/message', data: { source: { kind: 'user-question-reply', callId: 'call-1' } } };
  assert.equal(questionReplyCallId(reply), 'call-1');
  assert.equal(pendingQuestionsFromTranscript([call(), reply]).length, 0);
  assert.equal(questionCount([{ questions: [{}, {}] }, { questions: [{}] }]), 3);
});

test('#210 ①：pendingInput 精确闸与答案载荷（一题一项；空答拒绝）', () => {
  assert.equal(pendingInputHasQuestion({ pendingInput: ['question', 'approval'] }), true);
  assert.equal(pendingInputHasQuestion({ pendingInput: ['approval'] }), false);
  assert.equal(pendingInputHasQuestion({}), null);
  const row = { questions: [
    { id: 'q1', question: '选分支' }, { id: 'q2', question: '补测试？' },
  ] };
  const bad = answerPayloadOf(row, { q1: { selected: ['main'] }, q2: { selected: [] } });
  assert.equal(bad.ok, false);
  assert.match(bad.error, /补测试/);
  const good = answerPayloadOf(row, {
    q1: { selected: ['main'], custom: '' }, q2: { selected: [], custom: '要补' },
  });
  assert.deepEqual(good.answers, [
    { id: 'q1', selected: ['main'] },
    { id: 'q2', selected: [], custom: '要补' },
  ]);
});


test('#210 ③：作答优先走宿主 answerQuestion(sessionId,callId,answers)，缺锚拒绝', async () => {
  const prev = globalThis.window;
  let seen = null;
  globalThis.window = { __CC: { chatFaces: { answerQuestion: async (...args) => { seen = args; return { status: 200, data: { ok: true } }; } } } };
  try {
    const row = { sessionId: 'session-1', callId: 'call-1' };
    const answers = [{ id: 'q1', selected: ['main'] }];
    const res = await submitQuestionAnswer(null, row, answers);
    assert.equal(res.ok, true);
    assert.deepEqual(seen, ['session-1', 'call-1', answers]);
    assert.equal((await submitQuestionAnswer(null, { sessionId: '', callId: 'call-1' }, answers)).ok, false);
  } finally {
    if (prev === undefined) delete globalThis.window; else globalThis.window = prev;
  }
});

test('#210 ③（core 兜底）：宿主面缺席时走 coreFaces.answerQuestion → POST /v1/chat/sessions/{id}/answers', async () => {
  const orig = globalThis.fetch;
  const calls = [];
  globalThis.fetch = async (path, opts = {}) => {
    calls.push(path + ' ' + (opts.method || 'GET'));
    if (path === '/v1/chat/sessions/s-9/answers' && opts.method === 'POST') {
      return { status: 200, json: async () => ({ ok: true, callId: 'call-7', seq: 5 }) };
    }
    throw new Error('unexpected fetch ' + path);
  };
  try {
    const { coreFaces } = await import('../src/core/core-faces.js');
    const row = { sessionId: 's-9', callId: 'call-7' };
    const answers = [{ id: 'q1', selected: ['A'] }];
    const viaFaces = await submitQuestionAnswer(coreFaces(), row, answers);
    assert.equal(viaFaces.ok, true);
    assert.deepEqual(calls, ['/v1/chat/sessions/s-9/answers POST']);
  } finally {
    globalThis.fetch = orig;
  }
});

test('#210 ③（旧宿主降级）：无 answerQuestion 时 POST /core-console/chat-answer 兜底', async () => {
  const prev = globalThis.window;
  globalThis.window = {};
  const orig = globalThis.fetch;
  const calls = [];
  globalThis.fetch = async (path, opts = {}) => {
    calls.push(path + ' ' + (opts.method || 'GET'));
    if (path === '/core-console/chat-answer' && opts.method === 'POST') {
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, callId: 'call-7' }) };
    }
    throw new Error('unexpected fetch ' + path);
  };
  try {
    const res = await submitQuestionAnswer(null, { sessionId: 's-9', callId: 'call-7' }, [{ id: 'q1', selected: ['A'] }]);
    assert.equal(res.ok, true, 'legacy /core-console/chat-answer fallback must submit');
    assert.deepEqual(calls, ['/core-console/chat-answer POST']);
  } finally {
    globalThis.fetch = orig;
    if (prev === undefined) delete globalThis.window; else globalThis.window = prev;
  }
});

test('#210 ②：多 tab + 计数徽标 + 两面板独立（默认 0 询问落有待审项的提案域）', async () => {
  await withDom(async () => {
    const el = fakeEl();
    approvalsRender(el, ctxOf());
    const html = el.innerHTML;
    assert.match(html, /<h1>审批事件<\/h1>/);
    assert.match(html, /data-ap-tab="proposal"/);
    assert.match(html, /data-ap-tab="questions"/);
    assert.match(html, /data-ap-tab="permission"/);
    assert.match(html, /data-ap-tab="workflow"/);
    assert.match(html, /data-ap-panel="questions"[^>]*hidden/);
    assert.match(html, /data-ap-panel="proposal"/);
    assert.match(html, /data-ap-panel="permission"/);
    assert.match(html, /data-ap-panel="workflow"/);
    assert.match(html, /智能体提问<\/button>/, '询问读取完成前不显示零值');
    assert.match(html, /data-ap-count[^>]*>.*?<b>1<\/b>/s, '待你处理总量=既有 pendingItems 口径（hidden 同源锚）');
    assert.match(html, /data-ap-tab="proposal"[^>]*aria-selected="true"/, '草稿待审默认落提案 tab');
    assert.match(html, /data-ap-tab="proposal"[^>]*>[\s\S]*?<b>1<\/b>/, '提案 tab 独立计数');
    assert.match(html, /data-ap-tab="permission"[^>]*>[\s\S]*?<b>0<\/b>/, '权限审批 tab 不混入提案计数');
  });
});

test('#210 ②③：询问迟到时保持审批 tab，题面/选项/会话锚展示', async () => {
  await withDom(async () => {
    const events = [call(), pendingResult()];
    globalThis.window = { __CC: { chatFaces: {
      sessions: async () => ({ status: 200, data: { items: [{ sessionId: 'session-1', updatedAt: NOW, running: true }] } }),
      state: async () => ({ status: 200, data: { pendingInput: ['question'] } }),
      transcript: async () => ({ status: 200, data: { events } }),
    } } };
    const el = fakeEl();
    approvalsRender(el, ctxOf());
    await new Promise((r) => setTimeout(r, 30));
    const html = el.innerHTML;
    assert.match(html, /data-ap-tab="proposal"[^>]*aria-selected="true"/, '异步读取询问不能改变审批选择');
    assert.match(html, /data-aq-sel="q\|session-1\|call-1"/);
    assert.match(html, /用哪个分支/);
    assert.match(html, /补测试/);
    assert.match(html, /提交回答/);
    assert.match(html, /去会话/);
  });
});

test('独立控制台只取含提问的会话，已回复问题排除，读取失败不能显示零条', async () => {
  await withDom(async () => {
    globalThis.window = {};
    const previous = globalThis.fetch;
    const paths = [];
    try {
      const result = data => ({ status: 200, json: async () => data });
      globalThis.fetch = async path => {
        paths.push(path);
        return paths.length === 1
          ? result({ items: [{ sessionId: 'example' }] })
          : result({ events: [call('old'), answerResult('old'), call('open')] });
      };
      const pending = await loadPendingQuestions(null, { force: true });
      assert.deepEqual(paths, ['/v1/chat/sessions?limit=40&questionCandidates=1', '/v1/chat/sessions/example']);
      assert.deepEqual(pending.rows.map(r => r.callId), ['open']);
      assert.equal(questionCount(pending.rows), 2);
      globalThis.fetch = async () => result({ items: [] });
      const empty = await loadPendingQuestions(null, { force: true });
      assert.ok(empty.ok && empty.rows.length === 0);
      globalThis.fetch = async () => { throw new Error('offline'); };
      assert.equal((await loadPendingQuestions(null, { force: true })).ok, false);
    } finally {
      globalThis.fetch = previous;
      invalidateQuestions();
    }
  });
});
