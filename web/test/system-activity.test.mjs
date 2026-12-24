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

test('review only the pending suffix of one live plan and distinguish queued approvals',()=>{
  const p={phase:'NeedsReview',receipt:'ChangePlan/a/v',revision:3,systems:['a'],target:'a',
    systemLoop:{system:'a',state:'syncing',mode:'human'},stages:[
      {kind:'document',state:'Succeeded',system:'a'},
      {kind:'development',state:'AwaitingApproval',system:'a',workflow:'Workflow/a/build'},
      {kind:'deployment',state:'AwaitingApproval',system:'a',workflow:'Workflow/a/deploy'}]};
  assert.match(planHTML(p,true),/全部审核通过（2 个阶段）/);
  assert.doesNotMatch(planHTML(p),/data-review-all/);
  for(const overrides of [{phase:'Superseded'},{systemLoop:{...p.systemLoop,state:'disable'}},
    {systemLoop:{...p.systemLoop,pending:{doc:'2'}}},{blockers:['blocked']},{systems:['a','b']},
    ...['AwaitingRecovery','AwaitingEvidence','AwaitingBinding','Running','Dispatching','Failed'].map(state=>({
      stages:[...p.stages.slice(0,2),{...p.stages[2],state}]}))]){
    assert.doesNotMatch(planHTML({...p,...overrides},true),/data-review-all/);
  }
  const approved=planHTML({...p,stages:p.stages.map((s,i)=>i?{...s,preapprovedBy:'alice'}:s)},true);
  assert.doesNotMatch(approved,/data-review-all|批准执行此阶段|等待审核/);
  assert.match(approved,/已审核 · alice/);
  assert.equal(activityLabel({state:'syncing',stageState:'AwaitingApproval',planPhase:'NeedsReview',preapproved:true}),'已审核，等待执行');
});
