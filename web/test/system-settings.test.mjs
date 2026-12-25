import test from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { mountAliases } from '../src/screens/settings-aliases.js';
import { render as renderSystem } from '../src/screens/system.js';
import { SETTINGS_SECTIONS, SETTINGS_GROUPS } from '../src/core/settings-sections.js';
import { mountParameters, runtimeFields, runtimePatch } from '../src/screens/settings-parameters.js';
import { mountResource } from '../src/screens/system-resources.js';
import { treeGroups } from '../src/screens/system-directory.js';
import { mountQuickSettings } from '../src/screens/quick-settings.js';
import { schemeViewHtml } from '../src/screens/settings-scheme-view.js';
import { providerTreeHtml } from '../src/screens/provider-tree.js';
import { loadYaml } from '../src/render/md.js';

function screen(t, path = 'agents') {
  const window = new Window({ url: 'http://localhost/#/system/' + path });
  t.after(() => window.happyDOM.close());
  const host = window.document.body;
  const find = s => host.querySelector(s);
  const input = (selector, value, event = 'input') => {
    const el = find(selector);
    if (typeof value === 'boolean') el.checked = value;
    else el.value = value;
    el.dispatchEvent(new window.Event(event, { bubbles: true }));
  };
  return { host, window, find, input };
}
const tick = () => new Promise(resolve => setImmediate(resolve));
const ok = data => ({ ok: true, data });
const agent = { runtime: 'cli', defaultProvider: 'Alias/global/active', chatProvider: 'legacy', permission: { mode: 'ask', authLevel: 0 } };
function fixture() {
  const writes = [];
  const api = {
    listObjects: async () => ok({ objects: ['text', 'runner'].map(name => ({ name, scope: 'global' })) }),
    request: async () => ok({ objects: ['global','team'].map(scope => ({ name: 'worker', scope })) }),
    object: async (kind, scope, name) => {
      const spec = kind === 'Agent' ? agent : { kind: name === 'text' ? 'llm' : 'cli',
        connector: 'ConnectorOps/global/codex', config: { defaultModel: 'model-' + name } };
      return ok({ content: JSON.stringify({ kind, spec }), resourceVersion: 5 });
    },
    apply: async body => { writes.push(body); return ok({ rv: 5 + writes.length }); },
  };
  return { api, writes };
}

test('Alias lives outside settings and both direct and bookmarked URLs retain the search', async t => {
  assert.equal(Object.hasOwn(SETTINGS_SECTIONS, 'aliases'), false);
  assert.equal(Object.hasOwn(SETTINGS_GROUPS.agents, 'aliases'), false);
  assert.equal(Object.hasOwn(SETTINGS_GROUPS.scheme, 'runtime'), false);
  for (const route of ['aliases', 'system']) {
    const { host, find, window } = screen(t);
    window.location.hash = '#/' + (route === 'aliases' ? 'aliases' : 'system/aliases') + '?q=active';
    const { api } = fixture();
    renderSystem(host, { api, route, params: route === 'aliases' ? {} : { section: 'aliases' } });
    await tick();
    assert.equal(find('h1').textContent, 'Alias 管理');
    assert.equal(find('[type=search]').value, 'active');
    assert.ok(find('[data-alias-list]'));
    assert.equal(find('.settings-nav, [data-settings-guide]'), null);
  }
});

test('Agent drafts keep their scope, initial revision and other fields across switches and consecutive saves', async t => {
  const { host, find, input, window } = screen(t, 'agents?object=team%2Fworker');
  const { api, writes } = fixture();
  await mountQuickSettings(host, { api }, 'agents', true);
  assert.equal(find('.settings-ref').textContent, 'Agent/team/worker');
  assert.doesNotMatch(find('[data-quick-chat]').innerHTML, /runner/);
  input('[data-quick-chat]', 'Provider/global/text');
  assert.equal(find('[data-chat-hint] a').textContent, 'model-text');
  input('[data-object-search]', 'global');
  assert.equal(find('[data-result-count]').textContent, '1 / 2');
  find('[role=tab]:not([hidden])').click();
  await tick();
  assert.equal(find('[data-quick-chat]').value, 'legacy');
  input('[data-object-search]', '');
  find('#settings-object-1').click();
  await tick();
  assert.match(window.location.hash, /team%2Fworker/);
  assert.equal(find('[data-quick-chat]').value, 'Provider/global/text');
  assert.equal(writes.length, 0);
  find('[data-quick-save]').click();
  await tick();
  assert.equal(writes[0].scope, 'team');
  assert.equal(writes[0].resourceVersion, 5);
  assert.deepEqual(loadYaml(writes[0].content).spec, { ...agent, chatProvider: 'Provider/global/text' });
  input('[data-quick-value]', 'Provider/global/runner');
  find('[data-quick-save]').click();
  await tick();
  assert.equal(writes[1].resourceVersion, 6);
  assert.deepEqual(loadYaml(writes[1].content).spec, { ...agent, defaultProvider:'Provider/global/runner', chatProvider:'Provider/global/text' });
  assert.equal(host.hasAttribute('data-settings-dirty'), false);
});

