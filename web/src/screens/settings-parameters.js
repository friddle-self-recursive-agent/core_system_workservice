import { actionBar } from '../ui/kit.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listRoute, listStateOf } from '../core/paged-list.js';
import { objRoute } from '../render/chips.js';
import { filterSearch } from '../render/list-filters.js';
import { loadYaml, dumpYaml } from '../render/md.js';
import { coreFieldsOf, groupsOfSettings } from './core-scheme-settings.js';
import { chatEditRoute, showSettingsScheme } from './settings-scheme-view.js';
import { confirmModal } from './modal.js';
import { savePolicy } from './session-policy.js';

const t = key => esc(tr(key));
const kinds = {session:['SessionScheme'],work:['AgentWorkScheme','WorkScheme'],chat:['ChatModeScheme','ChatScheme'],rule:['RuleScheme']};
const modeLabels = {talk:'对话',direct:'直接执行',task:'任务','doc-edit':'文档编辑',debug:'调试',install:'安装'};
const groupLabel = key => Object.hasOwn(groupsOfSettings,key) ? groupsOfSettings[key][0] : key;
const option = (value, label, selected) => '<option value="' + esc(value) + '"' + (selected?' selected':'') + '>' + esc(label) + '</option>';

export function runtimeFields(data) {
  const indexed = new Map((data.fields || []).map(f=>[f.path,f]));
  return Object.keys(data.values || {}).flatMap(group=>coreFieldsOf(data,group).map(item=>{
    const path = item.path.slice('spec.runtime.'.length);
    const {type, min, enum:choices} = indexed.get(path);
    return {...item,path,group,type,min,choices};
  }));
}

export function policyFields(tab,spec,refs) {
  const fields = [];
  const add = (path,label,type='lines',choices,help='') => {
    const value = path.split('.').reduce((o,k)=>o?.[k],spec);
    if (type==='lines' && value != null && (!Array.isArray(value) || !value.every(s=>typeof s==='string'))) return;
    fields.push({path,label,type,value,choices,help});
  };
  if (tab==='session') add('memoryModeRef','记忆方案','enum',refs.MemoryScheme);
  if (tab==='work' || tab==='chat') add('sessionSchemeRef','会话方案','enum',refs.SessionScheme);
  if (tab==='chat') {
    add('modes','可用对话模式','modes');
    add('designApply','设计文档提交方式','enum',['confirm','direct']);
  }
  if (tab==='work') {
    add('prompt','工作指令','prompt');
    add('tools','允许使用的工具');
    add('providerRefs','工作资源','lines',refs.Provider);
  }
  if (tab==='rule') {
    add('includeDocumentDiffs','包含文档差异','bool');
    add('requiredInputs','必需输入');
    add('requiredOutputs','必需产物');
    add('deniedTools','禁用工具');
  } else add('imports','导入方案','lines',refs.RuleScheme);
  add('refRules','引用规则');
  if(tab!=='rule') add('refDocs','参考文档');
  for (const key of ['s1','s2','s3']) {
    const stage = spec.stages?.[key];
    if (!stage) continue;
    add('stages.'+key+'.label',key.toUpperCase()+' · '+tr('阶段名称'),'text',null,stage.action);
    add('stages.'+key+'.outputs',key.toUpperCase()+' · '+tr('阶段产物'));
  }
  return fields;
}

