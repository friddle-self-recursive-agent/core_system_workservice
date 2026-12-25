import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { mapTranscript } from '../src/screens/chat-nodes.js';
import { renderTranscriptBody } from '../src/screens/chat-views.js';
import { renderHeadlessTranscript } from '../src/screens/headless_chat.js';
import { applyIncremental } from '../src/screens/chat-stream.js';
import { CHAT } from '../src/screens/chat-state.js';

const call = (seq, name = 'log.read', turn = 1) => ({
  seq, type: 'tool/call', data: { channel: 'tool', turn, name, callId: 'r' + seq, arguments: JSON.stringify({run:seq,limit:20}) },
});
const result = (seq, text = 'result') => ({
  seq: seq + 1, type: 'tool/result', data: { callId: 'r' + seq, content: [{type:'text', text}] },
});
const pair = (seq, name, turn) => [call(seq, name, turn), result(seq)];
function screen(t) {
  const win = new Window();
  t.after(() => win.happyDOM.close());
  const box = win.document.body;
  box.innerHTML = '<div data-cc-tr><div data-cc-col></div></div>';
  return box;
}

test('a flat conversation folds consecutive calls, keeping counts and details in order', t => {
  const root = screen(t);
  const events = ['run.read', 'context.find', 'log.read', 'log.read', 'log.read', 'event.read', 'log.read', 'context.find']
    .flatMap((name, i) => pair(2*i+1, name));
  root.innerHTML = renderTranscriptBody(mapTranscript(events), { flat:true });
  const group = root.querySelector('.chat-tool-agg');
  assert.equal(root.children.length, 1);
  assert.equal(group.open, false);
  const summary = group.querySelector('summary').textContent;
  assert.match(summary, /8 次工具调用/);
  assert.match(summary, /log\.read ×4/);
  assert.match(summary, /context\.find ×2/);
  assert.doesNotMatch(summary, /limit|result/);
  const tools = group.querySelectorAll('.chat-tool');
  assert.equal(tools.length, 8);
  assert.ok([...tools].every(d => !d.open));
  assert.equal(tools[0].querySelector('.chat-tool-name').textContent, 'run.read');
  assert.equal(tools[2].querySelector('.chat-tool-arg').textContent, '#5');
  assert.match(tools[2].querySelector('.chat-tool-io').textContent, /"limit":20.*result/s);
});

test('live, stopped and failed calls remain visible, with turn and message boundaries intact', t => {
  const root = screen(t);
  const events = [
    ...pair(1), ...pair(3), call(5), result(5,'{"error":"bad input"}'),
    ...pair(7), ...pair(9, 'context.find', 2), call(11), {seq:12,type:'turn/end',data:{turn:2}},
    ...pair(13), {seq:15,type:'assistant/message',data:{content:[{type:'text',text:'message'}]}},
    call(16), result(16,''), call(18),
  ];
  root.innerHTML = renderTranscriptBody(mapTranscript(events), { flat:true });
  assert.equal(root.querySelectorAll('.chat-tool-agg').length, 1);
  assert.deepEqual([...root.children].map(el=>el.dataset.state || el.className),
    ['chat-fold chat-tool-agg','error','ok','ok','stopped','chat-turntail-wrap','ok','chat-msg-ai','ok','running']);
});

test('a growing stream keeps open details and respects an explicit collapse', t => {
  const root = screen(t);
  const initial = {...CHAT};
  t.after(() => Object.assign(CHAT, initial));
  Object.assign(CHAT, {builtin:true, painted:new Set(), lastSeq:0, renderSig:'', pending:[], failed:[]});
  const events = [];
  function append(...more) {
    events.push(...more);
    CHAT.lastNodes = mapTranscript(events);
    applyIncremental(root, CHAT.lastNodes);
  }
  const group = () => root.querySelector('.chat-tool-agg');
  const first = () => root.querySelector('.chat-tool');
  append(...pair(1));
  first().open = true;
  append(...pair(3));
  assert.ok(group().open && first().open);
  append(call(5));
  assert.ok(group().open && first().open);
  group().open = false;
  append(result(5));
  assert.equal(group().open,false);
  assert.equal(first().open,true);
  assert.equal(group().querySelectorAll('.chat-tool').length,3);
});

test('headless call results pair across events and the question stays outside groups', t => {
  const root = screen(t);
  const events = [...pair(1,'<svg onload=alert(1)>'), ...pair(3),
    {seq:5,type:'agent/ask',data:{question:'Confirm?'}}, ...pair(6), ...pair(8)];
  root.innerHTML = renderHeadlessTranscript(events).html;
  assert.equal(root.querySelectorAll('.chat-tool-agg').length, 2);
  assert.ok(root.children[1].matches('.headless-ask'));
  assert.equal(root.querySelector('[onload]'),null);
  assert.equal(root.querySelector('.chat-tool-run'),null);
});

test('host step and nested tool panels keep independent choices on refresh', t => {
  const root = screen(t);
  const initial = {...CHAT};
  t.after(() => Object.assign(CHAT, initial));
  Object.assign(CHAT, {builtin:false, painted:new Set(), lastSeq:0, renderSig:'', pending:[], failed:[]});
  const events = [{seq:1,type:'user/message',data:{source:{kind:'user'},content:[{type:'text',text:'check'}]}}, ...pair(2)];
  applyIncremental(root, mapTranscript(events));
  const panel = () => root.querySelector('.chat-step-tools');
  const step = () => panel().closest('.chat-step');
  assert.equal(step().open, true);
  assert.equal(panel().open, false);
  applyIncremental(root, mapTranscript([...events,...pair(4)]));
  assert.equal(step().open, true);
  assert.equal(panel().open, false);
});
