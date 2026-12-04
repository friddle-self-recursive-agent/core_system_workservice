/* agent-questions.test.mjs —— 询问等待面（#210）+ 2026-12-03 用户令：
 * 「agent 问的要能点到 session 详情；其中问的一定要是给人看的」。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  humanQuestionOf, sessionLinkOf, questionRowHtml, questionDetailHtml,
} from '../src/screens/agent-questions.js';

test('问句人话化：机器格式换成人话壳，人话原样保留', () => {
  assert.equal(humanQuestionOf('要我把这份规则也同步到 devops 那边吗？'), '要我把这份规则也同步到 devops 那边吗？');
  assert.match(humanQuestionOf('{"tool":"bash","args":{"cmd":"ls"}}'), /看会话/);
  assert.match(humanQuestionOf('pending_input for call_id abc'), /看会话/);
  assert.match(humanQuestionOf(''), /没有文字/);
});

test('session 深链词形：有 id 才编码，空 id=空串（不造 session/ 死链）', () => {
  assert.equal(sessionLinkOf('s1'), 'session/s1');
  assert.equal(sessionLinkOf('a/b'), 'session/a%2Fb');
  assert.equal(sessionLinkOf(''), '');
  assert.equal(sessionLinkOf('   '), '');
  assert.equal(sessionLinkOf(null), '');
  assert.equal(sessionLinkOf(undefined), '');
});

test('询问列表与详情都带 session 深链（同源 sessionLinkOf）', () => {
  const row = {
    key: 'q|s1|c1', sessionId: 's1', callId: 'c1', title: '询问等待',
    state: 'open', running: false, updatedAt: 0,
    questions: [{ id: 'q1', question: '要继续吗？' }],
  };
  const list = questionRowHtml(row, false);
  const detail = questionDetailHtml(row);
  assert.ok(list.includes('data-go="session/s1"'), '列表行必须能点到 session 详情');
  assert.ok(detail.includes('data-go="session/s1"'), '详情必须能点到 session 详情');
  assert.ok(detail.includes('要继续吗？'), '人话问句原样上屏');
});

test('会话 id 缺席：列表/详情降级为纯文本，零死链', () => {
  const row = {
    key: 'q||c1', sessionId: '', callId: 'c1', title: '询问等待',
    state: 'open', questions: [{ id: 'q1', question: '要继续吗？' }],
  };
  const list = questionRowHtml(row, false);
  const detail = questionDetailHtml(row);
  assert.ok(!list.includes('data-go="session/'), '无会话时列表不得造死链');
  assert.ok(!detail.includes('data-go="session/'), '无会话时详情不得造死链');
  assert.match(detail, /会话未知/, '无会话时显式说「会话未知」而不是死链');
});