function control({value,type,choices,min,path,label},index) {
  const attr = ' data-parameter="' + index + '" aria-label="' + t(label) + '"';
  if (type==='modes') {
    return '<div class="param-choices"' + attr + '>' + [...new Set([...Object.keys(modeLabels),...(value || [])])].map(mode=>
      '<label><input type="checkbox" value="' + esc(mode) + '"' + (value?.includes(mode)?' checked':'') + '>' +
      t(modeLabels[mode] || mode) + '</label>').join('') + '</div>';
  }
  if (type==='enum' || type==='bool') {
    const options = type==='bool' ? [true,false] : [...new Set([...(choices||[]),value].filter(Boolean))];
    const caption = v => type==='bool' ? tr(v?'开启':'关闭') :
      path==='designApply' ? tr(v==='confirm'?'确认后提交':'直接提交') : v;
    return '<select class="inp"' + attr + '>' + (value==null || !value && type!=='bool' ? option('',tr('未设置'),true) : '') +
      options.map(v=>option(v,caption(v),v===value)).join('') + '</select>';
  }
  if (type==='lines' && choices?.length) {
    const pick = tr('添加引用');
    return '<div class="param-refs"><select class="inp" data-add-ref="' + index + '" aria-label="' +
      esc(pick + ' · ' + tr(label)) + '">' + option('',pick,true) + choices.map(v=>option(v,v,false)).join('') +
      '</select>' + control({value,type,path,label},index) + '</div>';
  }
  if (type==='lines' || type==='prompt') return '<textarea class="inp" rows="' + (type==='prompt'?4:2) + '"' + attr +
    (type==='prompt'?' required':' placeholder="' + t('每行一项') + '"') + '>' +
    esc(type==='lines'?(value||[]).join('\n'):value) + '</textarea>';
  return '<input class="inp"' + attr + (type==='int'?' type="number" step="1"' + (min!=null?' min="'+Number(min)+'"':''):'') +
    ' value="' + esc(value) + '" placeholder="' + t('未设置') + '">';
}

function fieldRow(f,i) {
  const hint = f.hotReload==null ? '' : '<small>' + t(f.hotReload?'动态生效':'需重启') + '</small>';
  return '<div class="param-row"><div><b>' + t(f.label) + '</b>' + hint + '<code>' + esc(f.path) + '</code>' +
    (f.help ? '<span>' + esc(f.help) + '</span>' : '') + '</div>' + control(f,i) + '</div>';
}

function fieldValue(el, field) {
  if (field.type==='modes') {
    const checked = [...el.querySelectorAll(':checked')].map(x=>x.value);
    const kept = (field.value || []).filter(x=>checked.includes(x));
    return [...new Set([...kept,...checked])];
  }
  const v = el.value;
  if (field.type==='lines') return v.split('\n').map(x=>x.trim()).filter(Boolean);
  if (!v && field.value==null) return field.value;
  if (field.type==='int') return v==='' ? '' : Number(v);
  return field.type==='bool' ? v==='true' : v;
}

export function runtimePatch(fields) {
  const values = Object.create(null);
  for (const f of fields) (values[f.group] ??= Object.create(null))[f.path.slice(f.group.length+1)] = f.next;
  return values;
}

function updatedSpec(spec,changed) {
  const next = structuredClone(spec);
  for (const f of changed) {
    const path = f.path.split('.');
    const key = path.pop();
    const target = path.reduce((o,k)=>o[k],next);
    target[key] = f.next;
  }
  return next;
}

async function readPolicy(ctx,tab,selected) {
  const {api,signal} = ctx;
  const related = {session:['MemoryScheme','RuleScheme'],work:['SessionScheme','RuleScheme','Provider'],
    chat:['SessionScheme','RuleScheme'],rule:[]};
  const names = [...kinds[tab],...related[tab]];
  const refs = {};
  await Promise.all(names.map(async kind=>{
    const r = await api.request('v1/objects/'+kind+'?scope=',{signal}).catch(()=>null);
    refs[kind] = [...new Set([...(kind==='Provider'?[]:[kind+'/global/default']),...(kind==='MemoryScheme'?[kind+'/global/full',kind+'/global/graphiti']:[]),
      ...(r?.ok ? r.data.objects || [] : []).map(row=>[kind,row.scope,row.name].join('/'))])];
  }));
  const choices = kinds[tab].flatMap(k=>refs[k]);
  const ref = choices.includes(selected)?selected:choices[0];
  const parts = ref.split('/'), kind=parts.shift(),name=parts.pop(),scope=parts.join('/');
  for (const k of related[tab]) refs[k] = refs[k].filter(r => r.startsWith(k+'/global/') || r.startsWith(k+'/'+scope+'/'));
  const read = await api.object(kind,scope,name,{editor:true,signal});
  let doc, before;
  if (read.ok) {
    before = read.data.content;
    doc = loadYaml(before);
  } else if (read.status===404 && ref===kind+'/global/default') {
    const policy = await api.request('v1/session-policy',{signal});
    const spec = policy.ok && policy.data.defaults?.[kind];
    if (spec) {
      doc = {apiVersion:'core/v1',kind,metadata:{scope,name},spec};
      before = dumpYaml(doc);
    }
  }
  if (!doc?.spec || doc.kind!==kind || doc.metadata?.name!==name || doc.metadata.scope!==scope) throw new Error('read');
  return {fields:policyFields(tab,doc.spec,refs),doc,ref,before,choices,version:read.data?.resourceVersion || 0,
    writable:read.ok ? read.data.editable===true : true};
}

