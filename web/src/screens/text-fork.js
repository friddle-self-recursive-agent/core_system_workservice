import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listRoute, listStateOf } from '../core/paged-list.js';
import { objRoute } from '../render/chips.js';
import { diffLines, renderDiff } from '../render/diff.js';
import { confirmModal } from './modal.js';
import { designDocRoute } from './design-navigation.js';
import { mountSchemeText, parseScheme } from './scheme-text.js';
import { workspaceHeading } from './workspace-heading.js';
import { docTypeLabel } from './design-status.js';

const text = key => esc(tr(key));
const isDocument = kind => kind === 'DesignDoc';
const read = r => {
  if (!r?.ok) throw new Error(r?.data?.error || r?.error || tr('读取失败'));
  return r.data;
};
const label = k => isDocument(k) ? '新文档' : '新方案';
const REFERENCE_DOC_TYPES = new Set(['ReferenceDoc', 'SkillDoc', 'EnvironmentDoc', 'NotesDoc', 'DevDetailsDoc']);
const route = (kind, scope, name) => isDocument(kind) ? designDocRoute({repo:scope,path:name}) : objRoute(kind,scope,name);

async function sourceOf(ctx, params) {
  const {ref, version} = params;
  const requestedType = REFERENCE_DOC_TYPES.has(params.docType) ? params.docType : '';
  if (!ref && requestedType) {
    return {kind:'DesignDoc',ref:'',scope:'',name:'',content:'',reference:true,docType:requestedType,
      system:params.system,system_group:params.system_group};
  }
  const [kind,scope,...parts] = (ref || '').split('/');
  const name = parts.join('/');
  const doc = isDocument(kind);
  if (!scope || !name || !(doc || /^[A-Za-z]+Scheme$/.test(kind) || kind==='Workflow'))
    throw new Error(tr('请从文档或方案打开 Fork'));
  const {api,signal} = ctx;
  let result;
  if (version === 'initial') result = read(await api.request(listRoute('v1/builtins',{ref}),{signal})).initial;
  else if (version && version !== 'current') {
    if (!/^[1-9]\d*$/.test(version)) throw new Error(tr('无效版本'));
    result = read(await (doc ? api.request(listRoute('v1/builtins',{ref,rev:version}),{signal}) : api.revContent(kind,scope,name,version)));
  } else {
    const r = await (doc ? api.designDoc(scope,name,signal) : api.object(kind,scope,name,{editor:true,signal}));
    if (r.status === 404 && ref==='RuleScheme/global/system_doc_scheme' && params.system) {
      const p = read(await api.request(listRoute('v1/design-docs/alignment',{system:params.system}),{signal})).policy;
      if (p.ref !== ref) throw new Error(tr('项目已有方案，请重新打开'));
      const {stringify} = await import('yaml');
      result = {content:stringify({apiVersion:'core/v1',kind,metadata:{scope,name},spec:p.spec})};
    } else result = read(r);
  }
  if (!result?.content?.trim()) throw new Error(tr('来源没有正文'));
  const reference = doc && !!requestedType;
  return {kind,scope,name,ref,content:reference ? '' : result.content, reference, docType:reference ? requestedType : '',
    system:result.system,system_group:result.system_group,
    version:version && version!=='current' ? version : result.sha || result.resourceVersion};
}

export function referenceTemplate(source) {
  const lines = ['---','docType: ' + (source.docType || 'ReferenceDoc'),'title: ""'];
  if (source.system) lines.push('system: '+JSON.stringify(source.system));
  else if (source.system_group && source.system_group!=='ungrouped') lines.push('system_group: '+JSON.stringify(source.system_group));
  if (source.ref) lines.push('parentRef: '+JSON.stringify(source.ref));
  return [...lines,'tags: []','---','',''].join('\n');
}