test('Agent compaction accepts a positive token count and clearing restores the default', async t => {
  const { host, find, input } = screen(t);
  const { api, writes } = fixture();
  await mountQuickSettings(host, { api }, 'agents', true);
  const field = '[data-quick-compact]';
  assert.equal(find(field).placeholder, '800000');
  for (const bad of ['0', '-2', '3.5']) {
    input(field, bad);
    assert.equal(find('[data-quick-save]').disabled, true);
  }
  input(field, '320000');
  find('[data-quick-save]').click();
  await tick();
  assert.deepEqual(loadYaml(writes[0].content).spec, { ...agent, contextCompactTokens: 320000 });
  input(field, '');
  find('[data-quick-save]').click();
  await tick();
  assert.deepEqual(loadYaml(writes[1].content).spec, agent);
});

test('a rejected write retains the draft and permits undo, while a read-only object offers no edits', async t => {
  const { host, find, input } = screen(t);
  const { api } = fixture();
  api.apply = async () => ({ ok: false, status: 409 });
  await mountQuickSettings(host, { api }, 'agents', true);
  input('[data-quick-chat]', '');
  find('[data-quick-save]').click();
  await tick();
  assert.match(find('[data-quick-note]').textContent, /版本已变化/);
  assert.equal(find('[data-quick-chat]').value, '');
  find('[data-quick-reset]').click();
  assert.equal(find('[data-quick-chat]').value, 'legacy');
  await mountQuickSettings(host, { api }, 'agents', false);
  assert.equal(find('[data-quick-chat]').disabled, true);
  assert.equal(find('[data-quick-compact]').disabled, true);
  assert.equal(find('[data-quick-save]'), null);
  assert.equal(find('a[href*="/edit"]'), null);
  assert.doesNotMatch(schemeViewHtml({ref:'Agent/global/viewer',fields:[],editable:false}), /data-scheme-edit/);
});

