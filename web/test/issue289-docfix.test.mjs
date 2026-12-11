/* issue289-docfix.test.mjs —— issue #289 文档页「AI 修文档」通道 + 新会话 405 词形：
 * ① coreFaces 补 docFix 兜底（宿主缺席时通道在——不再「__CC.chatFaces.docFix 缺席」恒灰）；
 * ② docFix 通路：create→send→transcript 轮询取助手全文（fetch 桩）；403/405=显式错误词形；
 * ③ docFixPromptOf / docFixTextOf 纯函数词形；
 * ④ sessionCreateErrorWordOf：405=只读禁写词形（不再裸「新会话创建失败（405）」）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  coreFaces, docFixPromptOf, docFixTextOf, docFixDeniedError,
} from '../src/core/core-faces.js';
import { sessionCreateErrorWordOf } from '../src/screens/home.js';

test('docFixPromptOf：意图+对象锚+正文基线（只要求回全文）', () => {
  const p = docFixPromptOf('补充 X 节', { kind: 'VerifyReport', scope: 'global', name: 'v1', base: 'ABC' });
  assert.match(p, /VerifyReport\/global\/v1/);
  assert.match(p, /补充 X 节/);
  assert.match(p, /ABC/);
  assert.match(p, /纯聊天/);
  assert.match(p, /只输出修订后的全文/);
});

test('docFixTextOf：取末条助手文本；不认识的词形=空串', () => {
  const data = { events: [
    { source: { kind: 'user' }, content: [{ type: 'text', text: '帮我修文档' }] },
    { source: { kind: 'assistant' }, content: [{ type: 'text', text: '修订全文……' }] },
  ] };
  assert.equal(docFixTextOf(data), '修订全文……');
  assert.equal(docFixTextOf({ events: [{ source: { kind: 'user' }, content: [{ text: 'x' }] }] }), '');
  assert.equal(docFixTextOf(null), '');
  assert.equal(docFixTextOf({}), '');
});

test('coreFaces.docFix：create→send→transcript 全链取回建议（fetch 桩）', async () => {
  const orig = globalThis.fetch;
  const calls = [];
  globalThis.fetch = async (path, opts = {}) => {
    calls.push(path + ' ' + (opts.method || 'GET'));
    if (path === '/v1/chat/sessions' && opts.method === 'POST') {
      return { status: 200, json: async () => ({ ok: true, sessionId: 's1' }) };
    }
    if (path === '/v1/chat/sessions/s1/document-suggestions') {
      return { status: 200, json: async () => ({ ok: true }) };
    }
    if (path === '/v1/chat/sessions/s1') {
      return { status: 200, json: async () => ({ events: [
        { seq: 1, type: 'user/message', data: { content: [{ type: 'text', text: 'q' }] } },
        { seq: 2, type: 'assistant/message', data: { content: [
          { type: 'reasoning', text: '内部推理不进入草稿' },
          { type: 'text', text: '建议全文' },
        ] } },
      ] }) };
    }
    return { status: 404, json: async () => ({}) };
  };
  try {
    const text = await coreFaces().docFix('修 X', { kind: 'Doc', name: 'd', base: 'b' });
    assert.equal(text, '建议全文');
    assert.ok(calls.some((c) => c === '/v1/chat/sessions POST'), 'create 在链上');
    assert.ok(calls.some((c) => c.startsWith('/v1/chat/sessions/s1/document-suggestions')), 'send 在链上');
  } finally {
    globalThis.fetch = orig;
  }
});

test('coreFaces.docFix：create 403/405 = 显式原因词形（只读会话，不装可用）', async () => {
  const orig = globalThis.fetch;
  globalThis.fetch = async () => ({ status: 405, json: async () => ({}) });
  try {
    await assert.rejects(() => coreFaces().docFix('x', {}), /405.*只读|写面关断/);
  } finally {
    globalThis.fetch = orig;
  }
  globalThis.fetch = async () => ({ status: 403, json: async () => ({}) });
  try {
    await assert.rejects(() => coreFaces().docFix('x', {}), /403.*只读会话无写权/);
  } finally {
    globalThis.fetch = orig;
  }
  assert.match(docFixDeniedError(405).message, /405/);
});

test('sessionCreateErrorWordOf：405=只读禁写词形；其它状态=空（沿用裸词形）', () => {
  assert.match(sessionCreateErrorWordOf(405), /405.*只读会话禁写/);
  assert.match(sessionCreateErrorWordOf(403), /403.*写面被拒/);
  assert.match(sessionCreateErrorWordOf(401), /401.*需要登录/);
  assert.equal(sessionCreateErrorWordOf(500), '');
  assert.equal(sessionCreateErrorWordOf(0), '');
});
