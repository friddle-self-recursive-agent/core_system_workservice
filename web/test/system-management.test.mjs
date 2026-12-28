import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { render } from '../src/screens/concepts.js';
import { systemStateLabel } from '../src/screens/system-management.js';
import { objEditScreenHtml } from '../src/screens/objects.js';
import { systemTreeOrder } from '../src/core/system-tree.js';

const systems = [
  {name:'alpha',scope:'alpha',state:'syncing',stateReceipt:'ChangePlan/alpha/p1'},
  {name:'beta',scope:'west',state:'design'},
  {name:'abc',scope:'west',state:'insync'},
];
const api = {
  concepts: async()=>({ok:true,data:{
    systems, lifecycle:{operations:[{name:'state',label:'切换状态'},{name:'rename',label:'重命名系统'}],states:[
      {state:'syncing',next:['disable']},{state:'disable',action:'停用'}]},
    plans:systems.map(s=>({systems:[s.name],target:s.name,operation:'state',receipt:'ChangePlan/'+s.name+'/p1',phase:'Running'})),
    nodes:systems.map(s=>({kind:'Workflow',owner:s.name,id:'Workflow/'+s.name+'/deploy',name:'deploy'})),
  }}),
  systemFacets:async()=>({ok:true,data:{systems:{
    alpha:{parent:'',children:['abc'],scopes:['east','west']},
    beta:{parent:'',scopes:['west']},
    abc:{parent:'alpha',scopes:['west']},
  }}}),
  systemObservations:async system=>({ok:true,data:{system,instances:[{name:'api',scope:'east',fresh:true,phase:'InSync'}],
    metrics:[{scope:'east',name:'hits',value:0},{scope:'west',name:'hits',value:55},{scope:'west',name:'unavailable',value:null}]}}),
};

async function page(t, query='', overrides={}, context={}) {
  const w=new Window();
  const prev=Object.getOwnPropertyDescriptor(globalThis,'location');
  Object.defineProperty(globalThis,'location',{value:{hash:'#/concepts'+query},configurable:true});
  t.after(async()=>{ if(prev) Object.defineProperty(globalThis,'location',prev);else delete globalThis.location;await w.happyDOM.close(); });
  const el=w.document.body;
  await render(el,{api:{...api,...overrides},...context});
  await new Promise(resolve=>setImmediate(resolve));
  return {el, q:sel=>el.querySelector(sel), set:(sel,v,event='change')=>{
    const e=el.querySelector(sel);e.value=v;e.dispatchEvent(new w.Event(event,{bubbles:true}));
  }};
}

test('the directory renders the system tree with parent, children and search',async t=>{
  const {el,q,set}=await page(t);
  const branches=[...el.querySelectorAll('[data-directory] details')];
  assert.equal(branches.length,1);
  assert.equal(branches[0].querySelector('summary strong').textContent,'alpha');
  assert.ok(branches[0].open);
  assert.deepEqual([...el.querySelectorAll('[data-directory] .sm-link strong')].map(s=>s.textContent),['alpha','abc','beta']);
  assert.equal(q('.sm-link small').textContent,'east · west');
  assert.equal(q('.sm-link .sys-state').dataset.status,'syncing');
  set('[data-filter=q]','alp','input');
  assert.equal(el.querySelectorAll('.sm-link').length,1);
  assert.equal(q('[data-count]').textContent,'1 / 3 个系统');
  set('[data-filter=q]','absent','input');
  assert.equal(q('.sm-link'),null);
  assert.match(q('.sm-empty').textContent,/没有匹配/);
});

test('system tree keeps facet-only systems out and preserves names',async t=>{
  const {el,q}=await page(t,'',{systemFacets:async()=>({ok:true,data:{systems:{
    alpha:{parent:'',children:['abc']},abc:{parent:'alpha'},hidden:{parent:''},
  }}})});
  assert.deepEqual([...q('[data-directory]').querySelectorAll('.sm-link strong')].map(s=>s.textContent),['alpha','abc','beta']);
  assert.doesNotMatch(el.textContent,/hidden/);
});

