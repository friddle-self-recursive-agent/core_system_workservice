import test from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { signedIn } from '../src/core/auth-navigation.js';
import { bindHeroComposer, heroComposerHtml, submitHome } from '../src/screens/home.js';
import { composerOptions, composerSent, mentionAt } from '../src/screens/chat-composer.js';
import { registerMentionAdapter, mentionFilter, mentionModel, referenceLinks } from '../src/screens/mention-adapters.js';
import { chatDraft } from '../src/screens/chat-drafts.js';
import { takeOpeningDraft } from '../src/screens/home-opening.js';
import { attachmentSubmission } from '../src/screens/chat-files.js';

const wait = ms => new Promise(resolve => setTimeout(resolve, ms));
function setup(t, api = {}, faces = {}) {
  const win = new Window();
  const root = win.document.body;
  globalThis.window = win;
  win.__CC = { chatFaces: { create() {}, send() {}, sendFiles() {}, ...faces } };
  signedIn();
  const visits = [];
  let controller;
  t.after(async () => { controller?.abort(); delete globalThis.window; await win.happyDOM.close(); });
  const mount = () => {
    controller?.abort();
    controller = new AbortController();
    const ctx = { api, signal:controller.signal, go(route) { visits.push(route); } };
    root.innerHTML = heroComposerHtml([]);
    bindHeroComposer(root, ctx);
    const ta = root.querySelector('textarea');
    const input = text => {
      ta.value = text;
      ta.setSelectionRange(text.length, text.length);
      ta.dispatchEvent(new win.Event('input'));
    };
    return { ctx, ta, input };
  };
  return { root, win, mount, visits };
}

test('reference adapter can be inserted independently, emails remain text', () => {
  registerMentionAdapter('Archive', { label: '记录', path:true, route: x => 'record/' + encodeURIComponent(x.name) });
  assert.equal(mentionModel('Archive/global/foo/bar').href,'#/record/foo%2Fbar');
  assert.doesNotMatch(referenceLinks([{ref:'Archive/local/<b>'}]), /<b>/);
  assert.equal(mentionAt('a@corp',6),null);
  assert.equal(mentionAt('引用@文档',5).query,'文档');
  assert.equal(mentionAt('@{Doc/abc/def}',14),null);
});

test('agent picker omits temporary schemes, preserves scope and targets a single message', async t => {
  const calls = [];
  const agent = { ref:'Agent/global/june', name:'june', scope:'global' };
  const scheme = { ref:'ChatScheme/global/brief', name:'brief', scope:'global' };
  const { root, win, mount } = setup(t, {
    async request() { return { ok:true, data:{agents:[agent], schemes:[scheme], systems:{orders:'retail',billing:'finance'}} }; },
    async contextFind(q,k,opts) { calls.push([q,k,opts]); return { ok:true, data:{hits:[{ref:'Run/build/1'},agent]} }; },
  });
  chatDraft().options = { override: scheme.ref };
  const { ta, input } = mount();
  assert.equal(root.querySelector('[data-picker="agent"] span').textContent, 'Agent');
  assert.equal('override' in chatDraft().options, false);
  assert.deepEqual(composerOptions(root), {});
  async function pick(key, values) {
    await root.querySelector('[data-picker="'+key+'"]').onclick();
    const form = root.querySelector('form');
    assert.ok(form, root.querySelector('[data-compose-panel]').textContent);
    if (key === 'agent') {
      assert.deepEqual([...form.querySelectorAll('select')].map(s => s.name), ['agent']);
      assert.doesNotMatch(form.textContent, /临时方案/);
    }
    for (const [name,value] of Object.entries(values)) {
      const select = form.querySelector('[name="'+name+'"]');
      select.value = value;
      select.dispatchEvent(new win.Event('change'));
    }
    form.dispatchEvent(new win.Event('submit',{cancelable:true}));
  }
  await pick('scope', {group:'retail',system:'orders'});
  await pick('agent', {agent:agent.ref});
  input('帮我问@agent');
  await wait(170);
  assert.deepEqual(calls,[['agent',50,{view:'mentions',system:'orders',system_group:'retail'}]]);
  assert.equal(root.querySelectorAll('[role=option]').length, 1);
  for(const key of ['ArrowDown','Enter']) ta.dispatchEvent(new win.KeyboardEvent('keydown',{key,cancelable:true}));
  assert.equal(ta.value,'帮我问@{Agent/global/june} ');
  assert.equal(composerOptions(root).toAgent,agent.ref);
  assert.match(root.querySelector('.mention-link').textContent, /本条发给.*june/);
  await root.querySelector('.mention-link').onclick();
  assert.equal(composerOptions(root).toAgent,undefined);
  await root.querySelector('.mention-link').onclick();
  const options = composerOptions(root);
  assert.deepEqual(options,{selection:{agentRef:agent.ref,system:'orders',system_group:'retail'},toAgent:agent.ref});
  composerSent(root,options);
  assert.deepEqual(composerOptions(root),{});
});

