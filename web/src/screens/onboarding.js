import { profileList } from './model-discovery.js';
import { btn } from '../ui/kit.js';
import { esc } from '../core/format.js';
import { bubble, composer, guideMark } from './guide.js';

const presets = {
  deepseek: ['DeepSeek','https://api.deepseek.com/v1','deepseek-chat'],
  dashscope: ['阿里云百炼 · 北京','https://dashscope.aliyuncs.com/compatible-mode/v1','qwen-plus'],
  international: ['阿里云百炼 · 新加坡','https://dashscope-intl.aliyuncs.com/compatible-mode/v1','qwen-plus'],
  openai: ['OpenAI','https://api.openai.com/v1','gpt-4.1-mini'],
  gemini: ['Google Gemini','https://generativelanguage.googleapis.com/v1beta/openai',''],
  groq: ['Groq','https://api.groq.com/openai/v1',''],
  mistral: ['Mistral AI','https://api.mistral.ai/v1',''],
  openrouter: ['OpenRouter','https://openrouter.ai/api/v1',''],
  hunyuan: ['腾讯云混元','https://api.hunyuan.cloud.tencent.com/v1','hunyuan-turbos-latest'],
  custom: ['自定义 · OpenAI 兼容','',''],
};
const decisions = {aliyun:'阿里云 System One',typesafe:'TypeSafe 兼容服务'};
const steps = ['连接对话模型','默认使用哪个 Agent？','选择决策服务','初始化 Scheme'];
const roles = {workflow:'Workflow',plugin:'插件',component:'组件'};
const status = {pending:'等待中',running:'安装中',failed:'失败',done:'已完成'};
const options=(entries,value)=>Object.entries(entries).map(([id,label])=>`<option value="${id}"${value===id?' selected':''}>${esc(Array.isArray(label)?label[0]:label)}</option>`).join('');
const button=(action,label,primary=false)=>btn(label,{variant:primary?'primary':'secondary',sm:false,attrs:`data-do="${esc(action)}"`});
const next=(label,attrs='')=>btn(label,{type:'submit',variant:'primary',sm:false,attrs});
const password=(name='apiKey')=>`<label>API Key<input class="inp" name="${name}" type="password" required autocomplete="new-password" placeholder="输入 API Key"></label>`;
const notice='<p class="fg-notice" role="alert" hidden></p>';
const fresh=(providers)=>({channel:'deepseek',baseUrl:providers.deepseek[1],model:providers.deepseek[2],apiKey:'',kind:'aliyun',address:'',key:'',models:[]});

