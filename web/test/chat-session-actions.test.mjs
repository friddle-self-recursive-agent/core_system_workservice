import { test } from 'node:test';
import assert from 'node:assert/strict';
import { sessBacklinksHtml } from '../src/screens/chat-links.js';

test('session actions use the related waiting run and its latest OAuth event', () => {
  const runs = [
    { sessionId: 'here', workflow: 'flow', run: 8, status: 'suspended', phase: 'Paused', suspendWhy: 'escalate' },
    { sessionId: 'here', workflow: 'flow', run: 9, status: 'suspended', suspendWhy: 'agent-cli' },
    { sessionId: 'other', workflow: 'flow', run: 10, status: 'suspended', phase: 'Paused', suspendWhy: 'escalate' },
  ];
  const events = [
    { type: 'OpenAILoginRequired', run: 10, note: 'https://auth.example.com/other' },
    { type: 'OpenAILoginRequired', run: 9, note: 'https://auth.example.com/here' },
  ];
  const view = () => sessBacklinksHtml({ runs: () => runs, events: () => events, tasks: () => [] }, 'here');
  const html = view();
  assert.match(html, /data-session-escalation/);
  assert.match(html, /#\/approval\/run%7Cflow%238/);
  assert.match(html, /https:\/\/auth\.example\.com\/here/);
  assert.doesNotMatch(html, /other|%2310/);

  events.unshift({ type: 'ApprovalGranted', run: 8 });
  runs[1].status = 'complete';
  assert.doesNotMatch(view(), /data-session-escalation|data-session-provider-login/);
});
