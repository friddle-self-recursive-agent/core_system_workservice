import { test } from 'node:test';
import assert from 'node:assert/strict';
import { fleetZoneHtml, alertsZoneHtml } from '../src/screens/devops-sre.js';
import { buildHealthModel } from '../src/screens/devops-sre-health.js';
import { workflowPauseHistory } from '../src/screens/devops-recovery.js';

test('#471 groups failure and suspended runs without mixing approval and termination', () => {
  const model = buildHealthModel({
    runs: { ok: true, data: { runs: [
      { run: 12, workflow: 'builtin-devops-core', status: 'failed', failureEdge: 'service-timeout' },
      { run: 13, workflow: 'builtin-devops-core', status: 'failed', failureEdge: 'service-timeout' },
      { run: 14, workflow: 'builtin-devops-core', status: 'suspended', suspendWhy: 'escalate', suspendedAt: '2026-12-10T12:00:00Z' },
      { run: 15, workflow: 'builtin-devops-core', status: 'suspended', suspendWhy: 'escalate' },
      { run: 16, workflow: 'builtin-devops-core', status: 'suspended', suspendWhy: 'fanout' },
    ] } },
    workflows: { ok: true, data: { workflows: [
      { name: 'builtin-devops-core', objects: [{ scope: 'global', enabled: false }] },
    ] } },
    events: { ok: true, data: { events: [
      { run: 14, type: 'Escalate', involved: 'Repository/global/workservice', eventId: 'e14' },
    ] } },
  });
  const html = fleetZoneHtml(model);
  assert.match(html, /service-timeout ×2/);
  assert.match(html, /data-replay-run="12"/);
  assert.match(html, /issues\/new\?title=/);
  assert.match(html, /data-pause-scope="global"/);
  assert.match(html, /data-enable-workflow/);
  assert.match(html, /data-terminate-runs="14,15"/);
  assert.match(html, /data-terminate-runs="16"/);
  assert.match(html, /href="#\/approvals\/14"/);
  assert.match(html, /datetime="2026-12-10T12:00:00Z"/);
  assert.match(alertsZoneHtml(model), /href="#\/wf\/builtin-devops-core\/r\/14"/);
});

test('#471 uses the actual disabled transition and leaves missing history unknown', async () => {
  const history = [
    { rev: 4, at: 'edited-after-pause' }, { rev: 3, at: 'paused-here' }, { rev: 2, at: 'enabled-before' },
  ];
  const api = {
    docHistory: async () => ({ ok: true, data: { history } }),
    revContent: async (_, __, ___, rv) => ({ ok: true, data: { content: 'spec:\n  enabled: ' + (rv < 3) } }),
  };
  assert.equal((await workflowPauseHistory(api, 'global', 'builtin-devops-core')).at, 'paused-here');
  history.splice(1, 1);
  assert.equal(await workflowPauseHistory(api, 'global', 'builtin-devops-core'), null);
});
