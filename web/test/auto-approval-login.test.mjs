import test from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom, modalShown } from './helpers/console-dom.mjs';
import { remarkConfirmModal } from '../src/screens/approval-remark.js';
import { render } from '../src/screens/login.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const tick = () => new Promise(resolve => setImmediate(resolve));
async function dialog(t, decision, respond) {
  const { window, app } = consoleDom(t);
  const prompts = [];
  window.__CC = { chatFaces: {
    create: async () => ({status:200, data:{sessionId:'fixture'}}),
    send: async () => { throw Error('unexpected dispatch'); },
    suggestDocument: async (sid, text) => {
      prompts.push(text);
      return {status:200, data:{ok:true}};
    },
    transcript: async () => ({status:200, data:{events:await respond()}}),
  }};
  const result = remarkConfirmModal({ decision, contextText: 'fixture-review' });
  const modal = app.querySelector('.modal');
  await modalShown(modal);
  const el = name => modal.querySelector('[data-' + name + ']');
  return { result, prompts, input:el('ap-remark'), auto:el('ap-remark-llm'),
    manual:el('cc-modal-ok'), cancel:el('cc-modal-cancel'), hint:el('ap-remark-hint') };
}
const reply = () => [
  {type:'assistant/message',data:{content:[{type:'text',text:'  review note  '}]}},
  {type:'turn/end',data:{reason:'completed'}},
];

test('explicit automatic approval submits one complete note through the normal decision path', async t => {
  const d = await dialog(t,'approve',reply);
  assert.equal(d.prompts.length,0);
  assert.equal(d.auto.textContent,'审批通过[自动调用llm]');
  d.auto.click();
  d.auto.click();
  d.manual.click();
  assert.deepEqual(await d.result,{ok:true,note:'review note'});
  assert.equal(d.prompts.length,1);
  assert.match(d.prompts[0], /fixture-review/);
});

test('cancel wins over a later generated approval', async t => {
  let release;
  const pending = new Promise(r => { release = r; });
  const d = await dialog(t,'approve',() => pending);
  d.auto.click();
  await tick();
  d.cancel.click();
  release(reply());
  await tick();
  assert.deepEqual(await d.result,{ok:false,note:''});
});

test('failed generation cannot approve and preserves the manual path', async t => {
  const d = await dialog(t,'approve',() => [...reply().slice(0,1),{type:'turn/end',data:{reason:'error'}}]);
  d.auto.click();
  await tick();
  assert.match(d.hint.textContent,/未提交/);
  assert.equal(d.input.readOnly,false);
  d.input.value='written note';
  d.input.dispatchEvent(new Event('input'));
  assert.equal(d.auto.disabled,true);
  d.manual.click();
  assert.deepEqual(await d.result,{ok:true,note:'written note'});
});

test('rejection remains an editable draft until confirmed', async t => {
  const d = await dialog(t,'reject',reply);
  assert.doesNotMatch(d.auto.textContent,/审批通过/);
  d.auto.click();
  await tick();
  assert.equal(d.input.value,'review note');
  d.input.value='edited';
  d.manual.click();
  assert.deepEqual(await d.result,{ok:true,note:'edited'});
});

test('the portal distinguishes account format errors from directory denial', async t => {
  const { app } = consoleDom(t);
  let status = 400;
  const names = [];
  render(app,{api:{
    authStatus:async()=>({ok:true,data:{portalType:'ldap'}}),
    usersLogin:async name => {names.push(name);return {ok:false,status,data:{error:status===400?'登录名无效':'denied'}};},
  }});
  const el = name => app.querySelector('[data-login-'+name+']');
  for (const [code, name, hint] of [[400,'demo。user',/登录名格式无效/],[401,'demo.user',/账号或密码不匹配/]]) {
    status=code;
    el('pw-user').value=name;
    el('pw').value='fixture-only';
    el('password').dispatchEvent(new Event('submit'));
    await tick();
    assert.equal(names.at(-1),'user/global/'+name);
    assert.match(el('pw-msg').textContent,hint);
    assert.equal(el('pw').value,'');
  }
});
