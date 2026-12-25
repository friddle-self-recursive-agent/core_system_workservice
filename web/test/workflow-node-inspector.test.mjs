import test from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';
import { workflowNodesHtml } from '../src/screens/workflow-run-detail.js';
import { receiptData, renderAssistant, resultHtml } from '../src/screens/workflow-receipt.js';
import { createNodeInspector } from '../src/screens/workflow-node-inspector.js';

const nodes = ['check','build','publish'].map(name=>({name,phase:name,unit:'agent'}));
const run = {run:7,phase:'build',status:'running',nodes,history:[{from:'check',to:'build',on:'advance'}]};
const receipt = (sid,attempt,summary)=>({node:'check',name:'check:session',kind:'AgentSessionReceipt',attempt,
  summary:JSON.stringify({sessionId:sid, summary})});

test('structured output escapes keys, preserves the original, and cannot issue an acceptance verdict',()=>{
  const text='{"host":"<img>","verified":true,"<x>":"&","version":"'+'a'.repeat(64)+'"}\n[decision:advance]';
  const html=resultHtml(text,'key');
  assert.doesNotMatch(html,/<img>|<x>|验收通过|decision:advance/);
  assert.match(html,/&lt;img&gt;/);
  assert.match(html,/data-run-section="key-field-version"/);
  assert.match(renderAssistant(text),/decision:advance/);
  assert.equal(receiptData('before '+text),null);
  assert.deepEqual(receiptData('~~~json\n{"x":1}\n~~~'),{x:1});
});

test('node selection, page and lazy session reads survive polling and can follow the current node again',t=>{
  const {app}=consoleDom(t);
  const reads=[];
  const inspector=createNodeInspector(app,'#/wf/demo/r/7?node=check',el=>reads.push(el.dataset.runSection));
  const draw=()=>{
    app.innerHTML=workflowNodesHtml(run,{artifacts:[receipt('first','a','{"host":"test"}')]},null,new Map(),null,'','');
    inspector.restore();
  };
  const selected=()=>[...app.querySelectorAll('[data-run-node]')].find(el=>!el.hidden);
  draw();
  assert.equal(selected().dataset.runNode,'check');
  assert.equal(reads.length,0);
  selected().querySelector('[data-node-tab=sessions]').click();
  assert.equal(reads.length,1);
  draw();
  assert.equal(selected().querySelector('[data-node-page=sessions]').hidden,false);
  app.querySelector('[data-node-move="1"]').click();
  assert.equal(selected().dataset.runNode,'build');
  app.querySelector('[data-node-move="1"]').click();
  assert.equal(selected().dataset.runNode,'publish');
  assert.equal(selected().dataset.nodeTone,'skipped');
  app.querySelector('[data-node-follow]').click();
  assert.equal(selected().dataset.runNode,'build');
});

test('multiple dispatches keep separate receipts, with only the latest visible in the overview',t=>{
  const {app}=consoleDom(t);
  const artifacts=[receipt('same','a','first result'),receipt('same','b','second result')];
  app.innerHTML=workflowNodesHtml(run,{artifacts},null,new Map(),null,'','');
  const item=app.querySelector('[data-run-node=check]');
  assert.equal(item.querySelectorAll('.run-session').length,2);
  const overview=item.querySelector('[data-node-page=overview]').textContent;
  assert.match(overview,/second result/);
  assert.doesNotMatch(overview,/first result/);
  assert.match(item.querySelector('.run-session').textContent,/first result/);
});
