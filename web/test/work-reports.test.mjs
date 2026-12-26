import { test } from 'node:test';
import assert from 'node:assert/strict';
import yaml from 'js-yaml';
import { consoleDom } from './helpers/console-dom.mjs';
import { manualProposal } from '../src/screens/new-proposal.js';
import { proposalWork, workFilters } from '../src/screens/work-ui.js';
import { reportRow } from '../src/screens/work-traces.js';
import { versionPayload } from '../src/screens/builtins.js';
import { saveProject } from '../src/screens/doc-alignment-actions.js';
import { listScreen } from '../src/screens/workflow-list-screen.js';

test('manual proposal starts submitted, ignores status or origin overrides, and preserves tags',()=>{
  const fields=new Map(Object.entries({scope:'orders',system:'shop',title:'Check',summary:'Order totals',tag:'topic:order， stage:pay, topic:order',
    acceptance:'first\n\nsecond',category:'feature',proposer:'person',status:'landed',sourceRun:4}));
  const body=manualProposal(fields,'manual-order');
  assert.equal(body.createOnly,true);
  const doc=yaml.load(body.content);
  assert.equal(doc.spec.status,'submitted');
  assert.equal(doc.spec.origin,'console');
  assert.equal(doc.spec.sourceRun,undefined);
  assert.deepEqual(doc.spec.acceptance,['first','second']);
  assert.deepEqual(doc.metadata.tags,['topic:order','stage:pay']);
  fields.delete('acceptance');
  assert.throws(()=>manualProposal(fields,'no-criteria'));
});

test('proposal attribution escapes references and keeps acceptance independent of completion',()=>{
  const approved=proposalWork({source:'workflow',sourceRun:17,status:'approved',landing:{ref:'Task/global/demo'}});
  assert.match(approved,/#\/workflows\?run=17/);
  assert.match(approved,/已接受[\s\S]*未落地/);
  const landed=proposalWork({source:'chat',sourceSession:'chat-1',status:'landed',tags:['<script>']});
  assert.match(landed,/#\/session\/chat-1/);
  assert.match(landed,/已接受[\s\S]*已落地/);
  assert.doesNotMatch(landed,/<script>|未落地/);
});

test('run and verification statuses have separate evidence, with safe links',()=>{
  const row={kind:'Run',workflow:'sync',run:42,success:true,status:'converged',commits:[{url:'javascript:alert()',message:'<input>'}]};
  const html=reportRow(row,0,'work-traces');
  assert.match(html,/wf\/sync\/r\/42/);
  assert.match(html,/暂无验收证据/);
  assert.doesNotMatch(html,/验收通过|javascript:|<input>|data-trace-clean/);
  assert.match(reportRow({...row,verified:true},0,'work-traces'),/验收通过/);
});

test('builtin restore writes to the same object with the live version, and inherited edits cannot silently fork',async()=>{
  const source='kind: RuleScheme\nmetadata: {scope: global, name: system_doc_scheme, resourceVersion: 1}\nspec: {}';
  const ref='RuleScheme/global/system_doc_scheme';
  const restore=versionPayload(ref,{resourceVersion:7},source);
  assert.equal(restore.resourceVersion,7);
  assert.equal(restore.scope,'global');
  assert.throws(()=>versionPayload(ref,{resourceVersion:7},source.replace('global','shop')));
  const plan={system:'shop',policy:{ref,revision:7,projectRevision:0}};
  const calls=[];
  const ctx={signal:{aborted:true},api:{apply:async input=>{calls.push(input);return {ok:true};}}};
  await saveProject(ctx,plan,source,source);
  assert.equal(calls[0].scope,'global');
  assert.equal(calls[0].resourceVersion,7);
  assert.equal(calls[0].dryRun,true);
  await assert.rejects(saveProject(ctx,plan,source,source.replace('global','shop')));
  assert.equal(calls.length,1);
});

test('report rows display the readable alias while preserving the object link', () => {
  const row = { kind: 'Report', scope: 'global', name: 'stage-0123456789abcdef', resourceVersion: 2,
    alias: '阶段报告 · 开发 · commerce · #2205', title: '阶段报告 · 开发 · commerce · #2205',
    category: 'run', summary: '开发阶段完成', system: 'commerce' };
  const html = reportRow(row, 0, 'work-traces');
  assert.match(html, /阶段报告 · 开发 · commerce · #2205/);
  assert.match(html, /obj\/Report\/global\/stage-0123456789abcdef/);
  assert.doesNotMatch(html, />stage-0123456789abcdef</);
});

test('workspace run pages respect server ordering and do not merge out-of-scope snapshots',async t=>{
  const {app,window}=consoleDom(t);
  const controller=new window.AbortController();
  t.after(()=>controller.abort());
  const queries=[];
  listScreen(app,{signal:controller.signal,store:{runs:()=>[{run:88,workflow:'other'}],refs:()=>[]},api:{
    async workflows(){return {ok:true,data:{workflows:[]}};},
    async workflowRunsPage(opts){
      queries.push(opts);
      return {ok:true,data:{runs:[{workflow:'sync',run:4,status:'done'},{workflow:'sync',run:7,status:'done'}],
        total:30,pages:2,page:opts.page,workflowCounts:{sync:30}}};
    },
  }});
  const turn=()=>new Promise(resolve=>setImmediate(resolve));
  await turn();
  const form=app.querySelector('[data-wf-dimensions]');
  form.elements.namedItem('scope').value='global';
  form.elements.namedItem('system').value='shop';
  form.elements.namedItem('sort').value='event';
  form.dispatchEvent(new window.Event('submit',{bubbles:true,cancelable:true}));
  await turn();
  assert.equal(queries.at(-1).sort,'event');
  assert.equal(queries.at(-1).system,'shop');
  assert.deepEqual([...app.querySelectorAll('.wf-table-scroll tbody tr')].map(tr=>tr.cells[0].textContent),['#4','#7']);
  app.querySelector('[data-wf-page="next"]').click();
  await turn();
  assert.equal(queries.at(-1).page,2);
  assert.equal(queries.at(-1).scope,'global');
});

test('work traces system filter uses the system tree hierarchy', async () => {
  const html = workFilters({ systems: { parent: '', child: 'parent' } }, { system: { parent: 2, child: 1 } }, ['system']);
  assert.match(html, /<input[^>]+name="system"[^>]+list="work-system"/);
  const parentAt = html.indexOf('<option value="parent"');
  const childAt = html.indexOf('<option value="child"');
  assert.ok(parentAt >= 0 && childAt > parentAt);
  assert.match(html.slice(childAt), /　child/);
});
