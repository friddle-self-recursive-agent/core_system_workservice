import test from 'node:test';
import assert from 'node:assert/strict';
import { taskNotice } from '../src/screens/chat-results.js';

test('only new terminal receipts link to the matching run without replacing the chat', () => {
  const e = { seq: 10, type: 'assistant/task', data: { run: 11, workflow: 'review', completedEvent: 'e', runStatus: 'converged' } };
  assert.equal(taskNotice(e, 10), null);
  assert.equal(taskNotice(e, null), null);
  assert.match(taskNotice(e, 9).html, /href="#wf\/review\/r\/11" target="_blank" rel="noopener"/);
  assert.equal(taskNotice({ ...e, type: 'user/message' }, 9), null);
  assert.equal(taskNotice({ ...e, data: {...e.data, runStatus: 'running'} }, 9), null);
  assert.equal(taskNotice({ ...e, data: {...e.data, runStatus: 'failed'} }, 9).kind, 'error');
});