// The destination is the sole authority for scope and name. Never copy
// source identity, version, trigger provenance or the built-in origin marker.
export function forkDeclaration(kind, raw, target) {
  const doc = parseScheme(raw);
  if (doc.get('kind') !== kind) throw new Error(tr('不能更改方案类型'));
  doc.delete('status');
  const meta = doc.get('metadata');
  if (meta) {
    for (const key of ['scope','name','resourceVersion','uid','generation','creationTimestamp','managedFields'])
      doc.deleteIn(['metadata',key]);
    for (const pair of [...(doc.getIn(['metadata','labels'])?.items || [])]) {
      if (/^core\/(origin$|trigger-|lesson-repeat$)/.test(pair.key.value)) doc.deleteIn(['metadata','labels',pair.key.value]);
    }
    if (doc.getIn(['metadata','labels'])?.items?.length===0) doc.deleteIn(['metadata','labels']);
    if (meta.items?.length===0) doc.delete('metadata');
  }
  if (kind === 'Workflow') {
    doc.setIn(['spec','enabled'],false);
    doc.deleteIn(['spec','undeletable']);
  }
  if (target) {
    doc.setIn(['metadata','scope'],target.scope);
    doc.setIn(['metadata','name'],target.name);
  }
  return doc.toString({lineWidth:0});
}

export function forkInput(source, address, raw) {
  const {kind,ref,version} = source;
  const doc = isDocument(kind);
  const parts = address.trim().split('/');
  if (parts.length < 2 || parts.some(s=>!s || s.trim()!==s || s==='.' || s==='..' || /[\\\x00-\x1f]/.test(s)))
    throw new Error(tr(doc?'请填写仓库和文档路径':'请填写作用域和方案名称'));
  const scope = doc ? parts.shift() : parts.slice(0,-1).join('/');
  const name = doc ? parts.join('/') : parts.at(-1);
  if ([kind,scope,name].join('/') === ref) throw new Error(tr('Fork 需要一个新地址，原件不会被覆盖'));
  if (!raw.trim()) throw new Error(tr('内容不能为空'));
  const common = {fieldManager:source.reference?'console:reference':'console:fork'};
  if (ref) common.reasonRef=ref+(version?'@'+version:'');
  if (doc) {
    if (scope==='cored-builtin' || !name.endsWith('.md')) throw new Error(tr('请使用设计仓内的新 Markdown 文件'));
    return {...common,repo:scope,path:name,baseSha:'',content:raw};
  }
  return {...common,kind,scope,name,resourceVersion:0,createOnly:true,
    content:forkDeclaration(kind,raw,{scope,name})};
}

export async function saveFork(ctx, source, input, confirm = confirmModal) {
  const {api,signal} = ctx;
  const {kind} = source;
  const doc = isDocument(kind);
  const scope = doc ? input.repo : input.scope;
  const name = doc ? input.path : input.name;
  const target = [kind,scope,name].join('/');
  const checkDraft = async () => {
    const r = await (doc ? api.designDraft(scope,name) : api.draft(kind,name,scope,{editor:true,signal}));
    if (r.ok) throw new Error(tr('新地址已有草稿，请换一个地址'));
    if (r.status!==404) read(r);
  };
  const apply = async dryRun => {
    const res = await (doc ? api.request('v1/design-docs/apply',{method:'POST',
      body:{...input,dryRun,designConfirmed:!dryRun}}) : api.apply({...input,dryRun,designAck:kind==='Workflow'}));
    if (!res.ok && (res.data?.current || res.data?.error?.includes('对象已存在')))
      throw new Error(tr('新地址已存在，请换一个地址'));
    return read(res);
  };
  await checkDraft();
  if (signal?.aborted) return;
  const check = await apply(true);
  if (check.rv || check.sha) throw new Error(tr('新地址已存在，请换一个地址'));
  const before = source.content;
  const body = '<p>'+(source.ref ? esc(source.ref)+' → ' : '')+'<strong>'+esc(target)+'</strong></p>'+
    (kind==='Workflow'?'<p>'+text('请核对工作流设计。新建的工作流默认停用。')+'</p>':'')+
    (before===input.content ? '<p>'+text('正文与来源一致')+'</p>' : renderDiff(diffLines(before,input.content)));
  if (signal?.aborted || !await confirm({title:tr(source.reference?'确认创建文档':'确认创建副本'),confirmText:tr('创建'),body}) || signal?.aborted) return;
  await checkDraft();
  if (signal?.aborted) return;
  await apply(false);
  if (!signal?.aborted) ctx.go(kind==='RuleScheme' && name==='system_doc_scheme' && scope!=='global'
    ? listRoute('document-alignment',{system:scope}) : route(kind,scope,name));
}

