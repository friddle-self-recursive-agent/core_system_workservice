
/* agent-questions.test.mjs —— 询问等待面（#210）+ 2026-12-03 用户令：
 * 「agent 问的要能点到 session 详情；其中问的一定要是给人看的」。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { humanQuestionOf } from '../src/screens/agent-questions.js';

test('问句人话化：机器格式换成人话壳，人话原样保留', () => {
  assert.equal(humanQuestionOf('要我把这份规则也同步到 devops 那边吗？'), '要我把这份规则也同步到 devops 那边吗？');
  assert.match(humanQuestionOf('{"tool":"bash","args":{"cmd":"ls"}}'), /看会话/);
  assert.match(humanQuestionOf('pending_input for call_id abc'), /看会话/);
  assert.match(humanQuestionOf(''), /没有文字/);
});

test('询问卡片与列表都带 session 深链', () => {
  const src = readFileSync(new URL('../src/screens/agent-questions.js', import.meta.url), 'utf8');
  assert.ok(src.includes("'session/' + encodeURIComponent(String(row.sessionId))"), '详情/列表必须能点到 session 详情');
});
