/* approval-links.test.mjs —— #10 R-UX-9 §3：run 审批卡从真实 agentSession / involved Task
 * 直达会话或任务；字段缺席=零 chip（绝不伪造链接）。纯函数零 DOM，node 直测。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { runLinkChipsHtml } from '../src/screens/approvals.js';
import { sessionTargetOf } from '../src/render/chips.js';

test('agentSession 真 sessionId → #/session/:id 的 chipGo', () => {
  const html = runLinkChipsHtml({ workflow: 'wf', run: 1, agentSession: 'session-42', involved: 'Workflow/global/wf' });
  assert.match(html, /data-go="session\/session-42"/);
  assert.match(html, /看会话/);
  assert.match(html, /class="chip acc tiny click"/);
  assert.doesNotMatch(html, /data-go="task\//);
});

test('involved Task/<scope>/<name> → #/task/:id（整段单次编码），非 Task 引用不冒充', () => {
  const html = runLinkChipsHtml({ involved: 'Workflow/global/wf, Task/self-recursive-core/issue-10' });
  assert.match(html, /data-go="task\/self-recursive-core%2Fissue-10"/);
  assert.match(html, /看任务/);
  assert.equal((html.match(/data-go=/g) || []).length, 1, '只生成真实任务链一条');
});

test('agentSession 任务键 hint 与 involved 同任务去重；status.agentSession 兜底', () => {
  const a = runLinkChipsHtml({ agentSession: 'self-recursive-core/issue-10', involved: 'Task/self-recursive-core/issue-10' });
  assert.equal(a, runLinkChipsHtml({ status: { agentSession: 'self-recursive-core/issue-10' }, involved: 'Task/self-recursive-core/issue-10' }));
  assert.equal((a.match(/data-go=/g) || []).length, 1);
  assert.equal(sessionTargetOf('self-recursive-core/issue-10'), 'task/self-recursive-core%2Fissue-10');
});

test('无 agentSession / 无 involved Task = 空串；会话与任务链接零伪造', () => {
  assert.equal(runLinkChipsHtml(null), '');
  assert.equal(runLinkChipsHtml({}), '');
  assert.equal(runLinkChipsHtml({ workflow: 'wf', involved: 'Workflow/global/wf, Proposal/global/p' }), '');
  assert.equal(runLinkChipsHtml({ agentSession: '   ', involved: 'Task/global' }), '');
});