export function render(el,ctx) {
  const providers={...presets};
  let config, state={}, plan={}, stage='goal', goal='', scale='', chosen=new Set(), timer;
  let pending=false, stopped=false, step=0, skipped=false, existing=false;
  el.innerHTML=`<section class="fg-page">
    <header class="fg-top"><h1>设置向导</h1><div><a href="#/guide">使用指南</a>${button('open','模型设置')}</div></header>
    <div class="fg-feed" role="log"><p>正在读取配置…</p></div><div class="fg-bottom"></div>
    <dialog class="fg-dialog" aria-labelledby="fg-dialog-title"></dialog></section>`;
  const dialog=el.querySelector('dialog');
  const feed=el.querySelector('.fg-feed');
  const bottom=el.querySelector('.fg-bottom');
  const active=()=>!stopped&&!ctx.signal?.aborted;
  const request=async(body)=>{
    const r=await ctx.api.request('v1/chat/guide/setup',{...(body?{method:'POST',body}:{}),timeout:105000,signal:ctx.signal});
    if(!r?.ok) throw new Error(r?.error || '暂时无法连接，请重试');
    return r.data;
  };
  function showError(msg){
    const node=(dialog.open?dialog:el).querySelector('.fg-notice');
    if(node){node.hidden=false;node.textContent=msg;node.scrollIntoView?.({block:'nearest'});}
  }
  async function waitFor(fn,label){
    if(pending)return;
    pending=true;
    const area=dialog.open?dialog:el;
    const waiting=area.querySelector('.fg-notice');
    if(waiting){waiting.hidden=false;waiting.textContent=label;waiting.classList.add('fg-progress');}
    const controls=[...area.querySelectorAll('button:not(:disabled),input:not(:disabled),select:not(:disabled)')];
    controls.forEach(c=>c.disabled=true);
    let error='';
    try{await fn();}catch(e){error=e.message||'操作未完成，请重试';}
    finally{
      controls.forEach(c=>c.disabled=false);
      pending=false;
      if(waiting){waiting.hidden=true;waiting.classList.remove('fg-progress');}
      if(error&&active())showError(error);
    }
  }
  function close(){
    if(dialog.open)dialog.close();
    config=null;
    dialog.replaceChildren();
    try{sessionStorage.setItem('setupDismissed','1');}catch{}
    el.querySelector('[data-do="open"]')?.focus({preventScroll:true});
  }
  function open(){
    if(dialog.open)return;
    for(const p of state.modelProfiles||[]){
      if(p.installed&&['glm','magpie'].includes(p.id)) providers[p.id]=[p.title,'',''];
    }
    config=fresh(providers);config.agent=state.agent||'dsh';existing=!!state.model;step=0;skipped=false;
    drawDialog();
    if(!dialog.open)dialog.showModal();
    focusStep();
  }
  function focusStep(){
    dialog.querySelector('h2')?.focus({preventScroll:true});
  }
  function providerFields(){
    const channels=state.model?{saved:'沿用当前模型 · '+state.model,...providers}:providers;
    const selector=`<label>模型提供商<select class="inp" name="channel">${options(channels,existing?'saved':config.channel)}</select></label>`;
    if(existing)return selector+'<small>已保存 API Key，无需重复填写。选择其他提供商可重新配置。</small>';
    return `${selector}
      ${password()}
      ${profileList(state.modelProfiles)}
      ${['custom','glm','magpie'].includes(config.channel)?`<label>Host 地址<input class="inp" type="url" name="baseUrl" placeholder="https://example.com/v1" value="${esc(config.baseUrl)}" required></label>`:''}
      <label>对话模型<div class="fg-inline"><input class="inp" name="model" list="fg-models" value="${esc(config.model)}" placeholder="选择或手动输入模型名称" autocomplete="off">${button('models','获取模型')}</div></label>
      <datalist id="fg-models">${config.models.map(m=>`<option value="${esc(m)}"></option>`).join('')}</datalist>
      ${config.models.length?`<label>可用模型 · ${config.models.length} 个<select class="inp" name="pick"><option value="">从列表选择</option>${config.models.map(m=>`<option${config.model===m?' selected':''}>${esc(m)}</option>`).join('')}</select></label>`:''}
      `;
  }
  function agentFields(){
    const agents=state.agents?.length?state.agents:[{id:'dsh',title:'DSH'}];
    return `<fieldset class="fg-agents"><legend class="visually-hidden">默认执行 Agent</legend>
      ${agents.map(agent=>`<label>
        <input type="radio" name="agent" value="${esc(agent.id)}" ${state.modelProfiles && !agent.bound && agent.id!=='dsh'?'disabled':''} ${config.agent===agent.id?'checked':''}>
        <span>${esc(agent.title)}${agent.id==='dsh'?'<em>默认</em>':''}
        <small>${agent.id==='dsh'?'内置执行方式':agent.bound?'已绑定执行账号':agent.registered?'已登记，需绑定执行账号':'需接入连接器和执行账号'}</small></span>
      </label>`).join('')}</fieldset>`;
  }
  function agentTitle(){
    return state.agents?.find(a=>a.id===config.agent)?.title||'DSH';
  }
  function drawDialog(){
    const body=step===0?providerFields():step===1?agentFields():step===2?`
        <label>JEV 决策服务<select class="inp" name="kind">${options(decisions,config.kind)}</select></label>
        <label>完整 API 地址<input class="inp" type="url" name="address" required value="${esc(config.address)}" placeholder="${config.kind==='aliyun'?'https://工作空间.地域.maas.aliyuncs.com/compatible-mode/v1/systemone':'https://example.com/systemone'}"></label>
        ${password('key')}`:`<dl class="fg-summary">
          <dt>对话模型</dt><dd>${esc(existing?state.model:config.model)}</dd>
          <dt>提供商</dt><dd>${existing?'沿用当前配置':esc(providers[config.channel][0])}</dd>
          <dt>默认 Agent</dt><dd>${esc(agentTitle())}</dd>
          <dt>JEV</dt><dd>${skipped?'跳过，保留原设置':decisions[config.kind]}</dd>
          <dt>Scheme</dt><dd>保留已有文件，缺失时创建</dd></dl>`;
    const hints=['选择提供商，填写 API Key，然后获取或输入模型名称。','新会话默认绑定此 Agent。CLI 执行需要独立授权，已有会话和显式绑定不变。','可选。JEV 帮助识别意图，自动选择会话模式。','确认后保存全局配置，进入安装对话。此时还不会安装组件。'];
    dialog.innerHTML=`<form class="fg-form">
      <div class="fg-step"><span>初始设置　${step+1} / 4</span>${btn('×',{variant:'ghost',attrs:'data-do="close" aria-label="关闭设置"'})}</div>
      <div class="fg-meter" aria-hidden="true">${steps.map((_,i)=>`<i class="${i<=step?'on':''}"></i>`).join('')}</div>
      <h2 id="fg-dialog-title" tabindex="-1">${steps[step]}</h2><p>${hints[step]}</p>
      <div class="fg-fields">${body}</div>${notice}
      <footer>${step?button('back','上一步'):button('close','稍后设置')}<span></span>
        ${step===2?button('skip','跳过'):''}${next(step===3?'初始化并继续':step===1?'继续':'验证并继续')}</footer>
    </form>`;
    // Never put secrets in markup, storage or a URL.
    for(const name of ['apiKey','key']){
      const input=dialog.querySelector('input[name="'+name+'"]');
      if(input)input.value=config[name];
    }
    if(dialog.open)focusStep();
  }
  dialog.addEventListener('cancel',e=>{e.preventDefault();if(!pending)close();});
  dialog.addEventListener('click',e=>{
    if(e.target!==dialog||pending)return;
    const r=dialog.getBoundingClientRect();
    if(e.clientX<r.left||e.clientX>r.right||e.clientY<r.top||e.clientY>r.bottom)close();
  });
  dialog.addEventListener('input',({target:t})=>{
    if(t.nodeName!=='INPUT'||t.type==='radio'&&!t.checked)return;
    config[t.name]=t.value;
    if(t.name==='apiKey'||t.name==='baseUrl'){
      config.models=[];
      dialog.querySelector('datalist')?.replaceChildren();
      dialog.querySelector('[name="pick"]')?.closest('label').remove();
    }
  });
  dialog.addEventListener('change',({target:t})=>{
    if(t.name==='channel'){
      existing=t.value==='saved';
      if(existing){config.apiKey='';config.models=[];drawDialog();return;}
      config={...config,channel:t.value,apiKey:'',models:[],baseUrl:providers[t.value][1],model:providers[t.value][2]};
      drawDialog();
    }else if(t.name==='kind'){
      config.kind=t.value;config.address='';config.key='';drawDialog();
    }else if(t.name==='pick'&&t.value){
      config.model=t.value;dialog.querySelector('[name="model"]').value=t.value;
    }
  });
  const provider=()=>existing?{}:{...(['deepseek','glm','magpie'].includes(config.channel)?{profile:config.channel}:{}),baseUrl:config.baseUrl,model:config.model,apiKey:config.apiKey};
  const decision=()=>({kind:config.kind,address:config.address,key:config.key});
  dialog.addEventListener('submit',e=>{
    e.preventDefault();
    const data=new FormData(e.target);
    for(const key of ['apiKey','key','baseUrl','address','model'])if(data.has(key))config[key]=String(data.get(key)).trim();
    if(step===1){config.agent=data.get('agent');if(!config.agent){showError('请选择已绑定的执行 Agent');return;}step=2;drawDialog();return;}
    void waitFor(async()=>{
      if(step===0){
        if(!existing&&!config.model)throw new Error('请先获取或输入模型名称。');
        await request({action:'check',existing,provider:provider()});
        if(active()){step=1;drawDialog();}
      }else if(step===2){
        await request({action:'decision',decision:decision()});
        if(active()){skipped=false;step=3;drawDialog();}
      }else{
        const r=await request({action:'initialize',existing,agent:config.agent,provider:provider(),decision:skipped?{}:decision()});
        if(!active())return;
        state.model=r.model;state.agent=r.agent;state.ready=true;close();
        if(!plan.stage||plan.stage==='done')reset();
        else drawChat();
      }
    },step===3?'正在验证并初始化 Scheme…':'正在验证连接…');
  });

  function reset(){
    plan={};stage='goal';goal='';scale='';chosen=new Set();drawChat();
  }
  const replies = xs=>`<div class="fg-topics">${xs.map(s=>`<button type="button" class="btn btn-secondary" data-reply="${esc(s)}">${esc(s)}</button>`).join('')}</div>`;
  function selection(){
    return Object.entries(roles).map(([type,title])=>{
      const rows=plan.items.filter(i=>i.type===type);
      return rows.length?`<fieldset class="fg-group"><legend>${title}</legend>${rows.map(i=>`<label class="fg-option">
        <input type="checkbox" name="item" value="${esc(i.name)}" ${i.blocked?'disabled':''} ${chosen.has(i.name)?'checked':''}>
        <span><strong>${esc(i.name)}</strong>${i.recommended?'<em>推荐</em>':''}<small>${esc(i.description)}</small>${i.blocked?`<small>${esc(i.blocked)}</small>`:''}</span>
        </label>`).join('')}</fieldset>`:'';
    }).join('');
  }
  function drawChat(){
    clearTimeout(timer);
    el.querySelector('[data-do="open"]').disabled=stage==='installing';
    let html='',actions='';
    const greet='你想要做什么？';
    const askScale='大概多大规模？可以告诉我人数、仓库或服务数量。';
    if(!state.ready){
      html=`<div class="fg-welcome">${guideMark}<h2>从一个对话模型开始</h2><p>连接模型，初始化 Scheme，再按你的目标选择工作流和插件。</p>${button('open','开始设置',true)}<div class="fg-links"><a href="#/guide">先看使用指南</a><a href="#/chat/guide">导入已有项目</a></div></div>`;
    }else{
      html=bubble(greet)+(goal?bubble(goal,true)+bubble(askScale):'')+(scale?bubble(scale,true):'');
      if(stage==='goal'||stage==='scale'){
        html+=stage==='goal'?replies(['每天检查网站是否可用','自动跟进 GitHub Issue','搭建发布流程']):replies(['个人 · 1 个仓库','小团队 · 5 个服务','多团队 · 20 个服务以上']);
        actions=composer(stage==='goal'?'说说你想完成的事…':'告诉我团队或项目规模…')+
          `<small>只描述需求。凭据会在安装前单独填写。</small><div class="fg-links"><a href="#/chat/guide">项目导入</a><a href="#/setup/components">组件管理</a></div>`;
      }else{
        html+=bubble(plan.summary);
        if(stage==='review'){
          html+=selection();
          actions=`<div class="fg-actions">${button('reset','重新描述')}${button('plan','查看安装计划',true)}</div>`;
        }else{
          const selected=plan.items.filter(i=>chosen.has(i.name));
          html+=`<section class="fg-plan"><h2>安装计划 · ${selected.length} 项</h2><ol>${selected.map(i=>`<li><strong>${esc(i.name)}</strong> · ${roles[i.type]} ${status[i.status]||''}${i.error?`<small>${esc(i.error)}</small>`:''}</li>`).join('')}</ol>
            <p>依次安装。已有对象保留，新增 Workflow 默认关闭，启用前请检查连接和触发条件。</p></section>`;
          if(stage==='plan'||stage==='failed'){
            const fields=selected.filter(i=>i.status!=='done').flatMap(i=>i.fields||[]);
            html+=`<form id="fg-install" class="fg-fields">${fields.length?'<p>以下信息仅用于所选插件，不会提交到对话。</p>':''}
              ${fields.map(f=>`<label>${esc(f.title)}<input class="inp" required name="${esc(f.id)}" type="${f.secret?'password':f.id==='user'?'email':'text'}" autocomplete="off"></label>`).join('')}</form>`;
            actions=`<div class="fg-actions">${stage==='plan'?button('edit','修改选择'):button('reset','重新规划')}${next(stage==='failed'?'重试未完成项':'确认并自动安装','form="fg-install"')}</div>`;
          }else if(stage==='done'){
            html+=bubble('安装完成。可以查看 Workflow，或继续了解如何运行。');
            actions=`<div class="fg-links">${button('reset','新建计划')}<a href="#/workflow-design">查看 Workflow</a><a href="#/guide">使用指南</a></div>`;
          }else{
            actions='<p>正在安装，可离开页面，稍后回来查看结果。</p>';
            timer=setTimeout(()=>load(false),2500);
          }
        }
      }
    }
    feed.innerHTML=html;
    bottom.innerHTML=notice+actions;
    if(stage!=='review')feed.scrollTop=feed.scrollHeight;
    else feed.querySelector('.fg-bubble:last-of-type')?.scrollIntoView?.({block:'start'});
  }

  async function load(first){
    try{
      const result=await request();
      if(!active())return;
      state=result;
      plan=state.plan||{};
      stage=plan.stage||'goal';goal=plan.goal||'';scale=plan.scale||'';
      chosen=new Set((plan.items||[]).filter(i=>stage==='review'?i.recommended:i.selected).map(i=>i.name));
      drawChat();
      let dismissed=false;
      try{dismissed=sessionStorage.getItem('setupDismissed')==='1';}catch{}
      if(first&&!dismissed&&(!state.ready||!plan.stage))open();
    }catch(e){
      if(!active())return;
      feed.innerHTML=`<div class="fg-welcome"><h2>暂时无法读取设置</h2><p>${esc(e.message)}</p>${button('retry','重试')}<a href="#/guide">查看使用指南</a></div>`;
      if(!first)timer=setTimeout(()=>load(false),5000);
    }
  }
  function reply(text){
    if(pending||!text.trim())return;
    if(stage==='goal'){goal=text.trim();stage='scale';drawChat();return;}
    if(stage!=='scale')return;
    void waitFor(async()=>{
      const res=await request({action:'recommend',goal,scale:text.trim()});
      if(!active())return;
      scale=text.trim();plan=res;stage='review';
      chosen=new Set(plan.items.filter(i=>i.recommended).map(i=>i.name));
      drawChat();
    },'正在读取 fio_market 并生成建议…');
  }
  function click(e){
    if(pending)return;
    const b=e.target.closest('button');
    if(!b)return;
    if(b.dataset.reply){reply(b.dataset.reply);return;}
    switch(b.dataset.do){
      case 'open':if(stage!=='installing')open();break;
      case 'close':close();break;
      case 'retry':void load(true);break;
      case 'back':step--;drawDialog();break;
      case 'skip':skipped=true;config.key='';step=3;drawDialog();break;
      case 'models':
        void waitFor(async()=>{
          config.apiKey=dialog.querySelector('[name="apiKey"]').value.trim();
          const r=await request({action:'models',provider:provider()});
          if(!active())return;
          config.models=r.models;
          if(!config.models.includes(config.model))config.model=config.models[0];
          drawDialog();dialog.querySelector('[name="pick"]').focus();
        },'正在获取模型…');
        break;
      case 'reset': reset();break;
      case 'edit':stage='review';drawChat();break;
      case 'plan':
        if(!chosen.size){showError('请至少选择一项。');break;}
        stage='plan';drawChat();break;
    }
  }
  el.addEventListener('click',click);
  feed.addEventListener('change',({target:t})=>{
    if(t.name==='item')t.checked?chosen.add(t.value):chosen.delete(t.value);
  });
  bottom.addEventListener('submit',e=>{e.preventDefault();reply(e.target.elements.text.value);});
  feed.addEventListener('submit',e=>{
    e.preventDefault();
    const answers=Object.fromEntries(new FormData(e.target));
    void waitFor(async()=>{
      const result=await request({action:'install',revision:plan.revision,selected:[...chosen],answers});
      if(active()){plan=result;stage=result.stage;drawChat();}
    },'正在提交安装计划…');
  });
  void load(true);
  return ()=>{stopped=true;clearTimeout(timer);config=null;el.removeEventListener('click',click);if(dialog.open)dialog.close();};
}
