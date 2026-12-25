import {test} from 'node:test';
import assert from 'node:assert/strict';
import {consoleDom, modalShown, shownToast} from './helpers/console-dom.mjs';
import {listScreen} from '../src/screens/workflow-list-screen.js';

const tick = () => new Promise(resolve => setImmediate(resolve));
const open = async (t, overrides = {}) => {
  const {app, window} = consoleDom(t);
  const controller = new window.AbortController();
  t.after(() => controller.abort());
  const current = {name:'shared', title:'共享流程', primaryScope:'team', specSource:'object', displayRevision:2, description:'说明'};
  const run = {run:123, workflow:'shared', title:'执行记录', status:'done', description:'原说明'};
  const history = {
    old: {name:'old', count:88, unfinished:0, lastRun:118, registered:false},
    paused: {name:'paused', count:3, unfinished:1, lastRun:200, registered:false},
    shared: {name:'shared', count:7, unfinished:0, lastRun:123, registered:true},
  };
  listScreen(app,{
    store:{runs:()=>[], refs:()=>[]}, signal:controller.signal,api:{
      workflows: async()=>({ok:true, data:{workflows:[current]}}),
      workflowRunsPage:async()=>({ok:true,data:{runs:[run],workflowCounts:{old:88,shared:7},page:1,pages:1,total:1}}),
      workflowHistory:async()=>({ok:true,data:{history}}),
      ...overrides,
    },
  });
  await tick();
  return {app, window, history, run, current};
};

test('Workflow search filters label or id, not counts, and survives redraws',async t=>{
  const {app,window}=await open(t);
  const filter = text => {
    const input = app.querySelector('[data-wf-find]');
    input.value=text;
    input.dispatchEvent(new window.Event('input',{bubbles:true}));
    return [...app.querySelectorAll('[data-wf-tab]:not([hidden])')].map(item=>item.dataset.wfTab);
  };
  assert.deepEqual(filter('共享'),['','shared']);
  assert.deepEqual(filter('88'),['']);
  assert.equal(app.querySelector('[data-wf-no-match]').hidden,false);
  assert.deepEqual(filter('SHAr'),['','shared']);
  app.querySelector('[data-wf-tab=shared]').click();
  await tick();
  assert.equal(app.querySelector('[data-wf-find]').value,'SHAr');
  assert.equal(app.querySelector('[data-wf-tab=old]').hidden,true);
  assert.equal(app.querySelector('[data-wf-q]').value,'');
  assert.deepEqual(filter(''),['','old','shared']);
});

test('One confirmation clears only listed inactive history across pages, then refreshes',async t=>{
  const requests=[];
  const {app,history}=await open(t,{cleanupWorkflowHistory:async targets=>{
    requests.push(targets);
    delete history.old;
    return {ok:true,data:{results:[{name:'old',purged:88,spawns:20,dispatches:2}]}};
  }});
  app.querySelector('[data-wf-ctab=cleanup]').click();
  await tick();
  const btn=()=>app.querySelector('.wf-cleanup-head [data-wf-cleanup-batch]');
  assert.match(btn().textContent,/88/);
  assert.ok(app.querySelector('[data-wf-hist-row=paused] button').disabled);
  assert.equal(app.querySelectorAll('[data-wf-reg-row]').length,1);
  for(const action of ['cancel','ok']){
    btn().click();
    const dialog=app.querySelector('[data-cc-modal]');
    await modalShown(dialog);
    assert.match(dialog.textContent,/88/);
    assert.doesNotMatch(dialog.textContent,/shared|paused/);
    assert.equal(requests.length,0);
    dialog.querySelector('[data-cc-modal-'+action+']').click();
    await tick();
    await tick();
  }
  assert.deepEqual(requests,[[{name:'old',count:88,lastRun:118}]]);
  assert.match(app.querySelector('[data-wf-cleanup-ledger]').textContent,/run 88/);
  assert.ok(btn().disabled);
  assert.equal(app.querySelector('[data-wf-hist-row=old]'),null);
});

