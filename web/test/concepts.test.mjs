import { consoleDom, modalShown } from './helpers/console-dom.mjs';
import { conceptDocument } from '../src/screens/concept-document.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { graphModel, render } from '../src/screens/concepts.js';

const graph = {
  kinds: [{ name: 'Provider' }, { name: 'SystemScheme', builtin: true, relations: { binds: 'Provider' } }],
  nodes: [{ name: 'main', id: 'SystemScheme/app/main', kind: 'SystemScheme', owner: 'app', scope: 'app', revision: 2, links: [{ field: 'providerRef', to: 'Provider/global/logs' }] }],
  systems: [{ name: 'app', scope: 'app', source: 'ServiceDesc' }],
  events: ['ProviderUpdated'], routes: [{ on: 'ProviderUpdated', dispatch: 'workflows/deploy' }],
};
test('registry, system ownership, unresolved refs and routing', () => {
  assert.equal(graphModel(graph, 'registry').get('Provider').incoming[0].id, 'SystemScheme');
  const systems = graphModel(graph, 'systems');
  assert.equal(systems.get('Provider/global/logs').kind, '未解析');
  assert.equal(systems.get('SystemScheme/app/main').incoming[0].id, 'System/app');
  assert.equal(graphModel(graph, 'events').get('ProviderUpdated').outgoing[0].id, 'workflows/deploy');
});
test('console requires a fresh preview after edits', async () => {
  const w = new Window(), el = w.document.body, calls = [];
  try {
    await render(el, { api: { concepts: async () => ({ ok: true, data: graph }), lifecycle: async body => {
      calls.push(body);
      return { ok: true, data: { digest: 'abcd', operation: 'sync', target: body.system, event: 'SystemDocumentsSynced', phase: 'Planned' } };
    } } });
    const $ = sel => el.querySelector(sel);
    assert.match($('.cg-canvas').innerHTML, /cg-lines/);
    $('[data-tab=systems]').click();
    assert.equal($('input[name=target]').value, 'app');
    $('form').dispatchEvent(new w.Event('submit', { cancelable: true }));
    await new Promise(resolve => setTimeout(resolve, 0));
    assert.equal(calls.length, 1);
    assert.equal(calls[0].confirm, undefined);
    assert.ok($('[data-confirm]'));
    $('input[name=target]').dispatchEvent(new w.Event('input', { bubbles: true }));
    assert.equal($('[data-confirm]'), null);
    $('[data-tab=plans]').click();
    assert.equal($('.cg-grid').hidden, true);
    $('[data-tab=registry]').click();
    assert.equal($('.cg-grid').hidden, false);
  } finally { await w.happyDOM.close(); }
});

