import test from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { providerTreeHtml } from '../src/screens/provider-tree.js';
import { heroComposerHtml, submitHome } from '../src/screens/home.js';
import { takeOpeningDraft } from '../src/screens/home-opening.js';
import { CHAT } from '../src/screens/chat-state.js';
import { failPending } from '../src/screens/chat-stream.js';

test('按下回车后同步展示用户气泡，异步受理后将下一条草稿带入会话', async () => {
  const win = new Window();
  const el = win.document.body;
  el.innerHTML = heroComposerHtml();
  const ta = el.querySelector('textarea');
  const button = el.querySelector('[data-home-send]');
  ta.value = '<img src=x>';
  button.disabled = false;
  const gate = Promise.withResolvers();
  let sends = 0;
  const ctx = { go(route) { assert.equal(route, 'session/test1'); } };
  globalThis.window = { __CC: { chatFaces: {
    create: () => gate.promise,
    send() { assert.fail(); },
    sendInteractive: async () => { sends++; return { status: 202, data: { accepted:true, requestId:'q1' } }; },
  } } };
  try {
    const opened = submitHome(el, ctx);
    assert.equal(el.querySelector('.home-echo').textContent, '<img src=x>');
    assert.equal(el.querySelector('.home-echo img'), null);
    assert.match(el.querySelector('[role=status]').textContent, /初始化中/);
    assert.equal(ta.value, '');
    ta.value = 'next';
    assert.equal(await submitHome(el, ctx), false);
    gate.resolve({status:200,data:{sessionId:'test1'}});
    assert.equal(await opened, true);
    assert.equal(takeOpeningDraft('test1'), 'next');
    assert.equal(takeOpeningDraft('test1'), '');
    assert.equal(sends,1);
  } finally { delete globalThis.window; await win.happyDOM.close(); }
});

test('失败后保留草稿并在同一会话重试', async () => {
  const win = new Window(), el = win.document.body;
  el.innerHTML = heroComposerHtml();
  const ta = el.querySelector('textarea');
  ta.value = 'draft';
  el.querySelector('[data-home-send]').disabled = false;
  let created = 0, sent = 0;
  globalThis.window = {__CC:{chatFaces:{
    create:async () => {created++;return {status:200,data:{sessionId:'test2'}};},
    send:async () => ({status:++sent === 1 ? 503 : 200}),
  }}};
  try {
    assert.equal(await submitHome(el, {}), false);
    assert.equal(ta.value,'draft');
    assert.equal(await submitHome(el,{go(){}}),true);
    assert.equal(created,1);
  } finally {delete globalThis.window;await win.happyDOM.close();}
});

test('同一文本多次派发失败只保留一个重试，保留其他内容和附件', () => {
  CHAT.failed = [{text:'other'},{text:'repeat',upload:{}}];
  for (let i=0;i<4;i++) {
    CHAT.pending = [{text:'repeat',requestId:String(i)}];
    failPending(String(i),'503');
  }
  assert.equal(CHAT.failed.length,3);
  assert.equal(CHAT.failed.at(-1).requestId,'3');
});

test('Provider 树允许共享引用，循环引用、失效引用和搜索结果可见', () => {
  const rows = [
    {name:'up',type:'cli',parents:[],managed:true},
    {name:'proxy',type:'proxy',parents:['up','other'],consumers:['codex']},
    {name:'other',type:'docker',parents:['gone']},
    {name:'loop',type:'llm',parents:['loop']},
  ];
  const html = providerTreeHtml(rows,true);
  for (const key of ['循环引用','共享引用','找不到上游','codex','刷新订阅']) assert.ok(html.includes(key));
  const filtered = providerTreeHtml(rows,false,'codex');
  assert.match(filtered,/up/);
  assert.doesNotMatch(filtered,/loop|刷新订阅/);
});