export async function render(el,ctx) {
  const params = listStateOf();
  el.textContent = tr('读取中…');
  try {
    const source = await sourceOf(ctx,params);
    if (ctx.signal?.aborted || !el.isConnected) return;
    const {kind,scope,name,ref,content,version} = source;
    const doc = isDocument(kind);
    const project = ref==='RuleScheme/global/system_doc_scheme' && params.system;
    const address = doc ? (!scope || scope==='cored-builtin' ? '' : scope+'/'+name.replace(/\.md$/,source.reference?'-reference.md':'-copy.md')) :
      (project ? project+'/'+name : scope+'/'+name+'-copy');
    const help = doc ? '仓库/路径.md' : '作用域/名称';
    const original = ref ? '<a class="lk" href="#/'+esc(route(kind,scope,name))+'">'+text('查看原件')+'</a>' : '';
    const createTitle = source.reference
      ? (source.docType && source.docType !== 'ReferenceDoc' ? tr('新建文档') + ' · ' + docTypeLabel(source.docType) : tr('新建参考资料'))
      : label(kind);
    el.innerHTML = '<div class="view-inner workspace-page fork-page">'+workspaceHeading(createTitle,original,
      ref ? tr(source.reference?'上级':'来源')+' · '+ref+(version?' @ '+version:'') : '')+
      '<form class="workspace-surface"><label>'+text('新地址')+' <small>'+text(help)+'</small>'+
      '<input class="inp mono" name="address" required autocomplete="off" placeholder="'+text(help)+'"></label>'+
      (source.reference ? '<p class="small">'+text('参考与辅助文档可搜索，默认显示为参考、不触发系统同步。用 system_group 或 system 指定归属，parentRef 指定上级。')+'</p>' : '')+
      (kind==='RuleScheme' && name==='system_doc_scheme' ? '<p class="small">'+text('项目使用「系统名/system_doc_scheme」。其他名称保存为独立模板。')+'</p>':'')+
      (kind==='Workflow'?'<p class="small">'+text('新建的工作流默认停用。')+'</p>':'')+
      '<div class="text-declaration"></div><footer><button class="btn btn-primary sm">'+text('预检并创建')+'</button> '+
      '<span role="status"></span></footer></form></div>';
    const form = el.querySelector('form');
    const host = form.querySelector('.text-declaration');
    const status = form.querySelector('[role=status]');
    const dest = form.elements.address;
    dest.value = address;
    let value;
    if (doc) {
      host.innerHTML = '<label>'+text('文档正文')+'<textarea data-markdown class="inp" rows="20" spellcheck="false"></textarea></label>';
      const area = host.querySelector('textarea');
      area.value = source.reference ? referenceTemplate(source) : content;
      value = () => area.value;
    } else value = mountSchemeText(host,forkDeclaration(kind,content));
    form.onsubmit = async event => {
      event.preventDefault();
      if (form.querySelector('button').disabled) return;
      status.textContent = '';
      try {
        const input = forkInput(source,dest.value,value());
        for (const c of form.elements) c.disabled = true;
        await saveFork(ctx,source,input);
      } catch(error) { status.textContent = error.message; }
      finally { for (const c of form.elements) c.disabled = false; }
    };
  } catch(error) { if (!ctx.signal?.aborted) el.textContent = error.message; }
}