test('provider filters keep the upstream branch and link users to the corresponding Agent', () => {
  const html = providerTreeHtml([{ name:'up',type:'proxy' }, { name:'chat', type:'llm', parents:['up'], consumers:['worker'] },
    { name:'other',type:'cli' }], false, 'worker', 'llm');
  assert.match(html, /proxy/);
  assert.match(html, /#\/system\/agents\?object=global%2Fworker/);
  assert.doesNotMatch(html, /other/);
});

test('Agent service shortcuts respect protocol, filter on model and restore an existing alias on reset',async t=>{
  const {host,find,input}=screen(t);
  const {api}=fixture();
  await mountQuickSettings(host,{api},'agents',true);
  assert.equal(find('[data-pick-service="1"][data-binding=chat]'),null);
  input('[data-service-search]','model-runner');
  assert.ok(find('[data-pick-service="0"]').closest('li').hidden);
  find('[data-pick-service="1"]').click();
  assert.equal(find('[data-quick-value]').value,'Provider/global/runner');
  find('#settings-object-1').click(); await tick();
  find('#settings-object-0').click(); await tick();
  find('[data-quick-reset]').click();
  assert.equal(find('[data-quick-value]').value,agent.defaultProvider);
});

test('Alias creation checks for duplicates, invalidates a changed preview and reads back the submitted target',async t=>{
  const {host,find,input}=screen(t,'aliases');
  const writes=[], aliases=[{scope:'global',name:'current'}];
  const api={
    request: async p=>ok({objects:p.includes('/Alias?')?aliases:[{scope:'team',name:'text'}]}),
    object: async()=>ok({editable:true,content:JSON.stringify({spec:{target:'Provider/team/text'}})}),
    kinds: async()=>ok({kinds:[{name:'Alias'},{name:'Provider'}]}),
    apply: async body=>{writes.push(body);if(!body.dryRun)aliases.push(body);return ok({rv:1});},
  };
  await mountAliases(host,{api},true);
  find('[data-alias-add]').click();await tick();
  assert.equal(find('[name=kind]').options.length,1);
  input('[name=target]','Provider/team/text','change');
  input('[name=alias]','current');
  assert.equal(find('[data-alias-submit]').disabled,true);
  input('[name=scope]','team');
  const submit=async()=>{find('[data-alias-submit]').click();await tick();};
  await submit();
  assert.equal(writes.length,1);
  assert.equal(find('[data-alias-preview]').hidden,false);
  input('[name=memo]','other');
  assert.ok(find('[data-alias-preview]').hidden);
  await submit();await submit();
  assert.deepEqual(writes.map(w=>w.dryRun),[true,true,false]);
  assert.ok(writes.every(w=>w.createOnly && !w.resourceVersion));
  assert.equal(writes[1].content,writes[2].content);
  assert.deepEqual(loadYaml(writes[2].content).spec,{target:'Provider/team/text',memo:'other'});
  assert.match(find('[data-alias-status]').textContent,/已创建/);
  assert.equal(find('[data-alias-count]').textContent,'2');
  await mountAliases(host,{api},false);
  assert.equal(find('[data-alias-add]'),null);
  assert.equal(find('[data-alias-form]'),null);
});

test('a shared secret is a leaf of each referencing Provider and can be found by name',()=>{
  const rows=['a','b'].map(name=>({name,type:'llm',secrets:['shared']}));
  const html=providerTreeHtml(rows,true,'shared');
  assert.equal((html.match(/#\/secrets\?name=shared/g)||[]).length,2);
  assert.doesNotMatch(html,/Mihomo|data-pt-refresh/);
});

test('quick runtime fields keep false and zero, and send only the changed dotted paths',()=>{
  const fields=runtimeFields({values:{scheduler:{'autoAudit.max':0,'autoAudit.dryRun':false}},
    fields:[{path:'scheduler.autoAudit.max',type:'int'},{path:'scheduler.autoAudit.dryRun',type:'bool'}]});
  assert.deepEqual(fields.map(f=>f.value),[0,false]);
  assert.deepEqual(JSON.parse(JSON.stringify(runtimePatch([{...fields[0],next:4}]))),{scheduler:{'autoAudit.max':4}});
});

test('policy forms preserve unexposed fields and stage identity in a dry run',async t=>{
  const {host,find,input}=screen(t,'work');
  const spec={prompt:'before',custom:{on:true},stages:{s1:{action:'assemble',label:'input',outputs:['ref']}}};
  const content=JSON.stringify({kind:'AgentWorkScheme',metadata:{name:'default',scope:'global'},spec});
  const writes=[];
  const api={object:async()=>ok({editable:true,content,resourceVersion:42}),request:async()=>ok({objects:[]}),
    apply:async body=>{writes.push(body);return {ok:false,error:'conflict'};}};
  await mountParameters(host,{api},'work',true);
  input('[aria-label="工作指令"]','after');
  const picker=find('[data-add-ref]');
  assert.ok(picker);
  for(let i=0;i<2;i++)input('[data-add-ref]','RuleScheme/global/default','change');
  assert.equal(find('[aria-label="导入方案"]').value,'RuleScheme/global/default');
  find('[type=submit]').click(); await tick();
  assert.equal(writes[0].dryRun,true);
  assert.equal(writes[0].resourceVersion,42);
  assert.deepEqual(loadYaml(writes[0].content).spec,{...spec,prompt:'after',imports:['RuleScheme/global/default']});
  assert.equal(find('[data-info]').textContent,'conflict');
  assert.ok(host.hasAttribute('data-settings-dirty'));
});

test('system directory and runtime details use the same scoped request and separate object types',async t=>{
  const {host,find}=screen(t);
  host.innerHTML=treeGroups([{group:'alpha',name:'sample',scopes:['team']}],'sample','');
  for(const id of ['documents','reports','providers','sessions','events','approvals'])assert.ok(find('[data-branch='+id+']'));
  const paths=[];
  const api={request:async path=>{paths.push(path);return ok({items:[]});}};
  await mountResource(host,api,'events',{system:'sample',compact:true});
  await mountResource(host,api,'events',{system:'sample'});
  assert.equal(paths[0],paths[1]);
  assert.match(paths[0],/system=sample/);
  const nodes=[{owner:'sample',kind:'Workflow',links:[{to:'Agent/global/a'}]},{kind:'Agent',scope:'global',name:'a',id:'Agent/global/a'},
    {kind:'Agent',scope:'global',name:'other',owner:'elsewhere'}];
  await mountResource(host,api,'agents',{system:'sample',nodes});
  assert.equal(find('.resource-list a').textContent,'a');
  assert.doesNotMatch(host.innerHTML,/elsewhere|other/);
});
