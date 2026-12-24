import yaml from 'js-yaml';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { savePolicy } from './session-policy.js';

const t = key => esc(tr(key));
const inlineFields = ['op','connector','dispatch','executor','provider','model','modelTier','prompt','refDocs','refRules','refTags','tagRules','tools','outputs'];
const split = value => Array.from(new Set(value.split(/[,，\s]+/).filter(Boolean)));

// Edit only explicit scheme references. Inline work needs a deliberate migration,
// and the before/after diff is always presented before writing the new version.
export function bindWorkflowDoc(doc, fields) {
  const next = structuredClone(doc);
  const setImports = (target, text) => {
    const refs = split(text);
    if (refs.length) target.imports = refs;
    else delete target.imports;
  };
  setImports(next.spec, fields.imports);
  for (const change of fields.nodes) {
    const node = next.spec.phases[change.index];
    if (node?.unit !== 'agent') throw new Error(tr('节点已变化'));
    setImports(node, change.imports);
    if (!change.workRef && !node.agentWorkRef) {
      if (change.agentRef && change.agentRef !== node.agentRef) node.agentRef=change.agentRef;
      continue;
    }
    if (!change.agentRef || !change.workRef) throw new Error(tr('需要 Agent 和 AgentWorkScheme 双引用'));
    if (!node.agentWorkRef && inlineFields.some(k => Object.hasOwn(node,k)) && !change.migrate) {
      throw new Error(tr('请先把节点内的工作内容保存到工作方案，再确认迁移。'));
    }
    node.agentRef = change.agentRef;
    node.agentWorkRef = change.workRef;
    for (const key of inlineFields) delete node[key];
  }
  return next;
}

export function workflowBindingsHtml(spec,editable) {
  const agents = (spec?.phases || []).map((node,index) => ({node,index})).filter(x=>x.node?.unit==='agent');
  if(!agents.length)return '';
  const input=(label,key,value,placeholder,list='')=>'<label>'+t(label)+'<input class="inp" name="'+key+'" placeholder="'+esc(placeholder)+
    '" value="'+esc(value||'')+'"'+(list?' list="scheme-options-'+list+'"':'')+'></label>';
  const imports=(o)=>input('导入规则与记忆 (imports)','imports',(o.imports||[]).join(', '),'MemoryScheme/global/default, RuleScheme/global/default','imports');
  return '<details class="workspace-surface binding-panel" data-bindings><summary>'+t('执行方案与工作方案')+' · '+agents.length+'</summary>'+
    '<p class="small faint">'+t('节点保留输入与流转。更换 Agent 时，工作方案与记忆引用保持不变。')+
    ' <a class="lk" href="#/agent-design?tab=work">AgentWork规则</a></p><form><fieldset'+(editable?'':' disabled')+'>'+
    '<b>Workflow</b>'+imports(spec)+agents.map(({node,index})=>'<div data-binding-node="'+index+'"><b>'+esc(node.title||node.name)+'</b>'+
      '<div class="binding-fields">'+input('执行方案 (agentRef)','agent',node.agentRef,'Agent/global/…','Agent')+
      input('工作方案 (agentWorkRef)','work',node.agentWorkRef,'AgentWorkScheme/global/default','WorkScheme')+imports(node)+'</div>'+
      (node.agentWorkRef?'':'<label><input type="checkbox" name="migrate"> '+t('已另存工作内容，切换到双引用并移除原节点的内联配置')+'</label>')+'</div>').join('')+
    '<button class="btn btn-primary sm">'+t('预检并保存')+'</button> <span role="status"></span></fieldset></form></details>';
}
export function wireWorkflowBindings(host,ctx,doc,raw,version,reload) {
  const panel = host.querySelector('[data-bindings]');
  if (!panel) return;
  const form = panel.querySelector('form');
  panel.addEventListener('toggle',async()=>{
    if(!panel.open || panel.querySelector('datalist'))return;
    const options={Agent:[],WorkScheme:['AgentWorkScheme/global/default'],imports:['MemoryScheme/global/default','RuleScheme/global/default']};
    await Promise.allSettled(['Agent','AgentWorkScheme','WorkScheme','MemoryScheme','RuleScheme'].map(async kind=>{
      const response=await ctx.api.request('v1/objects/'+kind+'?limit=100',{signal:ctx.signal});
      const list=kind==='AgentWorkScheme'?options.WorkScheme:options[kind]||options.imports;
      for(const o of response.data?.items||[])if(o.scope==='global'||o.scope===doc.metadata?.scope)list.push([kind,o.scope,o.name].join('/'));
    }));
    if(!panel.isConnected)return;
    for(const [name,refs] of Object.entries(options))panel.insertAdjacentHTML('beforeend','<datalist id="scheme-options-'+name+'">'+Array.from(new Set(refs),ref=>'<option value="'+esc(ref)+'"></option>').join('')+'</datalist>');
  });
  form.oninput=()=>{form.querySelector('[role=status]').textContent='';};
  form.onsubmit=async ev=>{
    ev.preventDefault();
    const button=form.querySelector('button');
    const status=form.querySelector('[role=status]');
    status.textContent='';
    button.disabled=true;
    try {
      const nodes=Array.from(form.querySelectorAll('[data-binding-node]'),row=>({
        index:Number(row.dataset.bindingNode),agentRef:row.querySelector('[name=agent]').value.trim(),
        workRef:row.querySelector('[name=work]').value.trim(),imports:row.querySelector('[name=imports]').value,
        migrate:row.querySelector('[name=migrate]')?.checked,
      }));
      const next=bindWorkflowDoc(doc,{imports:form.querySelector('[name=imports]').value,nodes});
      if(await savePolicy(ctx,next,version,raw,yaml.dump(next,{lineWidth:-1})))await reload();
    } catch(error){status.textContent=error.message;}
    finally{button.disabled=false;}
  };
}
