import test from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { syncQuestion, chatQuestion, waiting } from '../src/screens/chat-ask.js';
import { mapTranscript } from '../src/screens/chat-nodes.js';
const event = {type:'tool/call', seq:1, data:{channel:'chat', name:'ask_user_question', callId:'c1',
  arguments:JSON.stringify({questions:[{id:'q1',question:'部署到哪里？',options:[{label:'预发'}, {label:'测试'}]},
    {id:'q2',question:'验证项 <img>',multiSelect:true,options:[{label:'编译'},{label:'日志'}]}]})}};
test('workflow questions remain in the collaboration inbox', () => {
  assert.equal(chatQuestion([{...event,data:{...event.data,channel:'workflow'}}]),undefined);
  assert.equal(chatQuestion([{...event,data:{...event.data,channel:undefined}}]),undefined);
  assert.equal(chatQuestion([event,{type:'tool/result',data:{callId:'c1',content:'{"answers":[]}'}}]),undefined);
  assert.equal(mapTranscript([event])[0].kind,'assistant');
});
test('ask dialog waits, keeps edits across polls and submits only once', async () => {
  const win = new Window();
  const root=win.document.body;
  root.innerHTML='<div data-cc-composer></div><div data-cc-note></div>';
  let sent=[], refresh=0;
  const render=(events)=>syncQuestion(root,{answerQuestion:async (...args)=>{sent.push(args);return {status:200,data:{resumed:true}}}},events,'s1',()=>refresh++);
  render([event]);
  const dlg=root.querySelector('dialog'), form=dlg.querySelector('form');
  assert.equal(dlg.open,true);
  assert.equal(dlg.querySelector('img'),null);
  await form.onsubmit({preventDefault(){}});
  assert.equal(sent.length,0);
  dlg.querySelector('input[type=radio]').click();
  for (const x of dlg.querySelectorAll('input[type=checkbox]')) x.click();
  dlg.querySelector('[data-aq-custom]').value='补充';
  dlg.close();
  render([event]);
  assert.ok(waiting(root));
  assert.equal(dlg.open,false);
  root.querySelector('button').click();
  await Promise.all([1,2].map(()=>form.onsubmit({preventDefault(){}})));
  assert.deepEqual(sent,[['s1','c1',[{id:'q1',selected:['预发'],custom:'补充'},{id:'q2',selected:['编译','日志']}]]]);
  assert.equal(refresh,1);
  render([event,{type:'user/message',data:{source:{kind:'user-question-reply',callId:'c1'}}}]);
  assert.equal(waiting(root),false);
  assert.equal(root.querySelector('dialog'),null);
  await win.happyDOM.close();
});

test('skip one question, undo without losing input, then continue with a mixed batch', async t => {
  const win = new Window();
  t.after(() => win.happyDOM.close());
  const root = win.document.body;
  root.innerHTML = '<div data-cc-composer></div>';
  const sent = [];
  const faces = { answerQuestion: async (...args) => { sent.push(args); return { status: 200, data: { resumed: true } }; } };
  const render = () => syncQuestion(root, faces, [event], 's1', () => {});
  render();
  const skip = root.querySelector('[data-ask-skip]');
  const input = root.querySelector('[data-aq-custom]');
  input.value = 'temporary';
  skip.click();
  render();
  assert.equal(root.querySelector('[data-ask-inputs]').hidden, true);
  skip.click();
  assert.equal(input.value, 'temporary');
  assert.equal(root.querySelector('[data-ask-inputs]').hidden, false);
  skip.click();
  root.querySelector('input[type=checkbox]').click();
  await root.querySelector('form').onsubmit({ preventDefault() {} });
  assert.deepEqual(sent, [['s1', 'c1', [{ id: 'q1', skipped: true }, { id: 'q2', selected: ['编译'] }]]]);
});

test('skip all works from the dialog and the collapsed reminder, retries safely', async t => {
  const win = new Window();
  t.after(() => win.happyDOM.close());
  const root = win.document.body;
  root.innerHTML = '<div data-cc-composer></div><div data-cc-note></div>';
  const sent = [];
  syncQuestion(root, { answerQuestion: async (sid, call, answers) => {
    sent.push(answers);
    return sent.length === 1 ? { status: 503, error: '稍后重试' } : { status: 200, data: { resumed: true } };
  } }, [event], 's1', () => {});
  root.querySelector('[data-aq-custom]').value = 'do not send';
  const dialog = root.querySelector('dialog');
  await dialog.querySelector('[data-ask-skip-all]').onclick();
  assert.match(dialog.querySelector('[role=alert]').textContent, /稍后重试/);
  root.querySelector('[data-ask-later]').click();
  const skip = root.querySelector('[data-ask-skip-all]');
  await Promise.all([skip.onclick(), skip.onclick()]);
  assert.equal(sent.length, 2);
  for (const answers of sent) assert.deepEqual(answers, [{ id: 'q1', skipped: true }, { id: 'q2', skipped: true }]);
  assert.equal(dialog.open, false);
  assert.match(root.querySelector('[data-cc-note]').textContent, /已忽略/);
});

test('ignore resumes a single question immediately without an answer or user bubble', async t => {
  const win = new Window();
  t.after(() => win.happyDOM.close());
  const root = win.document.body;
  root.innerHTML = '<div data-cc-composer></div><div data-cc-note></div>';
  const single = { ...event, data: { ...event.data, arguments: JSON.stringify({questions:[{id:'q',question:'请选择'}]}) } };
  const sent = [];
  syncQuestion(root, { answerQuestion: async (...args) => {
    sent.push(args);
    return {status:200, data:{resumed:true}};
  } }, [single], 's1', () => {});
  const dialog = root.querySelector('dialog');
  const ignore = dialog.querySelector('[data-ask-skip-all]');
  assert.equal(ignore.textContent.trim(), '忽略');
  assert.equal(dialog.querySelector('[data-ask-skip]'), null);
  dialog.querySelector('[data-aq-custom]').value = 'unsent';
  await ignore.onclick();
  assert.deepEqual(sent, [['s1','c1',[{id:'q', skipped:true}]]]);
  assert.equal(dialog.open, false);
  const legacy = {type:'user/message', data:{source:{kind:'user-question-reply',outcome:'skipped'},answerSummary:'empty'}};
  assert.equal(mapTranscript([legacy]).some(n => n.kind === 'user'), false);
});
