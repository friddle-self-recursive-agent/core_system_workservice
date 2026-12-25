import test from 'node:test';
import assert from 'node:assert/strict';
import yaml from 'js-yaml';
import { consoleDom } from './helpers/console-dom.mjs';
import { forkInput, forkDeclaration, saveFork, render } from '../src/screens/text-fork.js';
import { fieldsShell } from '../src/screens/object-fields.js';
import { mountSchemeText, mountSchemeEditor } from '../src/screens/scheme-text.js';

const rule = {kind:'RuleScheme',ref:'RuleScheme/global/system_doc_scheme',version:3,content:`apiVersion: core/v1
kind: RuleScheme
metadata:
  scope: global
  name: system_doc_scheme
  resourceVersion: 3
  labels: {core/origin: builtin, core/trigger-run: '7', core/trigger-kind: task, topic: orders}
spec:
  type: rule
  docValidate:
    instructions: |-
      明确职责。
      核对接口。
    rules: [boundary, tags]
    types:
      - type: Order # keep this explanation
        tags: [topic:orders]
        required: true
`};
const md = {kind:'DesignDoc',ref:'DesignDoc/cored-builtin/concepts/test.md',content:'# design\n',version:1};
const ok = data => ({ok:true,data});
const missing = {ok:false,status:404};

test('project fork opens with prose and keeps the remainder of the source editable without checkboxes', async t=>{
  const {app}=consoleDom(t);
  const prev=Object.getOwnPropertyDescriptor(globalThis,'location');
  Object.defineProperty(globalThis,'location',{configurable:true,value:{hash:'#/fork?ref='+encodeURIComponent(rule.ref)+'&system=orders'}});
  t.after(()=>{if(prev) Object.defineProperty(globalThis,'location',prev); else delete globalThis.location;});
  await render(app,{api:{object:async()=>ok({content:rule.content,resourceVersion:3})}});
  assert.equal(app.querySelector('[name=address]').value,'orders/system_doc_scheme');
  assert.equal(app.querySelector('input[type=checkbox],select'),null);
  assert.equal(app.querySelector('[data-prose]').value,'明确职责。\n核对接口。');
  assert.match(app.querySelector('[data-declaration]').value,/keep this explanation/);
  assert.doesNotMatch(app.querySelector('[data-declaration]').value,/resourceVersion|core\/trigger|core\/origin|instructions:/);
});

test('prose, unknown-to-the-form types, tags and comments survive independent edits',t=>{
  const {app}=consoleDom(t);
  const edit=mountSchemeText(app,forkDeclaration(rule.kind,rule.content));
  const body='第一行\n- </textarea><img src=x>\n自由文字: 是';
  app.querySelector('[data-prose]').value=body;
  const area=app.querySelector('[data-declaration]');
  area.value=area.value.replace('required: true','required: false');
  const input=forkInput(rule,'orders/after-sale',edit());
  const data=yaml.load(input.content);
  assert.deepEqual(data.metadata,{scope:'orders',name:'after-sale',labels:{topic:'orders'}});
  assert.equal(data.spec.docValidate.types[0].required,false);
  assert.equal(data.spec.docValidate.instructions,body);
  assert.match(input.content,/keep this explanation/);
  assert.equal(input.createOnly,true);
  assert.equal(input.resourceVersion,0);
  assert.equal(input.reasonRef,rule.ref+'@3');
  assert.throws(()=>forkInput(rule,'global/system_doc_scheme',edit()),/新地址/);
  area.value='kind: {';
  assert.throws(edit);
  assert.equal(app.querySelector('[data-prose]').value,body);
  assert.equal(app.querySelector('img'),null);
});

test('markdown uses a new path with an empty version, rechecks drafts before commit and keeps the source intact',async()=>{
  const input=forkInput(md,'demo/systems/orders/docs/notes.md','# New\n');
  assert.equal(input.baseSha,'');
  assert.equal(input.path,'systems/orders/docs/notes.md');
  for (const invalid of ['demo/../test.md','demo/other.yml','cored-builtin/concepts/test.md','demo//test.md'])
    assert.throws(()=>forkInput(md,invalid,md.content));
  for (const mode of ['save','cancel','draft','late','collision']){
    const calls=[],routes=[];
    let n=0;
    const ctx={go:route=>routes.push(route),api:{
      designDraft:async()=>mode==='draft' || mode==='late' && ++n===2 ? ok({}) : missing,
      request:async(path,{body})=>{
        assert.equal(path,'v1/design-docs/apply');
        calls.push(body.dryRun);
        assert.equal(body.repo,'demo');
        assert.equal(body.designConfirmed,!body.dryRun);
        return mode==='collision' ? {ok:false,status:409,data:{current:'sha'}} : ok({});
      }
    }};
    const saved=saveFork(ctx,md,input,async()=>mode!=='cancel');
    if (mode==='draft'||mode==='late') await assert.rejects(saved,/草稿/);
    else if (mode==='collision') await assert.rejects(saved,/新地址已存在/);
    else await saved;
    assert.deepEqual(calls,mode==='draft'?[]:mode==='save'?[true,false]:[true]);
    assert.equal(routes.length,mode==='save'?1:0);
  }
});