test('概念、图节点和依赖引用均直接打开同一文档组件，退出后保留视图', async t => {
  const { app, window } = consoleDom(t);
  const $ = selector => app.querySelector(selector);
  const data = { ...graph, kinds: [...graph.kinds,
    { name: 'Goal', storage: 'docType/Goal' }], docTypes: [{ name: 'Goal', sections: ['intent', 'acceptance'] }],
    eventTypes: [{ type: 'ProviderUpdated', source: 'core', defaultLevel: 'info' }] };
  const reads = [];
  let delay;
  await render(app, { api: { concepts: async () => ({ ok: true, data }), schemeDesignFacet: async kind => {
    if (kind === 'Goal') return { ok: true, data: { design: {} } };
    reads.push(kind);
    if (delay) await delay;
    return { ok: true, data: { design: { designDoc: { content: `---\nprivate: hidden\n---\n# ${kind} 正文\n<script>bad()</script>` } } } };
  } } });
  const shown = async () => {
    const dialog = $('[data-cc-modal]');
    assert.ok(dialog);
    await modalShown(dialog);
    await new Promise(resolve => setImmediate(resolve));
    return dialog;
  };
  const close = () => $('[data-cc-modal-x]').click();
  $('input[type=search]').value = 'Pro';
  $('input[type=search]').dispatchEvent(new window.Event('input'));
  $('[data-zoom="20"]').click();
  assert.deepEqual(reads, []);
  $('.cg-list [data-node=Provider]').click();
  const dialog = await shown();
  assert.match($('.design-doc-prose').textContent, /Provider 正文/);
  assert.doesNotMatch($('.design-doc-prose').textContent, /private/);
  assert.equal($('.design-doc-prose script'), null);
  dialog.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  assert.equal($('[data-cc-modal]'), null);
  assert.equal($('.cg-node.focus').dataset.node, 'Provider');
  assert.equal($('.cg-canvas svg').getAttribute('width'), '120%');
  assert.equal($('input[type=search]').value, 'Pro');
  assert.equal(window.document.activeElement, $('.cg-list [data-node=Provider]'));
  $('.cg-info details [data-node=SystemScheme]').click();
  assert.match((await shown()).textContent, /SystemScheme 正文/);
  close();
  $('.cg-node[data-node=Provider]').dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
  assert.match((await shown()).textContent, /Provider 正文/);
  close();
  assert.deepEqual(reads, ['Provider', 'SystemScheme', 'Provider']);
  let release;
  delay = new Promise(resolve => { release = resolve; });
  $('.cg-node.focus text').dispatchEvent(new window.MouseEvent('click', { bubbles: true }));
  assert.ok((await shown()).querySelector('[role=status]'));
  close();
  $('[data-tab=registry]').click();
  $('.cg-list [data-node=Goal]').click();
  assert.match((await shown()).textContent, /acceptance/);
  release();
  await new Promise(resolve => setImmediate(resolve));
  assert.doesNotMatch($('.modal-body').textContent, /Provider 正文/);
  close();
  $('[data-tab=events]').click();
  $('.cg-read').click();
  assert.match((await shown()).textContent, /core.*info.*workflows\/deploy/s);
  close();
});

test('系统概览和受管专题按归属选择，具体文档按作用域读取，对象设计优先于通用说明', async () => {
  const page = (owner, topicKey) => ({
    id: `Doc/${owner}/${topicKey}`, kind: 'Doc', name: topicKey, owner, scope: owner, topicKey, managed: true,
  });
  const data = { ...graph, nodes: [...graph.nodes, page('other', 'Overview'), page('app', 'Overview'),
    page('other', 'SystemScheme'), page('app', 'SystemScheme')] };
  const nodes = graphModel(data, 'systems');
  const requests = [];
  let specific;
  const api = {
    object: async (kind, scope, name) => {
      requests.push([kind, scope, name]);
      return { ok: true, data: { content: '# ' + scope + '/' + name, resourceVersion: 45 } };
    },
    schemeDesignFacet: async (...args) => {
      assert.deepEqual(args, ['SystemScheme', 'main', 'app']);
      return { ok: true, data: { object: { designDoc: specific }, design: { designDoc: { content: 'generic' } } } };
    },
  };
  const read = id => conceptDocument({ api }, data, nodes.get(id), 'systems');
  assert.equal((await read('System/app')).doc.content, '# app/Overview');
  const topic = await read('SystemScheme/app/main');
  assert.equal(topic.doc.content, '# app/SystemScheme');
  assert.equal(topic.anchor, 'SystemScheme/app/main');
  const doc = await read('Doc/other/Overview');
  assert.equal(doc.resolveRef('doc:next', 'link'), '#/obj/Doc/other/next');
  assert.match(doc.resolveRef('media:' + 'a'.repeat(64), 'image'), /scope=other&rv=45/);
  specific = { content: 'specific' };
  assert.equal((await read('SystemScheme/app/main')).doc, specific);
  assert.deepEqual(await read('Provider/global/logs'), {});
  assert.deepEqual(requests, [['Doc', 'app', 'Overview'], ['Doc', 'app', 'SystemScheme'], ['Doc', 'other', 'Overview']]);
});