test('direct selectors identify the actual system or agent and keep the selected scope independent', async t => {
  const system = {ref:'ServiceDesc/orders/orders', title:'Other title'};
  const doc = {ref:'DesignDoc/team/orders/architecture.md'};
  const agent = {ref:'Agent/global/orders', title:'Other title'};
  const sent = [];
  const { root, mount, win } = setup(t, {
    async contextFind(q) {
      return {ok:true,data:{hits:q.includes('missing') ? [] : [doc,system,agent]}};
    },
  }, {
    create:async()=>({status:200,data:{sessionId:'direct'}}),
    sendInteractive:async(...args)=>{ sent.push(args); return {status:200,data:{}}; },
  });
  const { ta, input, ctx } = mount();
  input('引用@orders');
  const tab = type => root.querySelector('[data-mention-type="'+type+'"]');
  assert.ok(tab('system') && tab('agent'));
  tab('system').click();
  assert.equal(ta.value,'引用@system/orders');
  ta.dispatchEvent(new win.KeyboardEvent('keydown',{key:'Enter', cancelable:true}));
  assert.ok(tab('system'), 'early Enter must not dismiss the pending results or send raw text');
  await wait(170);
  assert.equal(root.querySelectorAll('[role=option]').length,1);
  assert.equal(root.querySelector('[role=option] strong').textContent,'orders');
  root.querySelector('[role=option]').click();
  assert.equal(ta.value,'引用@{ServiceDesc/orders/orders} ');
  assert.match(root.querySelector('.mention-link').textContent, /修改状态/);
  assert.deepEqual(composerOptions(root),{});
  input(ta.value + '@agent/missing');
  await wait(170);
  assert.equal(root.querySelector('[role=option]'),null);
  assert.equal(tab('agent').getAttribute('aria-pressed'),'true');
  tab('').click();
  assert.ok(ta.value.endsWith('@missing'));
  input('引用@{ServiceDesc/orders/orders} @');
  tab('agent').click();
  await wait(170);
  root.querySelector('[role=option]').click();
  assert.deepEqual(composerOptions(root), {toAgent:agent.ref});
  assert.equal(sent.length,0);
  const draft = ta.value;
  input(draft.replace('@{Agent/global/orders}', ''));
  assert.deepEqual(composerOptions(root),{});
  input(ta.value+'@Agent/orders');
  await wait(170);
  root.querySelector('[role=option]').click();
  input(ta.value+'请检查');
  assert.equal(await submitHome(root,ctx),true);
  assert.equal(sent.length,1);
  assert.match(sent[0][1], /@\{ServiceDesc\/orders\/orders\}.*@\{Agent\/global\/orders\}/);
  assert.equal(sent[0][2].toAgent,agent.ref);
});

test('direct filters are registered by adapters and do not capture similar names', () => {
  assert.equal(mentionFilter('System:orders').kind,'ServiceDesc');
  assert.equal(mentionFilter('智能体 writer').kind,'Agent');
  assert.equal(mentionFilter('agent-helper').kind,undefined);
  assert.equal(mentionAt('@ system',8).query,' system');
  registerMentionAdapter('Sample', {selector:'widget',priority:9,route:x=>x.name});
  assert.equal(mentionFilter('widget/foo').kind,'Sample');
  assert.equal(mentionFilter('widget/foo').selectors[0],'widget');
});

test('homepage draft, file and pending echo survive route changes without a duplicate send', async t => {
  const gate = Promise.withResolvers();
  let sends = 0;
  const { root, win, mount, visits } = setup(t,{},{
    create:async()=>({status:200,data:{sessionId:'a'}}),
    sendFiles:async(sid,text,files)=>{ sends++; assert.equal(files[0].name,'draft.txt'); return gate.promise; },
  });
  let view = mount();
  view.input('参考 @{Run/build/1}');
  const input = root.querySelector('[data-chat-file-input]');
  Object.defineProperty(input,'files',{value:[new win.File(['test'],'draft.txt')]});
  input.dispatchEvent(new win.Event('change'));
  view = mount();
  assert.equal(view.ta.value,'参考 @{Run/build/1}');
  assert.equal(attachmentSubmission(root,view.ta.value).files[0].name,'draft.txt');
  const sent = submitHome(root,view.ctx);
  view.input('第二条');
  view = mount();
  assert.match(root.querySelector('.home-echo').textContent,/draft\.txt/);
  assert.equal(view.ta.value,'第二条');
  assert.equal(await submitHome(root,view.ctx),false);
  gate.resolve({status:200,data:{}});
  assert.equal(await sent,true);
  assert.equal(sends,1);
  assert.deepEqual(visits,['session/a']);
  assert.equal(takeOpeningDraft('a'),'第二条');
  view=mount();
  assert.equal(view.ta.value,'');
  assert.equal(attachmentSubmission(root,''),null);
  view.input('private');
  signedIn();
  assert.equal(mount().ta.value,'');
});

test('detached first send can finish in the background or recover for retry', async t => {
  let creates = 0;
  const { root,mount,visits } = setup(t,{},{
    create:async()=>{creates++;return {status:200,data:{sessionId:'b'}};},
    send:async(_sid,text)=>({status:text==='retry'?503:200,data:{}}),
  });
  let view=mount();
  view.input('retry');
  let result=submitHome(root,view.ctx);
  root.replaceChildren();
  assert.equal(await result,false);
  view=mount();
  assert.equal(view.ta.value,'retry');
  view.input('edited');
  result=submitHome(root,view.ctx);
  root.replaceChildren();
  assert.equal(await result,true);
  assert.deepEqual(visits,[]);
  assert.equal(creates,1);
  mount();
  assert.equal(root.querySelector('a').getAttribute('href'),'#/session/b');
});