test('saving a project rule never applies to the global source',async()=>{
  const input=forkInput(rule,'app/system_doc_scheme',rule.content);
  const calls=[];
  const ctx={api:{draft:async()=>missing,apply:async body=>{calls.push(body);return ok({rv:body.dryRun?0:1});}},
    go:route=>assert.equal(route,'document-alignment?system=app')};
  await saveFork(ctx,rule,input,async()=>true);
  assert.deepEqual(calls.map(c=>[c.scope,c.name,c.resourceVersion,c.createOnly,c.dryRun]),
    [[ 'app','system_doc_scheme',0,true,true ],[ 'app','system_doc_scheme',0,true,false ]]);
});

test('a forked workflow starts disabled and has no factory protection flag',()=>{
  const out=yaml.load(forkDeclaration('Workflow','kind: Workflow\nspec: {enabled: true, undeletable: true}'));
  assert.deepEqual(out.spec,{enabled:false});
});

test('returning to edit a scheme uses the same text surface, with draft reset and review',t=>{
  const {app}=consoleDom(t);
  app.innerHTML=fieldsShell(true);
  let preview;
  const current=mountSchemeEditor(app,rule.content,read=>{preview=read();},true);
  assert.equal(current(),rule.content);
  assert.equal(app.querySelector('input[type=checkbox],select'),null);
  const body=app.querySelector('[data-prose]');
  body.value='新要求';
  body.dispatchEvent(new Event('input',{bubbles:true}));
  assert.ok(app.querySelector('[data-modified]'));
  app.querySelector('[data-of-review]').click();
  assert.equal(yaml.load(preview).spec.docValidate.instructions,'新要求');
  app.querySelector('[data-of-reset]').click();
  assert.equal(current(),rule.content);
  assert.equal(app.querySelector('[data-modified]'),null);
});

test('work-only directory sync updates the declaration without losing slots or comments',t=>{
  const {app}=consoleDom(t);
  for (const kind of ['WorkScheme','AgentWorkScheme']) {
    const doc='kind: '+kind+'\nspec:\n  type: agentwork # keep\n  contextTemplate: {parts: [], remote: true}\n';
    const read=mountSchemeText(app,doc);
    const toggle=app.querySelector('[data-sync-context]');
    const area=app.querySelector('[data-declaration]');
    assert.equal(toggle.checked,false);
    toggle.click();
    assert.deepEqual(yaml.load(read()).spec.contextTemplate,{parts:[], remote:true,syncctx:true});
    assert.match(read(),/# keep/);
    area.value='kind: '+kind+'\nspec: {type: agentwork}';
    area.dispatchEvent(new Event('input'));
    assert.equal(toggle.checked,false);
    toggle.click();
    assert.equal(yaml.load(read()).spec.contextTemplate.syncctx,true);
    app.querySelector('[data-remote-context]').click();
    assert.deepEqual(yaml.load(read()).spec.contextTemplate,{syncctx:true,remote:true});
    area.value='kind: '+kind+'\nspec: {contextTemplate: {sync: true, remote: true}}';
    area.dispatchEvent(new Event('input'));
    assert.equal(toggle.checked,true);
    toggle.click();
    assert.deepEqual(yaml.load(read()).spec.contextTemplate,{syncctx:false,remote:true});
    area.value='[';
    area.dispatchEvent(new Event('input'));
    assert.equal(toggle.disabled,true);
    mountSchemeText(app,doc,true);
    assert.equal(app.querySelector('[data-sync-context]').disabled,true);
  }
  mountSchemeText(app,'kind: SessionScheme\nspec: {}');
  assert.equal(app.querySelector('[data-sync-context]'),null);
});