test('Provider 预览不请求原始配置，设计读取失败时可在弹窗内重试', async t => {
  const { app } = consoleDom(t);
  const provider = { kind: 'Provider', scope: 'global', name: 'logs', id: 'Provider/global/logs', facts: ['<img src="x">'] };
  let tries = 0;
  await render(app, { api: { concepts: async () => ({ ok: true, data: { ...graph, nodes: [provider] } }),
    schemeDesignFacet: async (...args) => {
      assert.deepEqual(args, ['Provider', 'logs', 'global']);
      if (!tries++) return { ok: false, status: 503 };
      return { ok: true, data: { design: { designDoc: { content: '通用说明' } } } };
    } } });
  app.querySelector('[data-tab=systems]').click();
  app.querySelector('.cg-list [data-node="Provider/global/logs"]').click();
  const modal = app.querySelector('[data-cc-modal]');
  await modalShown(modal);
  assert.equal(modal.querySelector('img'), null);
  modal.querySelector('[role=alert] button').click();
  await new Promise(resolve => setImmediate(resolve));
  assert.match(modal.textContent, /通用说明/);
  assert.equal(tries, 2);
  modal.querySelector('[data-cc-modal-x]').click();
});

test('state transitions follow the scheme and require a digest confirmation', async t => {
 const prev = Object.getOwnPropertyDescriptor(globalThis,'location');
 Object.defineProperty(globalThis,'location',{configurable:true,value:{hash:'#/concepts?system=app'}});
 t.after(()=>{if(prev) Object.defineProperty(globalThis,'location',prev); else delete globalThis.location;});
 const w=new Window(),el=w.document.body,calls=[];
 const data={...graph,systems:[{...graph.systems[0],state:'outofsync',reason:'验证未通过'}],lifecycle:{operations:[{name:'state',label:'切换'}],states:[{state:'outofsync',next:['syncing','disable']},{state:'syncing',label:'同步中'},{state:'disable',label:'停用'}]}};
 try {
 await render(el,{api:{concepts:async()=>({ok:true,data}),lifecycle:async b=>{calls.push(b);return {ok:true,data:{digest:'ok',operation:'state',target:b.system}}}}});
 assert.match(el.textContent,/验证未通过/);
 assert.equal(el.querySelector('[data-switch=insync]'),null);
 el.querySelector('[data-switch=syncing]').click();
 await new Promise(resolve=>setTimeout(resolve,0));
 assert.deepEqual(calls,[{operation:'state',system:'app',state:'syncing'}]);
 assert.ok(el.querySelector('[data-confirm]'));
 }finally{await w.happyDOM.close()}
})

test('design loop binds explicit checks and redeploy permission to the confirmed plan', async () => {
  const w = new Window(), el = w.document.body, calls = [];
  const data = {...graph,systems:[{...graph.systems[0],state:'design'}],lifecycle:{
    operations:[{name:'state',label:'切换'}],states:[{state:'design',next:['syncing','disable']},{state:'syncing'}],
  }};
  try {
    await render(el,{api:{concepts:async()=>({ok:true,data}),lifecycle:async body=>{
      calls.push(body);
      return {ok:true,data:{digest:'plan',operation:'state',target:'app',systemLoop:{
        system:'app',state:'syncing',from:'design',designLoop:{...body.designLoop,repairs:0,maxRepairs:3,waiting:true},
      }}};
    }}});
    const form = el.querySelector('form'), f = form.elements;
    const edit = input => input.dispatchEvent(new w.Event('input',{bubbles:true}));
    f.target.value='app';edit(f.target);
    assert.equal(el.querySelector('[data-cycle] input[type=checkbox]'),null);
    for (const invalid of ['checks: []','checks: [login]\nredeploy: yes','checks: [login]\nredepoloy: true']){
      f.cycle.value=invalid;edit(f.cycle);
      form.dispatchEvent(new w.Event('submit',{cancelable:true}));
      assert.equal(calls.length,0);
      assert.match(el.querySelector('[data-preview]').textContent,/checks/);
    }
    f.cycle.value='checks: [login, orders]';edit(f.cycle);
    form.dispatchEvent(new w.Event('submit',{cancelable:true}));
    await new Promise(resolve=>setImmediate(resolve));
    assert.deepEqual(calls[0].designLoop,{checks:['login','orders'],redeploy:false});
    assert.match(el.querySelector('[data-preview]').textContent,/等待下一次定时检查/);
    f.cycle.value+='\nredeploy: true';edit(f.cycle);
    assert.equal(el.querySelector('[data-confirm]'),null);
    form.dispatchEvent(new w.Event('submit',{cancelable:true}));
    await new Promise(resolve=>setImmediate(resolve));
    assert.equal(calls[1].designLoop.redeploy,true);
    f.target.value='other';edit(f.target);
    assert.equal(f.cycle.value,'');
  } finally {await w.happyDOM.close();}
});

