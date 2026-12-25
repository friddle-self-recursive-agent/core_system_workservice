import test from 'node:test';
import assert from 'node:assert/strict';
import { runAcceptanceIndexHtml } from '../src/screens/run-acceptance-index.js';

test('uses trace references, preserves scopes, and distinguishes a report from a verdict', () => {
  const doc = {kind:'AcceptanceDoc',scope:'team',name:'review'};
  const html = runAcceptanceIndexHtml({status:'completed', nodeArtifacts:[{...doc,name:'stale'}]},
    {artifacts:[doc,doc,{...doc,scope:'global'},{kind:'VerifyReport',name:'checks'}, {kind:'PlanDoc',name:'plan'}]});
  assert.equal(html.match(/href=/g).length,3);
  assert.match(html,/doc\/AcceptanceDoc\/team\/review/);
  assert.match(html,/doc\/VerifyReport\/global\/checks/);
  assert.doesNotMatch(html,/stale|验收通过/);
});

test('renders explicit receipts and evidence without treating user text as markup', () => {
  const run={verify:{ok:false,unbound:1,proofs:[{criterion:'screen',owner:'ui',checks:['home'],receipts:[{participant:'tester',ref:'<unsafe>'}]}]}};
  const html=runAcceptanceIndexHtml(run,{artifacts:[{kind:'NodeResult',role:'result',node:'test',summary:'{"verified":false,"error":"<unsafe>"}'}]});
  assert.match(html,/验收阻塞/); assert.match(html,/查看回执/);
  assert.match(html,/home/); assert.match(html,/&lt;unsafe&gt;/); assert.doesNotMatch(html,/<unsafe>/);
});

test('separates loading, empty and unreadable traces', () => {
  assert.match(runAcceptanceIndexHtml({},null),/正在读取/);
  assert.match(runAcceptanceIndexHtml({status:'completed'},{artifacts:[]}),/暂无验收报告/);
  assert.match(runAcceptanceIndexHtml({},null,true),/data-run-refresh/);
});
