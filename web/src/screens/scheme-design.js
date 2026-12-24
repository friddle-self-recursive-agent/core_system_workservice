import yaml from 'js-yaml';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listPagerHtml, listQuery, listRoute, listStateOf } from '../core/paged-list.js';
import { objRoute, screenHead } from '../render/chips.js';
import { effectiveHtml, policyLink, savePolicy } from './session-policy.js';

const tabs = new Map([['chat',['Chat 设计','ChatMode','ChatModeScheme','Chat规则']],['agent',['Agent 配置','Agent','Agent','Agent规则']],
  ['session',['会话共用','SessionScheme','SessionScheme','会话方案']],['work',['工作设计','AgentWorkScheme','AgentWorkScheme','AgentWork规则']],['rule',['规则设计','RuleScheme','RuleScheme','Rule规则']],['memory',['记忆系统','MemoryScheme','MemoryScheme','Memory规则']]]);
const t = (key) => esc(tr(key));
function link(route,label,primary=false) {
  return '<a class="btn ' + (primary ? 'btn-primary' : 'btn-chip') + ' sm" href="#/' + esc(route) + '">' + t(label) + '</a>';
}
function importControls(doc, choices) {
  if (!['ChatModeScheme', 'AgentWorkScheme','SessionScheme','ChatScheme','WorkScheme'].includes(doc.kind)) return '';
  const refs = doc.spec.imports || [];
  const common = doc.kind==='SessionScheme';
  const session=doc.spec.sessionSchemeRef || refs.find(r=>r.startsWith('SessionScheme/')) || '';
  const memory = doc.spec.memoryModeRef || refs.find(r => r.startsWith('MemoryScheme/') || r.startsWith('MemoryMode/')) || '';
  const managed = (kind) => [...new Set([kind + '/global/default', ...choices.filter(o =>
    o.kind === kind && (o.scope === 'global' || o.scope === doc.metadata.scope)
  ).map(o => [kind, o.scope, o.name].join('/')), ...refs.filter(r => r.startsWith(kind + '/'))])];
  const memoryChoices = [...new Set([...managed('MemoryScheme'),'MemoryScheme/global/full',...choices.filter(o=>o.kind==='MemoryMode'&&(o.scope==='global'||o.scope===doc.metadata.scope)).map(o=>[o.kind,o.scope,o.name].join('/')),memory].filter(Boolean))];
  const sessionChoices=[...new Set([...managed('SessionScheme'),session].filter(Boolean))];
  const ruleChoices = managed('RuleScheme');
  const options = (kind) => kind === 'MemoryScheme' ? memoryChoices : ruleChoices;
  const inherited=['ChatModeScheme','AgentWorkScheme'].includes(doc.kind)&&!memory;
  const binding=common?'':'<label>'+t('共用会话方案')+'<select class="inp" data-session-ref><option value="">'+t('使用默认设置')+'</option>'+sessionChoices.map(r=>'<option'+(r===session?' selected':'')+'>'+esc(r)+'</option>').join('')+'</select></label>';
  return binding+'<label'+(inherited?' hidden':'')+'>' + t('导入记忆方案') + '<select class="inp" data-memory-ref><option value="">' +
    t('未导入') + '</option>' + options('MemoryScheme').map(r => '<option' + (r===memory?' selected':'')+'>'+esc(r)+'</option>').join('') +
    '</select></label><div><b>' + t('导入规则方案') + '</b>' + options('RuleScheme').map(r =>
    '<label><input type="checkbox" data-rule-ref value="'+esc(r)+'"'+(refs.includes(r)?' checked':'')+'> '+esc(r)+'</label>').join('') +
    '</div><script type="application/json" data-managed-imports>' + JSON.stringify([...memoryChoices, ...ruleChoices, ...sessionChoices]).replaceAll('<','\\u003c') + '</script>';
}
function editor(doc,content,choices) {
  const controls=importControls(doc,choices);
  return '<details class="policy-editor"><summary>' + t('编辑或另存方案') + '</summary><form>'+(controls?'<div class="scheme-imports">'+controls+'</div>':'')+'<textarea class="inp mono" rows="15" aria-label="' + esc(doc.kind) + '">' +
    esc(content) + '</textarea><button class="btn btn-primary sm">' + t('预检并保存') + '</button> <span role="status"></span></form></details>';
}
export async function render(el,ctx) {
  const state=listStateOf();
  const tab=tabs.has(state.tab) ? state.tab : 'chat';
  const [,baseKind,baseScheme,schemeTitle]=tabs.get(tab);
  const legacy={chat:'ChatScheme',work:'WorkScheme'}[tab];
  const scheme=legacy&&state.ref?.startsWith(legacy+'/')?legacy:baseScheme;
  const kind=tab==='work'?scheme:baseKind;
  const route='agent-design';
  const filters={tab,cursor:state.cursor,ref:state.ref};
  const from=listRoute(route,filters);
  const actions=link('builtins','内置方案与版本')+link('chatlist?tab=chat','会话列表');
  el.innerHTML='<div class="view-inner workspace-page agent-design">' + screenHead(tr('Agent 设计'),'',actions) +
    '<nav class="settings-tabs">' + Array.from(tabs,([id,[label]]) => '<a class="btn btn-chip sm' + (tab===id ? ' active' : '') + '" href="#/agent-design?tab=' + id + '"' +
      (tab===id ? ' aria-current="page"' : '') + '>' + t(label) + '</a>').join('') + '</nav><div data-policy-view>' + t('读取中…') + '</div></div>';
  const host=el.querySelector('[data-policy-view]');
  const ref=state.ref?.startsWith(scheme + '/') ? state.ref : scheme+'/global/default';
  const pieces=ref.split('/');
  const scope=pieces.slice(1,-1).join('/');
  const name=pieces.at(-1);
  const request=(path)=>ctx.api.request(path,{signal:ctx.signal});
  const list=(k,cursor)=>request(listQuery('v1/objects/'+k,{cursor},50));
  try {
    const canImport=['chat','work','session'].includes(tab);
    const [response,config,read,schemes,memories,rules,sessions,old,memoryModes]=await Promise.all([list(kind,state.cursor),
      request(listQuery('v1/session-policy',{scope,ref:['chat','work','session'].includes(tab)?ref:undefined})),
      tab!=='agent' && ctx.api.object(scheme,scope,name,{editor:true,signal:ctx.signal}),['agent','chat'].includes(tab)&&list('ChatModeScheme'),
      canImport&&list('MemoryScheme'),canImport&&list('RuleScheme'),canImport&&tab!=='session'&&list('SessionScheme'),
      legacy&&list(tab==='chat'?legacy:scheme===legacy?baseScheme:legacy),canImport&&list('MemoryMode')]);
    const importsForEditor=[memories,rules,sessions,memoryModes].flatMap(r=>r?.data?.items||r?.data?.objects||[]);
    if (!host.isConnected || ctx.signal?.aborted) return;
    const builtin=scheme+'/global/default';
    const rows=response.data?.items || response.data?.objects || [];
    const choices=tab==='chat' ? schemes?.data?.objects || schemes?.data?.items || [] : rows;
    const otherRefs=(old?.data?.items||old?.data?.objects||[]).map(r=>[tab==='chat'?legacy:scheme===legacy?baseScheme:legacy,r.scope,r.name].join('/'));
    const refs=Array.from(new Set([builtin,...choices.map((r)=>[tab==='chat'?baseScheme:scheme,r.scope,r.name].join('/')),...otherRefs,ref]));
    const meta={scope,name};
    const doc=read?.ok ? yaml.load(read.data.content) : read?.status===404 && ref===builtin && config.ok ?
      {apiVersion:'core/v1',kind:scheme,metadata:meta,spec:config.data.defaults[scheme]} : null;
    const content=read?.ok ? read.data.content : yaml.dump(doc);
    const docRef='DesignDoc/cored-builtin/concepts/'+scheme.toLowerCase()+'.md';
    const chatRefs=Array.from(new Set(['ChatModeScheme/global/default',...(schemes?.data?.items||[]).map((o)=>['ChatModeScheme',o.scope,o.name].join('/'))]));
    const selector=tab==='agent' ? '<label>'+t('新会话使用的 ChatModeScheme')+' <select class="inp" data-session-scheme>'+chatRefs.map((r)=>'<option>'+esc(r)+'</option>').join('')+'</select></label>' : '<select class="inp" aria-label="'+t('选择方案')+'" data-policy-ref>' +
      refs.map((r)=>'<option'+(r===ref?' selected':'')+'>'+esc(r)+'</option>').join('') + '</select>';
    const preview=tab==='agent'?'':!config.ok?'<p role="alert">'+esc(config.data?.error || tr('设置暂不可读'))+'</p>':
      ['chat','work','session'].includes(tab) ? effectiveHtml(config.data.effective) : doc ? '<pre>'+esc(content)+'</pre>' : '';
    const tools=tab==='chat' && config.ok ? '<button class="btn btn-primary sm" data-open-session="">'+t('使用此方案开始对话')+'</button>' : tab==='memory'?link('system/memory','快速编辑'):tab==='work'?link('workflow-design','Workflow 设计'):'';
    const items=rows.map(({scope,name})=>{
      const detail=objRoute(kind,scope,name);
      const start=tab==='agent'?'<button class="btn btn-primary sm" data-open-session="'+esc([kind,scope,name].join('/'))+'">'+t('开始 Session')+'</button>':'';
      return '<li class="workspace-list-row"><div><b>'+esc(name)+'</b><div class="small faint">'+esc(scope)+'</div></div><div class="workspace-row-actions">'+
        link(listRoute(detail,{from}),'查看 Scheme')+(tab==='chat'&&scope==='global'&&name.startsWith('chat-mode-')?link(listRoute('builtins',{ref:[kind,scope,name].join('/')}),'版本与还原'):'')+link(listRoute(detail+'/edit',{from}),'编辑')+start+'</div></li>';
    }).join('');
    host.innerHTML='<section class="workspace-surface scheme-design-section"><div class="scheme-toolbar"><b>' +
      t(schemeTitle)+'</b>'+selector+tools+(read?.data?.builtin?link(listRoute('builtins',{ref}),'版本与还原'):'')+policyLink(docRef,tr('设计文档'))+'</div>'+preview+
      (doc&&read?.data?.editable!==false?editor(doc,content,importsForEditor):'')+'</section>' +
      '<section class="workspace-surface scheme-design-section"><h2>'+esc(kind)+'</h2>' +
      (response.ok ? items ? '<ul class="workspace-list">'+items+'</ul>'+listPagerHtml(route,filters,response.data)
        : '<p class="small faint">'+t('暂无已保存的对象')+'</p>' : t('Scheme 对象暂不可读')) + '</section><p role="status"></p>';
    host.querySelector('[data-policy-ref]')?.addEventListener('change',(event)=>ctx.go(listRoute(route,{tab,ref:event.target.value})));
    const imports=host.querySelector('.scheme-imports');
    if(imports) {
      const form=imports.closest('form');
      const area=form.querySelector('textarea');
      const note=form.querySelector('[role=status]');
      imports.onchange=()=>{
        try {
          const value=yaml.load(area.value);
          const memory=imports.querySelector('[data-memory-ref]').value;
          const rules=Array.from(imports.querySelectorAll('[data-rule-ref]:checked'),input=>input.value);
          // 保留手工写入且不在选项里的引用（对照 data-managed-imports 归并，零静默丢失）。
          const managedEl=imports.querySelector('[data-managed-imports]');
          const managed=new Set(JSON.parse(managedEl?managedEl.textContent:'[]'));
          const session=imports.querySelector('[data-session-ref]')?.value;
          if(session)value.spec.sessionSchemeRef=session;
          else delete value.spec.sessionSchemeRef;
          if(value.kind==='SessionScheme'&&memory)value.spec.memoryModeRef=memory;
          else delete value.spec.memoryModeRef;
          const known=[value.kind==='SessionScheme'?'':memory,...rules].filter(Boolean);
          const kept=(value.spec.imports||[]).filter(r=>!managed.has(r));
          value.spec.imports=[...new Set([...kept,...known])];
          area.value=yaml.dump(value,{lineWidth:-1});
          note.textContent='';
        }catch(error){note.textContent=error.message;}
      };
      area.oninput=()=>{
        try {
          const value=yaml.load(area.value);
          if(!Array.isArray(value?.spec?.imports||[]))throw new Error(tr('请检查 imports'));
          imports.innerHTML=importControls(value,importsForEditor);
          note.textContent='';
        }catch(error){note.textContent=error.message;}
      };
    }
    host.querySelector('form')?.addEventListener('submit',async(event)=>{
      event.preventDefault();
      const form=event.currentTarget;
      const button=form.querySelector('button');
      button.disabled=true;
      try {
        const text=form.querySelector('textarea').value;
        const next=yaml.load(text);
        if (next?.kind!==scheme || !next.metadata?.scope || !next.metadata.name) throw new Error(tr('检查类型、作用域与名称'));
        const target=[scheme,next.metadata.scope,next.metadata.name].join('/');
        const same=ref===target;
        if(await savePolicy(ctx,next,same?read.data?.resourceVersion||0:0,same?content:'',text)) {
          if (same) { await render(el,ctx); el.querySelector('[data-policy-view] > [role=status]').textContent=tr('Scheme 已保存'); }
          else ctx.go(listRoute(route,{tab,ref:target}));
        }
      } catch(error){form.querySelector('[role=status]').textContent=error.message;}
      finally {button.disabled=false;}
    });
    for (const button of host.querySelectorAll('[data-open-session]')) button.onclick=async()=>{
      button.disabled=true;
      try{
        const agentRef=button.dataset.openSession;
        const chatSchemeRef=host.querySelector('[data-session-scheme]')?.value||ref;
        const chatScope=chatSchemeRef.split('/').slice(1,-1).join('/');
        const agentScope=agentRef.split('/').slice(1,-1).join('/');
        const result=await ctx.api.request('v1/chat/sessions',{method:'POST',body:{agentRef,chatModeSchemeRef:chatSchemeRef,scope:agentScope&&agentScope!=='global'?agentScope:chatScope}});
        if(!result.ok) throw new Error(result.data?.error || tr('新会话失败'));
        if(host.isConnected)ctx.go('session/'+encodeURIComponent(result.data.sessionId));
      }catch(error){host.querySelector(':scope > [role=status]').textContent=error.message;}
      finally{button.disabled=false;}
    };
  }catch(error){host.textContent=error.message;}
}
