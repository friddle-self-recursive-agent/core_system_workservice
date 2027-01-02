import test from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';
import { render } from '../src/screens/workflows.js';
import { readRunEvidenceDocs } from '../src/screens/plan-run-report.js';
import { runAcceptanceIndexHtml } from '../src/screens/run-acceptance-index.js';

const run = { run:18, workflow:'inspect', workflowScope:'team', status:'converged' };
async function page(t, current, reports, artifacts = [], plan = null) {
  const { app, window } = consoleDom(t);
  const before = Object.getOwnPropertyDescriptor(globalThis, 'location');
  Object.defineProperty(globalThis, 'location', {configurable:true, value:window.location});
  t.after(() => before ? Object.defineProperty(globalThis, 'location', before) : delete globalThis.location);
  window.location.hash = '#/wf/inspect/r/18?tab=acceptance';
  const requests = [];
  const api = {
    workflowRunTrace:async () => ({ok:true,data:{run:current, artifacts}}),
    object:async kind => kind === 'ChangePlan' && plan ?
      {ok:true,data:{content:JSON.stringify(plan)}} : {ok:false,status:404},
    request:async path => {
      requests.push(path);
      return {ok:true,data:{view:'workflow',items:reports,bugs:0,total:reports.length}};
    },
  };
  render(app,{api,store:{runs:()=>[current]},params:{name:'inspect',n:'18'}});
  await new Promise(resolve=>setImmediate(resolve));
  return {app,requests};
}

const published = {category:'run',scope:'team',name:'checked',run:18,workflow:'inspect',summary:'本次核对了三项'};
test('a published Report is readable from the acceptance deep link even with no VerifyVerdict', async t => {
  const {app,requests} = await page(t,run,[published]);
  assert.equal(requests.length,1);
  assert.equal(new URLSearchParams(requests[0].split('?')[1]).get('run'),'18');
  assert.equal(app.querySelector('[data-published] a')?.hash,'#/obj/Report/team/checked');
  assert.match(app.textContent,/本次核对了三项/);
  assert.doesNotMatch(app.textContent,/验收通过/);
});
test('missing or superseded plan keeps own findings and reports without borrowing verdicts',async t=>{
  const {app} = await page(t,{...run,involved:'ChangePlan/team/old',verify:{ok:false,note:'回归未通过'}},[published]);
  assert.match(app.textContent,/回归未通过/);
  assert.match(app.textContent,/本次核对了三项/);
  assert.match(app.textContent,/未找到与本次运行匹配/);
  assert.doesNotMatch(app.textContent,/独立验收通过/);
});
test('matched plan keeps published reports separate from independent acceptance',async t=>{
  const plan = {kind:'ChangePlan',metadata:{scope:'team',name:'p'},status:{stages:[
    {system:'shop',kind:'development',state:'Succeeded',run:18,workflow:'Workflow/team/inspect'}]}};
  const {app}=await page(t,{...run,involved:'ChangePlan/team/p'},[published],[
    {kind:'NodeResult',role:'Report',summary:'{"synopsis":"开发回执内容"}'}],plan);
  assert.match(app.textContent,/开发回执内容/);
  assert.match(app.textContent,/本次核对了三项/);
  assert.match(app.textContent,/尚未独立验收/);
});
test('typed node reports are escaped, unrelated node inputs are not shown',()=>{
  const html=runAcceptanceIndexHtml(run,{artifacts:[
    {kind:'NodeResult',role:'VerifyReport',node:'audit',summary:'{"summary":"observed <tag>","prompt":"hidden-input"}'},
    {kind:'NodeResult',role:'request',summary:'{"summary":"private"}'}]});
  assert.match(html,/observed &lt;tag&gt;/);
  assert.doesNotMatch(html,/hidden-input|private|暂无验收报告|验收通过/);
});
test('only readable reports tied to this run are used, including structured page counts',async()=>{
  const artifacts=['other','ours'].map(name=>({kind:'VerifyReport',name,scope:'team'}));
  const docs=await readRunEvidenceDocs({object:async (kind,scope,name)=>({ok:kind==='VerifyReport',data:{content:JSON.stringify({
    kind,metadata:{scope,name},spec:{run:name==='ours'?18:81,summary:{pages:6,ok:3,fail:1}}})}})}, {run,artifacts});
  assert.deepEqual(docs.map(d=>d.name),['ours']);
  assert.match(docs[0].synopsis,/6.*3.*1/);
});
test('a mismatched report response never shows another run',async t=>{
  const {app}=await page(t,run,[{...published,run:19}]);
  assert.match(app.textContent,/暂不可读/);
  assert.doesNotMatch(app.textContent,/本次核对了三项/);
});

test('standalone verdict exposes readable evidence and never promotes a different run receipt',()=>{
  const html=runAcceptanceIndexHtml({...run,verify:{ok:false,findings:[
    {rule:'screen',severity:'error',evidence:'expected <title>',screenshots:['/v1/assets/captured.png']},
  ]}},{artifacts:[
    {kind:'NodeResult',role:'result',summary:'{"verified":true,"run":81,"summary":"wrong receipt"}'},
    {kind:'NodeResult',role:'report',summary:'{"run":81,"result":{"summary":"wrong report"}}'},
  ]});
  assert.match(html,/expected &lt;title&gt;/);
  assert.match(html,/captured\.png/);
  assert.doesNotMatch(html,/wrong receipt|wrong report|节点校验通过/);
});
