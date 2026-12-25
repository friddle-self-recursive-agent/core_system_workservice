import test from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';
import { nodeHtml } from '../src/screens/chat-views.js';
import { renderHeadlessTranscript } from '../src/screens/headless_chat.js';
import { parseSessionTurns, sessionLogTurnsHtml } from '../src/screens/session-transcript.js';
import { receiptData, renderAssistant } from '../src/screens/workflow-receipt.js';

const chat = text => nodeHtml({ kind: 'assistant', text });
const log = (transcript, options) => sessionLogTurnsHtml(parseSessionTurns({ transcript }), {}, options);

test('a trailing decision stays outside the copyable JSON in live and archived replies', t => {
  const { app } = consoleDom(t);
  const data = {
    verdict: 'blocked', summary: 'Check <img src=x> "[decision:done]" and } ] https://example.org/' + 'x'.repeat(700),
    filesTouched: ['a.md', 'b.md'], lessons: ['check inputs'], contextFeedback: { citations: [], handoff: 'next' },
  };
  const text = JSON.stringify(data, null, 2) + '\n\n[decision:blocked]';
  const events = [{ seq: 1, type: 'assistant/message', data: { content: [{ type: 'text', text }] } }];
  for (const html of [log(text), log(text, { renderAssistant }), chat(text), renderHeadlessTranscript(events).html]) {
    app.innerHTML = html;
    const details = app.querySelector('details.run-assistant-output');
    assert.equal(details.open, false);
    assert.match(details.querySelector('summary').textContent, /5 项.*\[decision:blocked\].*Check/);
    assert.ok(details.querySelector('summary').textContent.length < 200);
    assert.equal(details.querySelector('.md-code-lang').textContent, 'JSON');
    assert.deepEqual(JSON.parse(details.querySelector('pre code').textContent), data);
    assert.equal(app.querySelectorAll('img, a').length, 0);
    assert.ok(details.querySelector('.md-code-copy'));
    assert.ok(details.querySelector('.md-code-wrap'));
  }
});

test('standalone JSON embedded between Markdown paragraphs is display-only', t => {
  const { app } = consoleDom(t);
  const text = '**Before**\n  [{"nested":[1,2]}]\nAfter';
  assert.equal(receiptData(text), null);
  for (const html of [chat(text), log(text), log(text, { renderAssistant })]) {
    app.innerHTML = html;
    assert.equal(app.querySelector('strong').textContent, 'Before');
    assert.equal(app.querySelector('pre code').textContent, JSON.stringify([{ nested: [1, 2] }], null, 2));
    assert.match(app.textContent, /After/);
  }
});

test('copyable JSON preserves large IDs, duplicate keys and whitespace inside strings', t => {
  const { app } = consoleDom(t);
  const source = '{"id":9007199254740993,"key":"a  b","key":"c"}';
  app.innerHTML = log(source + '\n[decision:done]');
  assert.equal(app.querySelector('pre code').textContent, source);
});

test('fences and CRLF are accepted, partial output, links and code samples keep Markdown semantics', t => {
  const { app } = consoleDom(t);
  for (const fence of ['```', '~~~']) {
    app.innerHTML = chat(fence + 'json\r\n  {"x":1}\r\n' + fence + '\r\n[decision:done]');
    assert.equal(app.querySelectorAll('.md-code-block').length, 1);
    assert.equal(app.querySelector('pre code').textContent, '{\n  "x": 1\n}');
    assert.match(app.textContent, /\[decision:done\]/);
  }
  for (const [text, expected] of [
    ['{"x":\n[decision:blocked]', '{"x": [decision:blocked]'],
    ['[1](https://example.org)', '1'],
    ['inline `{"x":1}`', 'inline {"x":1}'],
    ['[decision:done]', '[decision:done]'],
  ]) {
    app.innerHTML = chat(text);
    assert.equal(app.textContent, expected);
    assert.equal(app.querySelector('.md-code-block'), null);
  }
  app.innerHTML = log('```text\n{"x":1}\n```');
  assert.equal(app.querySelector('.md-code-lang').textContent, 'text');
});