test('Display editor keeps stable IDs, scope, and the workflow version separate',async t=>{
  const calls=[];
  const {app,current,run}=await open(t,{
    saveWorkflowDisplay:async (name,data)=>{calls.push([name,data]);Object.assign(current,data);return {ok:true,data:{revision:3}};},
    workflowRunRename:async (id,title,description)=>{calls.push([id,title,description]);Object.assign(run,{title,description});return {ok:true};},
  });
  for(const kind of ['run','wf']){
    if (kind==='wf') app.querySelector('[data-wf-ctab=list]').click();
    app.querySelector('[data-'+kind+'-display]').click();
    const modal=app.querySelector('[data-cc-modal]');
    await modalShown(modal);
    modal.querySelector('[name=title]').value=kind+' 名称';
    modal.querySelector('[name=description]').value='<img> 新说明';
    modal.querySelector('[data-cc-modal-ok]').click();
    await tick();
    await tick();
  }
  assert.deepEqual(calls,[[123,'run 名称','<img> 新说明'],['shared',{scope:'team',title:'wf 名称',description:'<img> 新说明',revision:2}]]);
  assert.ok(app.querySelector('[data-wf-tab=shared]').textContent.includes('wf 名称'));
  assert.ok(app.querySelector('[data-run-title]').textContent.includes('run 名称'));
  assert.equal(app.querySelector('.wf-description img'),null);
});

test('最近运行从全部视图清理全量终态，只提交确认时的运行版本，取消不写',async t=>{
  const posts=[];
  let reads=0;
  const {app}=await open(t,{
    request:async (path,opts)=>{
      assert.equal(path,'v1/system/space-cleanup');
      if(opts.method!=='POST')return {ok:true,data:{writable:true,endedRuns:725,activeRuns:13,runsVersion:'v'+(++reads),rawVersion:'raw',rawSessions:16}};
      posts.push(opts.body);
      return {ok:true,data:{deletedRuns:725,notDeletedRuns:0}};
    },
    workflowRunsPage:async()=>({ok:true,data:{runs:[],workflowCounts:posts.length?{}:{shared:725},page:1,pages:1,total:posts.length?0:725}}),
  });
  const button=()=>app.querySelector('[data-wf-clear-ended]');
  app.querySelector('[data-wf-tab=shared]').click();
  await tick();
  assert.equal(button(),null);
  app.querySelector('[data-wf-tab=""]').click();
  await tick();
  for(const action of ['cancel','ok']){
    button().click();
    await tick();
    const dialog=app.querySelector('[data-cc-modal]');
    await modalShown(dialog);
    assert.match(dialog.textContent,/725.*13/);
    assert.equal(posts.length,0);
    dialog.querySelector('[data-cc-modal-'+action+']').click();
    await tick();
    await tick();
  }
  assert.match((await shownToast(app)).textContent,/725/);
  assert.deepEqual(posts,[{runsVersion:'v2'}]);
  assert.equal(button(),null);
  assert.equal(app.querySelector('[data-wf-tab=shared]'),null);
});

test('最近运行遇到只读预览或没有已结束记录时不发删除请求',async t=>{
  let calls=0;
  const {app}=await open(t,{request:async()=>({ok:true,data:{writable:++calls>1,endedRuns:calls===1?8:0,runsVersion:'v1'}})});
  for(let i=1;i<=2;i++){
    const button=app.querySelector('[data-wf-clear-ended]');
    button.click();
    await tick();
    const notice=await shownToast(app);
    assert.match(notice.textContent,i===1?/只读/:/没有已结束/);
    notice.remove();
    assert.equal(calls,i);
    assert.equal(app.querySelector('[data-cc-modal]'),null);
    assert.equal(app.querySelector('[data-wf-clear-ended]').disabled,false);
  }
});
