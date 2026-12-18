import { test } from 'node:test';
import assert from 'node:assert/strict';
import { reviewIssueURL, sessBacklinksHtml } from '../src/screens/chat-links.js';

test('session actions use the related waiting run and its latest OAuth event', () => {
  const runs = [
    { sessionId: 'here', workflow: 'flow', run: 8, status: 'suspended', lastSuspendedAt: '2026-01-01T10:00:00Z', phase: 'Paused', suspendWhy: 'escalate' },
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
  // A stale or undated grant cannot release a later escalation on the same run.
  assert.match(view(), /data-session-escalation/);
  events[0].at = '2026-01-01T09:59:59Z';
  assert.match(view(), /data-session-escalation/);
  events[0].at = '2026-01-01T10:00:01Z';
  runs[1].status = 'complete';
  assert.doesNotMatch(view(), /data-session-escalation|data-session-provider-login/);
});

test('issue form uses the explicit GitHub repository and prefilled review gaps', () => {
  const gaps = [{ requirement: 'Confirm credentials & scope', evidence: 'No acceptance test in the record.' }];
  const link = new URL(reviewIssueURL('sample-owner/sample.repo', gaps));
  assert.equal(link.origin, 'https://github.com');
  assert.equal(link.pathname, '/sample-owner/sample.repo/issues/new');
  assert.equal(link.searchParams.get('title'), 'Confirm credentials & scope');
  assert.match(link.searchParams.get('body'), /No acceptance test/);
  assert.equal(reviewIssueURL('https://other.example/owner/repo', gaps), '');
  assert.equal(reviewIssueURL('owner/..', gaps), '');
  assert.equal(reviewIssueURL('owner/repo', []), '');
});
