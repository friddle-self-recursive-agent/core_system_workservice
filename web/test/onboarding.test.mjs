import test from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { render as guide, findLesson } from '../src/screens/guide.js';
import { render as setup } from '../src/screens/onboarding.js';

const flush = () => new Promise(resolve => setTimeout(resolve, 0));
function page(t) {
  const win = new Window();
  t.after(() => win.close());
  return win.document.body;
}

test('教学入口主动提问，示例不会提交任何操作，文档和运行页面可以直接打开', t => {
  const el = page(t);
  guide(el, {api:{request:()=>assert.fail('clicking a lesson must be local')}});
  assert.equal(el.querySelectorAll('[data-lesson]').length,4);
  el.querySelector('[data-lesson="concepts"]').click();
  assert.match(el.innerText,/Scheme/);
  assert.ok(el.querySelector('a[href$="scheme.md"]'));
  el.querySelector('[data-lesson="workflow"]').click();
  el.querySelector('[data-lesson="runs"]').click();
  assert.ok(el.querySelector('a[href="#/wf/simple-shot"]'));
  assert.equal(findLesson('查看 Workflow 运行记录'),'runs');
  assert.equal(findLesson('运行失败了'),'debug');
});

test('关闭设置后清空凭据，重开从提供商开始', async t => {
  const el=page(t);
  const cleanup=setup(el,{api:{request:async()=>({ok:true,data:{ready:false,plan:{}}})}});
  await flush();
  assert.equal(el.querySelector('dialog').open,true);
  const key=el.querySelector('[name="apiKey"]');
  key.value='example-key';
  key.dispatchEvent(new el.ownerDocument.defaultView.Event('input',{bubbles:true}));
  assert.ok(!el.innerHTML.includes('example-key'));
  el.querySelector('[data-do="close"]').click();
  assert.equal(el.querySelector('dialog').open,false);
  el.querySelector('[data-do="open"]').click();
  assert.equal(el.querySelector('[name="apiKey"]').value,'');
  cleanup();
});

test('重载仅显示选择项，凭据表单在安装确认前才出现',async t=>{
  const el=page(t);
  const plan={stage:'review',goal:'巡检',scale:'2',summary:'<script>unsafe()</script>',items:[
    {name:'connectops-gh',type:'plugin',recommended:true,fields:[{id:'github',title:'GitHub 访问令牌',secret:true}]},
    {name:'nginx',type:'component',blocked:'Docker 未就绪'},
  ]};
  const cleanup=setup(el,{api:{request:async()=>({ok:true,data:{ready:true,model:'demo',plan}})}});
  await flush();
  assert.equal(el.querySelector('dialog').open,false);
  assert.equal(el.querySelector('script'),null);
  assert.equal(el.querySelector('[name="github"]'),null);
  assert.equal(el.querySelector('[value="nginx"]').disabled,true);
  el.querySelector('[data-do="plan"]').click();
  assert.equal(el.querySelector('[name="github"]').type,'password');
  assert.ok(!el.querySelector('.fg-plan').innerText.includes('nginx'));
  cleanup();
});

test('默认下拉包含海外渠道，仅自定义出现 Host，先验证 Key 再选默认 Agent',async t=>{
  const el=page(t);
  const win=el.ownerDocument.defaultView;
  const old=globalThis.FormData;
  globalThis.FormData=win.FormData;
  t.after(()=>{globalThis.FormData=old;});
  const req=[];
  const agents=[{id:'dsh',title:'DSH'},{id:'codex',title:'Codex',registered:true}];
  const cleanup=setup(el,{api:{request:async(_,o)=>{
    if(o.body)req.push(o.body);
    return {ok:true,data:{model:'demo',agent:'dsh',agents,ready:true,plan:{}}};
  }}});
  await flush();
  const q=s=>el.querySelector(s);
  if(!q('dialog').open) q('[data-do="open"]').click();
  const change=id=>{const select=q('[name="channel"]');select.value=id;select.dispatchEvent(new win.Event('change',{bubbles:true}));};
  for(const name of ['openai','gemini','groq','openrouter','mistral']){
    assert.ok(q('[value="'+name+'"]'));
    change(name);
    assert.ok(!q('[name="baseUrl"]'));
    assert.ok(q('[name="apiKey"]'));
  }
  change('custom');
  assert.ok(q('[name="baseUrl"]'));
  change('openai');
  assert.ok(!q('[name="baseUrl"]'));
  q('[name="apiKey"]').value='example-key';
  const submit=()=>q('dialog form').dispatchEvent(new win.Event('submit',{bubbles:true,cancelable:true}));
  submit();await flush();
  assert.equal(req[0].action,'check');
  assert.equal(req[0].provider.baseUrl,'https://api.openai.com/v1');
  assert.equal(q('[name="agent"]:checked').value,'dsh');
  q('[value="codex"]').click();
  submit();await flush();
  q('[data-do="skip"]').click();
  assert.match(q('.fg-summary').innerText,/Codex/);
  submit();await flush();
  assert.equal(req.at(-1).agent,'codex');
  assert.equal(req.at(-1).action,'initialize');
  cleanup();
});