test('a failed facet request preserves systems from the directory',async t=>{
  const {el,q}=await page(t,'',{
    concepts:async()=>({ok:true,data:{systems:[{...systems[0],parent:''},systems[1]]}}),
    systemFacets:async()=>{throw Error('offline');},
  });
  assert.match(q('.note').textContent,/系统列表读取失败/);
  assert.equal(el.querySelectorAll('.sm-link').length,2);
  assert.deepEqual([...el.querySelectorAll('.sm-link strong')].map(h=>h.textContent),['alpha','beta']);
});

test('system directory combines memberships, search, and carries filters through a detail link',async t=>{
  const {el,q,set}=await page(t);
  assert.equal(q('[data-switch]'),null);
  assert.equal(q('[data-filter=system_group]'),null);
  assert.equal(q('[data-filter=scope] option[value=alpha]'),null);
  assert.equal(el.querySelectorAll('.sm-link').length,3);
  set('[data-filter=scope]','west');
  assert.equal(el.querySelectorAll('.sm-link').length,3);
  set('[data-filter=q]','ALP','input');
  assert.equal(el.querySelectorAll('.sm-link').length,1);
  assert.match(q('.sm-link').getAttribute('href'),/scope=west&q=ALP&system=alpha/);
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

test('ServiceDesc metadata.name uses a scoped rename preview and digest confirmation',async t=>{
  const calls=[], navigation=[];
  const {q,set}=await page(t,'?system=alpha&scope=alpha&q=alpha',{lifecycle:async body=>{
    calls.push(body);
    return {ok:true,data:{operation:'rename',target:body.system,replacement:body.replacement,
      digest:'rename-digest',phase:'Planned',changes:['ServiceDesc/alpha/alpha → ServiceDesc/alpha/alpha-new'],
      impact:['Ref/alpha/source'],systems:['alpha']}};
  }},{go:route=>navigation.push(route)});
  const form=q('form'), name=q('[name=replacement]');
  const Event=form.ownerDocument.defaultView.Event;
  assert.equal(q('[name=target]').readOnly,true);
  q('[data-rename-system]').click();
  assert.equal(q('[name=operation]').value,'rename');
  assert.equal(q('[data-replacement-label]').textContent,'新的 metadata.name');
  assert.equal(name.hidden,false);
  assert.equal(name.required,true);
  form.dispatchEvent(new Event('submit',{cancelable:true}));
  assert.equal(calls.length,0);
  set('[name=replacement]','alpha','input');
  form.dispatchEvent(new Event('submit',{cancelable:true}));
  assert.equal(calls.length,0);
  set('[name=replacement]','alpha-new','input');
  form.dispatchEvent(new Event('submit',{cancelable:true}));
  await new Promise(resolve=>setImmediate(resolve));
  assert.deepEqual(calls,[{operation:'rename',system:'alpha',replacement:'alpha-new'}]);
  assert.match(q('[data-preview]').textContent,/Ref\/alpha\/source/);
  assert.ok(q('[data-confirm]'));
  set('[name=replacement]','alpha-next','input');
  assert.equal(q('[data-confirm]'),null);
  form.dispatchEvent(new Event('submit',{cancelable:true}));
  await new Promise(resolve=>setImmediate(resolve));
  q('[data-confirm]').click();
  await new Promise(resolve=>setTimeout(resolve,10));
  assert.deepEqual(calls[2],{operation:'rename',system:'alpha',replacement:'alpha-next',confirm:'rename-digest'});
  assert.deepEqual(navigation,['concepts?scope=alpha-next&q=alpha-next&system=alpha-next&tab=overview']);
});

test('ServiceDesc object detail links to its dedicated metadata.name rename form',async t=>{
  const html=objEditScreenHtml({kind:'ServiceDesc',scope:'alpha',name:'alpha'},
    'kind: ServiceDesc\nmetadata:\n  name: alpha\n', {editable:true}, null, '', '', null, 'objlist', true);
  assert.match(html,/concepts\?system=alpha(?:&amp;|&)rename=1/);
  const {q}=await page(t,'?system=alpha&rename=1');
  assert.equal(q('[name=operation]').value,'rename');
  assert.equal(q('[name=replacement]').hidden,false);
  assert.equal(q('.cg-actions').open,true);
});

test('global system operation reveals the new metadata.name input',async t=>{
  const {q,set}=await page(t);
  set('[name=operation]','rename');
  assert.equal(q('[name=target]').readOnly,false);
  assert.equal(q('[name=replacement]').hidden,false);
  assert.equal(q('[data-replacement-label]').textContent,'新的 metadata.name');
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

test('a failed session needs its own evidence and cannot be combined with a launcher failure',async t=>{
  const {data}=await api.concepts();
  data.systems=[{...systems[0],planPhase:'AwaitingEvidence',stageRun:7}];
  const sent=[];
  const {q}=await page(t,'?system=alpha&tab=plans',{concepts:async()=>({ok:true,data}),
    reportLaunchFailure:async body=>{sent.push(body);return {ok:true};}});
  const input=q('[data-launch-report]'),submit=q('[data-launch-submit]');
  const report={plan:systems[0].stateReceipt,run:7,session:'failed-session',sessionFailure:{}};
  for(const change of [{session:''},{session:3},{launchFailure:{}},{plan:'other'},{run:8}]) {
    input.value=JSON.stringify({...report,...change});
    submit.click();
  }
  assert.equal(sent.length,0);
  input.value=JSON.stringify(report);
  submit.click();
  await new Promise(resolve=>setImmediate(resolve));
  assert.deepEqual(sent,[report]);
  assert.equal(submit.disabled,true);
});

test('失败阶段、系统说明和未对齐原因都定位到原 Workflow 和 Run',async t=>{
  const {data}=await api.concepts();
  const reason='development 阶段运行 #71 失败或已被拒绝';
  data.systems=[{...systems[0],reason,state:'outofsync'}];
  data.plans=[{...data.plans[0],phase:'Failed',systemLoop:{system:'alpha',reason,state:'outofsync'},
    stages:[{kind:'development',system:'alpha',workflow:'Workflow/shared/release-one',state:'Failed',run:71}]}];
  const {q}=await page(t,'?system=alpha&tab=plans',{concepts:async()=>({ok:true,data})});
  for(const sel of ['.sm-reason a','.cg-kv strong a','.cg-step a']) {
    const a=q(sel);
    assert.equal(a?.getAttribute('href'),'#/wf/release-one/r/71',sel);
    a.click();
    assert.equal(a.ownerDocument.location.hash,'#/wf/release-one/r/71');
  }
});

test('旧的编号链接查回准确工作流，错号和离开页面均不跳转',async ()=>{
  const {resolveNumberedRun}=await import('../src/screens/router.js');
  const {planReason}=await import('../src/screens/plan-run-links.js');
  const nav=[],loc={hash:'#/run/23',replace:path=>nav.push(path)};
  const read=async (run,abort=false)=>resolveNumberedRun({},{
    api:{workflowRunTrace:async()=>({ok:true,data:{run:{run,workflow:'review'}}})},signal:{aborted:abort}
  },'23',loc);
  await read(24); await read(23,true); await read(23);
  assert.deepEqual(nav,['#/wf/review/r/23']);
  const msg=planReason('<img> #99 与 #23 同时失败',[{run:23,workflow:'Workflow/app/review'}]);
  assert.match(msg,/&lt;img&gt; #99/);
  assert.match(msg,/href="#\/wf\/review\/r\/23"/);
  assert.doesNotMatch(msg,/href="[^"]*99/);
});

test('review all is scoped to the current receipt, previews only remaining steps and submits once',async t=>{
  const calls=[];
  const active={receipt:systems[0].stateReceipt,revision:7,phase:'NeedsReview',operation:'state',target:'alpha',systems:['alpha'],
    systemLoop:{system:'alpha',state:'syncing',mode:'human',sequence:5},
    stages:['document','development','deployment','verification'].map((kind,i)=>({system:'alpha',kind,
      ...(i?{state:'AwaitingApproval',workflow:'Workflow/alpha/'+kind}:{state:'SyncRequired'})}))};
  const concepts=async()=>({ok:true,data:{...(await api.concepts()).data,plans:[active,
    {...active,receipt:'ChangePlan/alpha/old',systemLoop:{...active.systemLoop,sequence:1}}]}});
  const {el,q}=await page(t,'?system=alpha&tab=plans',{concepts,advanceChange:async body=>{
    calls.push(body);
    return {ok:false,data:{error:'版本已改变，请刷新'}};
  }});
  assert.equal(el.querySelectorAll('[data-review-all]').length,1);
  assert.equal(q('[data-review-preview]').hidden,true);
  q('[data-review-all]').click();
  assert.equal(q('[data-review-preview]').hidden,false);
  assert.match(q('[data-review-preview]').textContent,/alpha.*r7.*文档.*开发.*部署.*验证/s);
  q('[data-cancel-review]').click();
  assert.equal(q('[data-review-preview]').hidden,true);
  assert.equal(calls.length,0);
  q('[data-review-all]').click();
  q('[data-approve-all]').click();
  q('[data-approve-all]').click();
  await new Promise(resolve=>setImmediate(resolve));
  assert.deepEqual(calls,[{ref:active.receipt,revision:7,step:0,approveAll:true,retry:false}]);
  assert.match(q('[data-review-error]').textContent,/版本已改变/);
});

test('system subtree workflows are visible once before a system has any runs',async t=>{
  const {q}=await page(t,'?system=alpha&tab=workflows',{concepts:async()=>({ok:true,data:{
    systems,systemWorkflows:{
      alpha:{development:['Workflow/media/ship'],deployment:['Workflow/media/ship'],verification:['Workflow/media/ship']},
      beta:{development:['Workflow/other/private']},
    },
  }})});
  const panel=q('[data-system-panel]');
  assert.equal(panel.querySelectorAll('.sm-row').length,1);
  assert.match(panel.textContent,/系统子树默认 · 开发、部署、验证/);
  assert.equal(panel.querySelector('.sm-row .lk').getAttribute('href'),'#/obj/Workflow/media/ship');
  assert.doesNotMatch(panel.textContent,/private/);
  assert.match(q('[name=task]').parentElement.textContent,/跟踪任务（可选）/);
  assert.equal(q('[name=task]').checked,false);
});

test('depending state shows assistance version and dependency source in directory and detail', async t => {
  assert.equal(systemStateLabel({state:'depending',stateLabel:'等待协助',assistVersion:2,assistDependsOn:[{system:'sso',version:2}]}), '等待协助 v2 · sso v2');
  assert.equal(systemStateLabel({state:'insync',stateLabel:'已同步',assistVersion:2}), '已同步');
  const dep = {name:'users',scope:'users',state:'depending',stateLabel:'等待协助',stateReceipt:'ChangePlan/users/p1',
    assistVersion:2,assistDependsOn:[{system:'sso',version:2,report:'AssistantReport/sso/assist-users-sso-v2'}]};
  const data = {systems:[dep],lifecycle:{operations:[],states:[{state:'depending',label:'等待协助',next:['syncing','disable']}]},
    plans:[],nodes:[]};
  const {el,q}=await page(t,'?system=users',{concepts:async()=>({ok:true,data}),
    systemFacets:async()=>({ok:true,data:{systems:{users:{parent:'team',scopes:['users']}}}})});
  assert.equal(q('.sm-summary .sys-state').textContent,'等待协助 v2 · sso v2');
  assert.equal(q('.sm-summary .sys-state').dataset.status,'depending');
  assert.match(q('.sm-assist').textContent,/等待协助 · 版本 v2/);
  assert.match(q('.sm-assist .chip').textContent,/sso · v2 · AssistantReport\/sso\/assist-users-sso-v2/);
});

test('deleted and predelete systems stay hidden by default, and parents show rolled-up child state', async t => {
  const stateRows = [
    {name:'parent',scope:'parent',state:'insync'},
    {name:'child',scope:'child',state:'outofsync',parent:'parent'},
    {name:'gone',scope:'gone',state:'delete'},
    {name:'pending',scope:'pending',state:'predelete'},
  ];
  const lifecycle={states:[{state:'insync',label:'已同步'},{state:'outofsync',label:'未同步'},{state:'delete',label:'已删除'},{state:'predelete',label:'待删除'}],operations:[]};
  const data={systems:stateRows,lifecycle,plans:[],nodes:[]};
  const facets={systems:{
    parent:{parent:'',children:['child'],scopes:['core'],aggregateState:'outofsync',aggregateStateLabel:'未同步'},
    child:{parent:'parent',scopes:['core'],aggregateState:'outofsync',aggregateStateLabel:'未同步'},
    gone:{parent:'',scopes:['core'],aggregateState:'delete',aggregateStateLabel:'已删除'},
    pending:{parent:'',scopes:['core'],aggregateState:'predelete',aggregateStateLabel:'待删除'},
  }};
  const {el,q,set}=await page(t,'',{concepts:async()=>({ok:true,data}),systemFacets:async()=>({ok:true,data:facets})});
  assert.equal(el.querySelectorAll('.sm-link').length,2);
  assert.doesNotMatch(el.querySelector('[data-directory]').textContent,/gone/);
  assert.doesNotMatch(el.querySelector('[data-directory]').textContent,/pending/);
  assert.equal(q('.sm-link .sys-state').textContent,'未同步');
  assert.equal(q('.sm-link .sys-state').dataset.status,'outofsync');
  assert.equal(q('[data-count]').textContent,'2 / 4 个系统');
  set('[data-filter=state]','delete');
  assert.equal(el.querySelectorAll('.sm-link').length,1);
  assert.match(el.querySelector('[data-directory]').textContent,/gone/);
  set('[data-filter=state]','predelete');
  assert.equal(el.querySelectorAll('.sm-link').length,1);
  assert.match(el.querySelector('[data-directory]').textContent,/pending/);
  assert.deepEqual(systemTreeOrder({parent:{parent:''},gone:{parent:'',state:'delete'},pending:{parent:'',state:'predelete'},root:{parent:'',aggregateState:'predelete'}}).map(r=>r.name),['parent','root']);
});

test('system detail overview shows lifecycle, docs and recent reports instead of empty observation cards', async t => {
  const data = {
    systems: [{ name: 'alpha', scope: 'alpha', state: 'insync', stateReceipt: 'ChangePlan/alpha/p1', scopes: ['core'] }],
    lifecycle: { states: [{ state: 'insync', label: '已同步' }], operations: [] },
    plans: [{ receipt: 'ChangePlan/alpha/p1', operation: 'update', target: 'alpha', phase: 'Running',
      stages: [
        { kind: 'development', system: 'alpha', state: 'Succeeded', workflow: 'Workflow/media/ship', run: 7 },
        { kind: 'verification', system: 'alpha', state: 'AwaitingEvidence', workflow: 'Workflow/media/ship', run: 8 },
      ] }],
    nodes: [{ id: 'ServiceDesc/alpha/alpha', kind: 'ServiceDesc', name: 'alpha', owner: 'alpha',
      facts: ['goalRef = friddle/systems/alpha/docs/goal.md', 'descRef = friddle/systems/alpha/docs/design.md',
        'schemeRef = SystemScheme/alpha/default'] }],
  };
  const { el, q } = await page(t, '?system=alpha', {
    concepts: async () => ({ ok: true, data }),
    systemFacets: async () => ({ ok: true, data: { systems: { alpha: { parent: '', children: [], scopes: ['core'] } } } }),
    systemObservations: async () => ({ ok: true, data: { system: 'alpha', instances: [], metrics: [] } }),
    workflowRunsPage: async () => ({ ok: true, data: { runs: [{ run: 7, workflow: 'ship', status: 'converged', title: '发布', involved: 'ChangePlan/alpha/p1', system: 'alpha' }], pages: 1 } }),
    request: async (path) => path.startsWith('v1/work-reports')
      ? { ok: true, data: { items: [{ kind: 'Report', scope: 'global', name: 'stage-abc', alias: '阶段报告 · 开发 · alpha · #7', run: 7 }] } }
      : { ok: false },
  });
  await new Promise(resolve => setImmediate(resolve));
  assert.match(q('[data-overview-lifecycle]').textContent, /开发/);
  assert.match(q('[data-overview-lifecycle]').textContent, /1 \/ 2 阶段完成/);
  assert.equal(q('[data-overview-lifecycle] a[href="#/wf/ship/r/8"]')?.getAttribute('href'), '#/wf/ship/r/8');
  assert.match(q('[data-overview-docs]').textContent, /目标文档/);
  assert.match(q('[data-overview-docs]').textContent, /设计文档/);
  assert.match(q('[data-overview-docs] a[href*="designdoc"]').getAttribute('href'), /friddle/);
  assert.match(q('[data-overview-recent]').textContent, /阶段报告 · 开发 · alpha · #7/);
  assert.match(q('[data-overview-recent]').textContent, /发布/);
  assert.match(q('[data-overview-observations]').textContent, /暂无实例心跳与系统指标回执/);
  assert.equal(q('[data-overview-observations]').querySelectorAll('.sm-observations').length, 0);
});