export async function mountParameters(host,ctx,tab,admin,saved=false) {
  const runtime = tab==='scheme';
  const query = listStateOf(host.ownerDocument.defaultView.location.hash);
  const alive = () => host.isConnected && !ctx.signal?.aborted;
  const reload = ok => mountParameters(host,ctx,tab,admin,ok);
  host.removeAttribute('data-settings-dirty');
  host.innerHTML = '<p class="settings-empty" role="status">' + t('读取中…') + '</p>';
  try {
    let result;
    if (runtime) {
      const response = await ctx.api.request('v1/scheme/tunable',{signal:ctx.signal});
      if(!response?.ok) throw new Error('read');
      result = {ref:'Scheme/builtin/default',fields:runtimeFields(response.data),writable:response.data.writable===true};
    } else result = await readPolicy(ctx,tab,query.ref);
    if (!alive()) return;
    const {ref,fields,doc,version,before,choices} = result;
    const writable = admin && result.writable;
    const parts = ref.split('/'),kind = parts.shift(),name=parts.pop(),scope=parts.join('/');
    const route = objRoute(kind,scope,name);
    const groups = [...new Set(fields.map(f=>f.group).filter(Boolean))];
    const select = runtime ? '<select class="inp" data-group aria-label="' + t('模块') + '">' + option('',tr('全部模块'),false) +
      groups.map(g=>option(g,tr(groupLabel(g)),g===query.group)).join('') + '</select>' :
      '<select class="inp" data-ref aria-label="' + t('选择方案') + '">' + choices.map(c=>option(c,c,ref===c)).join('') + '</select>';
    host.innerHTML = '<div class="settings-tools param-head">' + select +
      filterSearch({label:tr('搜索参数或说明')}) + actionBar('parameter-actions', [
        { label:'查看 Scheme',attrs:'data-settings-scheme' },
        { label:writable?'文档编辑':'查看文档',route:route+(writable?'/edit':'') },
        writable && { label:'对话编辑',route:chatEditRoute({kind,scope,name}) },
      ]) +
      '</div><form class="param-form"><fieldset' + (writable?'':' disabled') + '>' +
      fields.map(fieldRow).join('') + '<p class="settings-empty" data-no-fields hidden>' + t('没有匹配的参数') + '</p></fieldset>' +
      '<div class="settings-actions"><span data-info role="status"></span>' +
      (writable ? actionBar('parameter-save', [
        { label:'撤销修改', attrs:'data-parameter-reset', variant:'ghost' },
        { label:'预览变更', attrs:'data-settings-preview disabled' },
        { label:'保存', type:'submit', variant:'primary', attrs:'disabled' },
      ]) : '') + '</div></form>';
    const find = selector => host.querySelector(selector);
    const form=find('form'), info=find('[data-info]'), selector=find('[data-ref]'), group=find('[data-group]'), search=find('[type=search]');
    const rows = [...host.querySelectorAll('.param-row')];
    const controls = rows.map(row=>row.querySelector('[data-parameter]'));
    const originals = fields.map((f,i)=>JSON.stringify(fieldValue(controls[i],f)));
    const filter = () => {
      const q = search.value.trim().toLowerCase();
      rows.forEach((row,i)=>{ row.hidden=!!((group?.value && fields[i].group!==group.value) ||
        ![fields[i].path,tr(fields[i].label),fields[i].help].join(' ').toLowerCase().includes(q)); });
      find('[data-no-fields]').hidden = rows.some(r=>!r.hidden);
    };
    search.oninput = filter;
    if(group) group.onchange=filter;
    filter();
    let changed = [];
    const project = () => runtime ? {spec:{runtime:runtimePatch(changed)}} : {...doc,spec:updatedSpec(doc.spec,changed)};
    const refresh = () => {
      changed=fields.flatMap((field,i)=>{
        const next=fieldValue(controls[i],field);
        const dirty = originals[i]!==JSON.stringify(next);
        rows[i].classList.toggle('changed',dirty);
        return dirty ? [{...field,next}] : [];
      });
      host.toggleAttribute('data-settings-dirty',!!changed.length);
      info.textContent=!writable ? tr('只读') : changed.length ? changed.length+' '+tr('项修改未保存') :
        saved ? tr('Scheme 已保存') : ref+' · '+fields.length+' '+tr('项');
      for(const b of form.querySelectorAll('button')) b.disabled=!changed.length;
    };
    if(selector) selector.onchange=async()=>{
      const next=selector.value;
      selector.value=ref;
      if(changed.length && !await confirmModal({title:tr('放弃未保存的修改？'),confirmText:tr('放弃并离开'),danger:true}))return;
      if(alive()) ctx.go(listRoute('system/'+tab,{ref:next}));
    };
    find('[data-settings-scheme]').onclick=()=>void showSettingsScheme({ref,fields,route,editable:writable,
      document: doc || {spec:{runtime:runtimePatch(fields.map(f=>({...f,next:f.value})))}}});
    refresh();
    if(!writable) return;
    form.oninput=refresh;
    for (const picker of form.querySelectorAll('[data-add-ref]')) picker.onchange=()=>{
      const index=Number(picker.dataset.addRef);
      const input=controls[index];
      const values=fieldValue(input,fields[index]);
      if (picker.value && !values.includes(picker.value)) input.value=[...values,picker.value].join('\n');
      picker.value='';
      refresh();
    };
    find('[data-parameter-reset]').onclick=()=>form.reset();
    form.onreset=()=>queueMicrotask(refresh);
    find('[data-settings-preview]').onclick=()=>void showSettingsScheme({ref,fields:changed,compare:true,document:project()});
    form.onsubmit=async e=>{
      e.preventDefault();
      if(!changed.length || find('fieldset').disabled) return;
      if(changed.some(f=>f.next==='' && runtime || f.type==='modes' && !f.next.length)) {
        info.textContent=tr('请填写有效参数，至少保留一种对话模式'); return;
      }
      const snapshot = project();
      find('fieldset').disabled=true;
      if(selector)selector.disabled=true;
      for(const b of form.querySelectorAll('button')) b.disabled=true;
      try {
        if(runtime) {
          const accepted = await confirmModal({title:tr('确认运行参数与设计文档一致'),confirmText:tr('确认并保存'),
            body:'<p>'+t('只保存以下变更，不会重启服务。')+'</p>' + changed.map(f=>'<p>'+esc(f.path)+' · '+esc(f.value??'—')+
              ' → '+esc(f.next)+'</p>').join('')+'<a href="#/designdoc/cored-builtin/concepts%2Fscheme.md">concepts/scheme.md</a>'});
          if(!accepted || !alive()) return;
          const result=await ctx.api.request('v1/scheme/tunable',{method:'POST',body:{values:snapshot.spec.runtime,
            designAck:true,fieldManager:'console:settings',reasonRef:'settings:scheme'}});
          if(!result.ok) throw new Error(result.error || tr('保存失败'));
        } else if(!await savePolicy(ctx,doc,version,before,dumpYaml(snapshot))) return;
        if(alive()) await reload(true);
      } catch(error) {if(alive())info.textContent=error.message;}
      finally {
        if(form.isConnected) {
          form.querySelector('fieldset').disabled=false;
          if(selector)selector.disabled=false;
          for(const b of form.querySelectorAll('button')) b.disabled=!changed.length;
        }
      }
    };
  } catch {
    if(!alive())return;
    host.innerHTML='<div class="settings-empty">' + t(saved?'已提交，回读失败':'设置暂不可读') +
      '<button class="btn btn-secondary sm">' + t('重新读取') + '</button></div>';
    host.querySelector('button').onclick=()=>void reload(saved);
  }
}
