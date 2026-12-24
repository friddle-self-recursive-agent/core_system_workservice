import yaml from 'js-yaml';
import { esc } from '../core/format.js';
import { explicitSubjectJson } from '../core/api.js';
import { listRoute } from '../core/paged-list.js';
import { t as tr } from '../core/i18n.js';
import { screenHead } from '../render/chips.js';
import { confirmModal } from './modal.js';

const t = k=>esc(tr(k));
export function manualProposal(fields,name) {
  const get = key=>String(fields.get(key)||'').trim();
  const scope=get('scope')||'global';
  const tags=[...new Set(get('tag').split(/[,，\n]/).map(s=>s.trim()).filter(Boolean))];
  const spec={title:get('title'),summary:get('summary'),acceptance:get('acceptance').split(/\r?\n/).map(s=>s.trim()).filter(Boolean),
    proposer:get('proposer'),priority:'normal',status:'submitted',origin:'console'};
  if (!spec.title||!spec.summary||!spec.proposer||!spec.acceptance.length) throw new Error(tr('请填写标题、提案内容、提案人和验收标准'));
  for (const key of ['system','category','impact']) if(get(key)) spec[key]=get(key);
  const metadata={name,scope,labels:{'core/origin':'manual'}};
  if(tags.length) metadata.tags=tags;
  const kind='Proposal';
  return { kind,scope,name,resourceVersion:0,createOnly:true,fieldManager:'console:proposal',reasonRef:'manual',
    content:yaml.dump({apiVersion:'core/v1',kind,metadata,spec},{lineWidth:-1,noRefs:true}) };
}

export function newProposal(el,ctx,params) {
  if(el.querySelector('[data-new-proposal]')) return;
  const user=JSON.parse(explicitSubjectJson()||'{}').user || '';
  const input=(key,label,value='',required=false)=>`<label>${t(label)}<input class="inp" name="${key}" value="${esc(value||'')}" ${required?'required':''}></label>`;
  const back=listRoute('proposals',Object.fromEntries(new URLSearchParams(params.get('from')||'')));
  el.innerHTML=`<div class="view-inner workspace-page">${screenHead(tr('新建提案'))}
    <form class="workspace-surface work-new" data-new-proposal>
      ${input('title','标题','',true)}
      <div class="work-grid">${input('scope','Scope',params.get('scope')||'global',true)}${input('system','系统',params.get('system'))}
      ${input('category','分类',params.get('category'))}${input('tag','标签（逗号分隔）',params.get('tag'))}</div>
      <label>${t('提案内容')}<textarea class="inp" name="summary" rows="6" required></textarea></label>
      <label>${t('验收标准（每行一条）')}<textarea class="inp" name="acceptance" rows="4" required></textarea></label>
      <div class="work-grid">${input('proposer','提案人',user,true)}${input('impact','影响范围')}</div>
      <div class="work-meta"><button class="btn btn-primary">${t('预检并提交')}</button>
        <a class="lk" href="#/${esc(back)}">${t('取消')}</a><span role="status"></span></div>
    </form></div>`;
  const form=el.querySelector('form'), button=form.querySelector('button'), status=form.querySelector('[role=status]');
  const name='manual-'+Date.now().toString(36);
  const active=()=>form.isConnected&&!ctx.signal?.aborted;
  form.onsubmit=async event=>{
    event.preventDefault();
    if(button.disabled)return;
    button.disabled=true;
    status.textContent='';
    const apply=async input=>{
      const r=await ctx.api.apply(input);
      if(!r?.ok)throw new Error(r?.data?.error||r?.error||tr('提交失败'));
    };
    try {
      const input=manualProposal(new FormData(form),name);
      await apply({...input,dryRun:true});
      if(!active()||!await confirmModal({title:tr('提交提案'),confirmText:tr('确认提交'),
        body:`<p>${t('手动提交，进入提案审批流程')}</p><pre>${esc(input.content)}</pre>`})||!active())return;
      await apply(input);
      if(active())ctx.router.go(listRoute('prop/'+name,{scope:input.scope,from:params.get('from')}));
    }catch(error){if(active())status.textContent=error.message;}
    finally{button.disabled=false;}
  };
}
