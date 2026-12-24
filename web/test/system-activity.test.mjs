import { test } from 'node:test';
import assert from 'node:assert/strict';
import { activityPanel, activityLabel } from '../src/screens/system-activity.js';
import { planHTML } from '../src/screens/concepts.js';
import { wfRunningCount } from '../src/screens/workflow-runs-ui.js';

test('system activity separates running stages from recovery, evidence and review', () => {
  const active = { state:'syncing', planPhase:'Running', stageState:'Running' };
  for (const [stageKind, label] of Object.entries({development:'开发中',deployment:'部署中',verification:'验证中'}))
    assert.equal(activityLabel({ ...active, stageKind }), label);
  const panel = activityPanel({
    a: { ...active, planPhase:'AwaitingRecovery', stageState:'AwaitingRecovery', stageRun:51 },
    b: { ...active, planPhase:'NeedsReview', stageState:'AwaitingApproval' },
    c: { state:'insync' },
  });
  assert.match(panel, /失败待恢复 · 1/);
  assert.match(panel, /workflows\?run=51/);
  assert.match(panel, /等待审核 · 1/);
  assert.doesNotMatch(panel, /执行中/);
  const runs = ['running', 'suspended', 'failed', 'paused', 'queued'].map(status => ({ workflow:'build', status }));
  assert.equal(wfRunningCount(runs, 'build'), 1);
  for (const suspendWhy of ['agent-cli','connectops','inner-agent','approval'])
    runs.push({workflow:'build',status:'suspended',suspendWhy});
  runs.push({workflow:'build', status:'suspended', suspendWhy:'agent-cli', activeExecution:false});
  assert.equal(wfRunningCount(runs,'build'),4);
});

test('recovery has no stage approval or retry shortcut', () => {
  for (const [state,label] of [['AwaitingRecovery','失败待恢复'],['AwaitingEvidence','等待退出回执']]) {
    const html = planHTML({ phase:state, target:'demo', systemLoop:{state:'syncing'}, stages:[{kind:'verification',state,run:51}] }, true);
    assert.match(html, new RegExp(label));
    assert.doesNotMatch(html, /data-step|批准执行此阶段|重试此阶段|Running/);
  }
});