test('the built-in workflow link selects syncing only when available for the chosen system', async t => {
  const {app,window} = consoleDom(t);
  const prev = Object.getOwnPropertyDescriptor(globalThis,'location');
  Object.defineProperty(globalThis,'location',{configurable:true,value:{hash:'#/concepts?designLoop=1'}});
  t.after(()=>{if(prev) Object.defineProperty(globalThis,'location',prev); else delete globalThis.location;});
  const data = {...graph,systems:[{...graph.systems[0],state:'design'}],lifecycle:{
    operations:[{name:'state',label:'切换'}],states:[{state:'design',next:['disable','syncing']},{state:'syncing'}],
  }};
  await render(app,{api:{concepts:async()=>({ok:true,data})}});
  const f = app.querySelector('form').elements;
  const choose = value => {
    f.target.value=value;
    f.target.dispatchEvent(new window.Event('input',{bubbles:true}));
  };
  choose('app');
  assert.equal(f.state.value,'syncing');
  assert.equal(f.cycle.value,'checks: []');
  choose('unknown');
  assert.equal(f.cycle.value,'');
});

test('preview identifies the inherited workflow and separates per-system task inputs',async()=>{
  const {planHTML}=await import('../src/screens/concepts.js');
  const html=planHTML({operation:'state',target:'store',phase:'Blocked',stages:[
    {kind:'development',system:'store',systemScope:'team',workflow:'Workflow/team/ship',state:'AwaitingApproval'}
  ],blockers:['workflowInputs.development.agents.build']});
  assert.match(html,/系统作用域 team/);
  assert.match(html,/href="#\/obj\/Workflow\/team\/ship"/);
  assert.match(html,/workflowInputs\.development\.agents\.build/);
  assert.doesNotMatch(html,/data-step=/);
});

test('review only the chosen queued document after a versioned preview', async t => {
 const prev=Object.getOwnPropertyDescriptor(globalThis,'location');
 Object.defineProperty(globalThis,'location',{configurable:true,value:{hash:'#/concepts?system=app&tab=plans'}});
 t.after(()=>{if(prev)Object.defineProperty(globalThis,'location',prev);else delete globalThis.location;});
 const w=new Window(),el=w.document.body,calls=[];
 const ref='Doc/app/brief',receipt='ChangePlan/app/queued';
 const data={...graph,systems:[{...graph.systems[0],state:'waiting',stateReceipt:receipt}],
   plans:[{receipt,systems:['app'],systemLoop:{state:'waiting',pending:{[ref]:'r2','Doc/other/hidden':'r3','Provider/global/tool':'r1'}}}],
   lifecycle:{operations:[{name:'state',label:'切换'}],states:[{state:'waiting',next:['syncing']},{state:'syncing'}]}};
 try {
  await render(el,{api:{concepts:async()=>({ok:true,data}),lifecycle:async b=>{calls.push(b);return {ok:true,data:{digest:'ok',operation:'state',target:ref,systemLoop:{documentRevision:2},changes:['single document']}}}}});
  assert.equal(el.querySelectorAll('[data-document]').length,1);
  el.querySelector('[data-document]').click();
  await new Promise(resolve=>setImmediate(resolve));
  assert.deepEqual(calls,[{operation:'state',system:'app',state:'syncing',queuedDocument:ref}]);
  assert.match(el.querySelector('[data-preview]').textContent,/single document/);
  assert.ok(el.querySelector('[data-confirm]'));
 } finally {await w.happyDOM.close();}
});
