import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { render } from '../src/screens/concepts.js';

const systems = [
  {name:'alpha',scope:'alpha',state:'syncing',stateReceipt:'ChangePlan/alpha/p1'},
  {name:'beta',scope:'west',state:'design'},
  {name:'abc',scope:'west',state:'insync'},
];
const api = {
  concepts: async()=>({ok:true,data:{
    systems, lifecycle:{operations:[{name:'state',label:'切换状态'}],states:[
      {state:'syncing',next:['disable']},{state:'disable',action:'停用'}]},
    plans:systems.map(s=>({systems:[s.name],target:s.name,operation:'state',receipt:'ChangePlan/'+s.name+'/p1',phase:'Running'})),
    nodes:systems.map(s=>({kind:'Workflow',owner:s.name,id:'Workflow/'+s.name+'/deploy',name:'deploy'})),
  }}),
  systemFacets:async()=>({ok:true,data:{systems:{
    alpha:{system_group:'media',scopes:['east','west']},beta:{system_group:'other'},abc:{system_group:'media'},
  }}}),
  systemObservations:async system=>({ok:true,data:{system,instances:[{name:'api',scope:'east',fresh:true,phase:'InSync'}],
    metrics:[{scope:'east',name:'hits',value:0},{scope:'west',name:'hits',value:55},{scope:'west',name:'unavailable',value:null}]}}),
};

async function page(t, query='', overrides={}) {
  const w=new Window();
  const prev=Object.getOwnPropertyDescriptor(globalThis,'location');
  Object.defineProperty(globalThis,'location',{value:{hash:'#/concepts'+query},configurable:true});
  t.after(async()=>{ if(prev) Object.defineProperty(globalThis,'location',prev);else delete globalThis.location;await w.happyDOM.close(); });
  const el=w.document.body;
  await render(el,{api:{...api,...overrides}});
  await new Promise(resolve=>setImmediate(resolve));
  return {el, q:sel=>el.querySelector(sel), set:(sel,v,event='change')=>{
    const e=el.querySelector(sel);e.value=v;e.dispatchEvent(new w.Event(event,{bubbles:true}));
  }};
}

test('system directory combines memberships, group and search, and carries filters through a detail link',async t=>{
  const {el,q,set}=await page(t);
  assert.equal(q('[data-switch]'),null);
  assert.equal(q('[data-filter=scope] option[value=alpha]'),null);
  assert.equal(el.querySelectorAll('.sm-link').length,3);
  set('[data-filter=scope]','west');
  set('[data-filter=system_group]','media');
  assert.equal(el.querySelectorAll('.sm-link').length,2);
  set('[data-filter=q]','ALP','input');
  assert.equal(el.querySelectorAll('.sm-link').length,1);
  assert.match(q('.sm-link').getAttribute('href'),/scope=west&system_group=media&q=ALP&system=alpha/);
  q('[data-clear-filters]').click();
  assert.equal(el.querySelectorAll('.sm-link').length,3);
});

test('direct plan links stay scoped, and pause previews only the selected system',async t=>{
  const calls=[];
  const {q}=await page(t,'?tab=plans&system=alpha',{lifecycle:async body=>{
    calls.push(body);return {ok:true,data:{operation:'state',digest:'preview',target:body.system}};
  }});
  assert.match(q('[data-plans]').textContent,/alpha/);
  assert.doesNotMatch(q('[data-plans]').textContent,/beta/);
  assert.equal(q('[name=target]').readOnly,true);
  q('[data-switch=disable]').click();
  await new Promise(resolve=>setImmediate(resolve));
  assert.deepEqual(calls,[{operation:'state',system:'alpha',state:'disable'}]);
  assert.match(q('[data-preview]').textContent,/停止接收新任务/);
  assert.ok(q('[data-confirm]'));
});
test('the detail distinguishes missing readings and zero across scopes',async t=>{
  const {q,set}=await page(t,'?system=alpha&scope=east');
  assert.equal(q('[data-observations] b').textContent,'0');
  assert.match(q('[data-observations]').textContent,/心跳正常/);
  set('[data-metric-scope]','west');
  assert.match(q('[data-observations]').textContent,/暂无样本/);
  assert.equal(q('[data-observations] b').textContent,'55');
  assert.doesNotMatch(q('[data-observations]').textContent,/心跳正常/);
});
test('workflow and report views use the system, including when workflow names coincide',async t=>{
  const {q}=await page(t,'?system=alpha&tab=workflows');
  assert.match(q('[data-system-panel]').textContent,/Workflow\/alpha\/deploy/);
  assert.doesNotMatch(q('[data-system-panel]').textContent,/beta/);
});
test('report list filters on server and links to the run and its acceptance tab',async t=>{
  const {q}=await page(t,'?system=alpha&tab=reports',{workflowRunsPage:async req=>{
    assert.equal(req.system,'alpha');
    return {ok:true,data:{runs:systems.map((s,i)=>({system:s.name,run:i+1,workflow:'same',involved:'ChangePlan/'+s.name+'/p1'}))}};
  }});
  assert.match(q('[data-system-panel]').innerHTML,/work-traces\?system=alpha/);
  assert.match(q('[data-system-panel]').innerHTML,/wf\/same\/r\/1\?tab=acceptance/);
  assert.doesNotMatch(q('[data-system-panel]').innerHTML,/wf\/same\/r\/2/);
});
test('a missing detail cannot fall through to another system or a global action',async t=>{
  const {el}=await page(t,'?system=absent');
  assert.equal(el.querySelector('form'),null);
  assert.match(el.textContent,/找不到该系统/);
});

test('launcher evidence stays bound to the current plan and never retries a run',async t=>{
  const {data}=await api.concepts();
  data.systems=[{...systems[0],planPhase:'AwaitingEvidence',stageRun:7}];
  const sent=[];
  const {q}=await page(t,'?system=alpha&tab=plans',{concepts:async()=>({ok:true,data}),
    reportLaunchFailure:async body=>{sent.push(body);return {ok:true};}});
  const input=q('[data-launch-report]'),submit=q('[data-launch-submit]');
  const report={plan:systems[0].stateReceipt,run:7,launchFailure:{}};
  input.value=JSON.stringify({...report,run:8});
  submit.click();
  assert.equal(sent.length,0);
  input.value=JSON.stringify(report);
  submit.click();
  await new Promise(resolve=>setImmediate(resolve));
  assert.deepEqual(sent,[report]);
  assert.equal(submit.disabled,true);
  assert.match(q('[data-launch-feedback]').textContent,/恢复询问/);
});
