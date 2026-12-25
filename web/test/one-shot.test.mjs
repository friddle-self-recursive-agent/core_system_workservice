import {test} from 'node:test';
import assert from 'node:assert/strict';
import {consoleDom, modalShown} from './helpers/console-dom.mjs';
import {oneShotDialog, requestHtml} from '../src/screens/one-shot.js';
import {catalogRows} from '../src/screens/workflow-catalog.js';
import {wfTabsHtml} from '../src/screens/workflow-runs-ui.js';

const tick=()=>new Promise(resolve=>setImmediate(resolve));
const route={workflowRef:'Workflow/team/shared',workflowRevision:3,policyRef:'RuleScheme/team/workflow_run_policy',policyRevision:2};

test('Fork submits only reviewed routing, intention and context', async t=>{
  const {app,window}=consoleDom(t);
  let body, target;
  const api={
    previewOneShot:async(s,id)=>({ok:true,data:{route,system:'shop',intent:'Read',context:'v1'}}),
    submitOneShot:async input=>{body=input;return {ok:true,data:{workflow:'shared',run:18}};},
  };
  const task=oneShotDialog({api,go:v=>target=v},{source:{run:13,controls:['fork','one-shot']}});
  await modalShown(app.querySelector('[data-cc-modal]'));
  await tick();
  const form=app.querySelector('[data-one-shot]');
  assert.ok(form.elements.system.readOnly);
  assert.equal(form.elements.intent.value,'Read');
  form.elements.context.value='v2';
  form.dispatchEvent(new window.Event('submit',{cancelable:true}));
  assert.equal(await task,false);
  assert.equal(target,'wf/shared/r/18');
  assert.ok(body.requestKey.length>=8);
  assert.deepEqual(body,{requestKey:body.requestKey,forkRun:13,system:'shop',route,intent:'Read',context:'v2'});
  assert.doesNotMatch(requestHtml({...body,intent:'<img>',...route}),/<img>/);
});

test('Disabled target blocks dispatch, closing does not run the source', async t=>{
  const {app}=consoleDom(t);
  const api={previewOneShot:async()=>({ok:false,data:{error:'disabled'}}),submitOneShot:()=>assert.fail()};
  const task=oneShotDialog({api},{source:{run:10,controls:['fork','one-shot']}});
  await modalShown(app.querySelector('[data-cc-modal]'));
  await tick();
  assert.equal(app.querySelector('[data-shot-route]').textContent,'disabled');
  assert.ok(app.querySelector('[data-shot-submit]').disabled);
  app.querySelector('[data-shot-cancel]').click();
  assert.equal(await task,false);
});

test('The workflow filter always precedes the visible tabs and each catalog entry retains its source',t=>{
  const {app}=consoleDom(t);
  for (const count of [0, 1, 7, 8, 105]) {
    app.innerHTML=wfTabsHtml(Array.from({length:count},(_,i)=>String(i)),'');
    assert.ok(app.querySelector('[data-wf-find] + [role=tablist]'));
    assert.equal(app.querySelector('details'), null);
    assert.equal(app.querySelectorAll('[data-wf-tab]').length, count+1);
  }
  const catalog={family:'simple-shot',system_group:'team'};
  const rows=catalogRows([{name:'a',catalog},{name:'b',catalog},{name:'c'}]);
  assert.deepEqual(rows.definitions,[{name:'c'}]);
  app.innerHTML=rows.html;
  assert.equal(app.querySelectorAll('details').length,1);
  assert.equal(app.querySelectorAll('a[href^="#/wf/"]').length,2);
  assert.ok(app.querySelector('a[href="#/workflows?wf=team%2Fsimple-shot"]'));
});
