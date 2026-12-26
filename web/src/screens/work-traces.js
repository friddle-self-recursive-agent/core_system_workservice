import { esc, fmtAbs, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listPagerHtml, listQuery, listRoute, listStateOf } from '../core/paged-list.js';
import { objRoute, screenHead } from '../render/chips.js';
import { confirmModal } from './modal.js';
import { workFilters, workLabels, runLink } from './work-ui.js';
import { runStatusWord } from './run-identity.js';

const route = 'work-traces';
const t = key=>esc(tr(key));
const labels = {run:'运行结果',success:'运行成功',development:'开发',verified:'验收通过',verification:'验收报告',diff:'差异',bug:'缺陷',plan:'工作计划',other:'其他'};
const groups = {success:'result',development:'result',verified:'result',verification:'category',diff:'category',bug:'category',run:'category'};
const href = params=>'#/'+esc(listRoute(route,params));
const obj = (kind,scope,name,from,label)=>`<a class="lk" href="#/${esc(listRoute(objRoute(kind,scope,name),{from}))}" title="${esc(kind+'/'+scope+'/'+name)}">${esc(label || name)}</a>`;
const external = (url,label)=>/^https?:\/\//i.test(url||'') ?
  `<a class="lk" href="${esc(url)}" target="_blank" rel="noopener noreferrer">${esc(label)}</a>` : esc(label);

function overview(data,filters) {
  if(!data.totals)return '';
  const totals=data.totals;
  const base={...filters,kind:'',cursor:'',result:'',category:''};
  const counts=Object.entries(groups).map(([key,field])=>{
    const on=filters[field]===key;
    return `<a class="report-count" ${on?'aria-current="true"':''} href="${href({...base,[field]:on?'':key})}">
      ${t(labels[key])}<strong>${totals[key]||0}</strong></a>`;
  }).join('');
  const systems=Object.entries(data.systems||{}).sort(([a],[b])=>a.localeCompare(b));
  return `<section class="workspace-surface report-stats">${counts}</section>`+
    (systems.length ? `<details class="report-systems" ${systems.length<=5?'open':''}><summary>${t('涉及系统')} · ${systems.length}</summary>
      <div class="work-meta">${systems.map(([name,s])=>`<a class="lk" href="${href({...base,system:name})}">${esc(name)}</a>
        <span class="small faint">${[['run','次运行'],['diff','差异'],['bug','Bug']].map(([category,label])=>
          `<a class="lk" href="${href({...base,system:name,category})}">${s[category]||0} ${t(label)}</a>`).join(' · ')}</span>`).join('')}</div></details>`:'');
}

export function reportRow(row, index, from) {
  const run=row.kind==='Run';
  const status=run ? `<span class="chip tiny ${row.success?'ok':'warn'}">${esc(runStatusWord(row))}</span>` : '';
  const verify=run ? `<span class="chip tiny ${row.verified?'ok':row.verification==='blocked'?'warn':'mute'}">
    ${t(row.verified?'验收通过':row.verification==='blocked'?'验收未通过':'暂无验收证据')}</span>`:'';
  const title=run ? esc(row.title || row.unit || '') : obj(row.kind,row.scope,row.name,from,row.alias || row.title || row.name);
  const evidence=[
    ...(row.pages ? [[['pages','页面'],['ok','通过'],['fail','失败']].filter(([k])=>Number.isInteger(row.pages[k]))
      .map(([k,name])=>t(name)+' '+row.pages[k]).join(' · ')] : []),
    ...(row.commits||[]).map(c=>external(c.url,[c.repo,c.short||c.sha?.slice(0,9),trunc(c.message||'',112)].filter(Boolean).join(' · '))),
    ...(row.issues||[]).map(i=>external(i.url,[(i.repo||'')+(i.number?'#'+i.number:i.key||''),i.action,i.title].filter(Boolean).join(' · '))),
    ...(row.checks||[]).map(v=>esc(v)),
    ...(row.artifacts||[]).map(ref=>{const [kind,scope,...path]=ref.split('/');return esc(kind)+' · '+obj(kind,scope,path.join('/'),from);}),
  ];
  return `<li class="workspace-list-row work-report">
    <div><div class="work-meta">${status}${verify}${runLink(row)}<b>${title}</b>${run?'':esc(row.kind)}</div>
      ${row.title&&!run&&row.title!==row.alias?`<div>${esc(row.title)}</div>`:''}
      <div class="work-meta small faint">${workLabels(row)}${row.startedAt?esc(fmtAbs(row.startedAt)):''}</div>
      ${row.unit||row.stage?`<div class="small">${esc([row.stage,row.unit].filter(Boolean).join(' · '))}</div>`:''}
      ${row.target?`<div class="small">${esc(row.target)}</div>`:''}
      ${row.summary&&row.summary!==row.title?`<p>${esc(trunc(row.summary,280))}</p>`:''}
      ${evidence.length?`<ul class="work-evidence small">${evidence.map(s=>`<li>${s}</li>`).join('')}</ul>`:''}
    </div>${!run && row.resourceVersion>0?`<button type="button" class="btn btn-ghost btn-danger sm" data-trace-clean="${index}">${t('清理')}</button>`:''}
  </li>`;
}

export async function render(el,ctx) {
  const filters=listStateOf();
  const from=listRoute(route,filters);
  el.innerHTML=`<div class="view-inner workspace-page">${screenHead(tr('工作报告'))}
    <div data-work-traces><p role="status">${t('读取中…')}</p></div></div>`;
  const host=el.querySelector('[data-work-traces]');
  const current=()=>host.isConnected&&!ctx.signal?.aborted;
  const path=listQuery('v1/work-reports',filters);
  const systemFacets=ctx.api.systemFacets?Promise.resolve(ctx.api.systemFacets()).catch(()=>null):Promise.resolve(null);
  let generation=0;
  async function load(message='') {
    const request=++generation;
    let response, facetResponse;
    try {[response,facetResponse]=await Promise.all([ctx.api.request(path,{signal:ctx.signal}),systemFacets]);}catch { /* Retry below. */ }
    if(!current()||request!==generation)return;
    const data=response?.data||{},rows=data.items||[];
    const systemTree=facetResponse?.ok?(facetResponse.data?.systems||null):null;
    const incomplete=!response?.ok||data.partial;
    const types=[...new Set([...Object.keys(data.kindCounts||{}),filters.kind].filter(Boolean))].sort();
    const options=types.map(k=>`<option value="${esc(k)}" ${k===filters.kind?'selected':''}>${esc(k)}</option>`).join('');
    host.innerHTML=`<form class="work-filters">${workFilters({...filters,systems:systemTree},data.facets)}
      <label>${t('类型')}<select class="inp" data-trace-kind name="kind"><option value="">${t('全部类型')}</option>${options}</select></label>
      <label>${t('搜索')}<input class="inp" type="search" name="q" value="${esc(filters.q||'')}"></label>
      <button class="btn btn-secondary sm">${t('筛选')}</button>
      ${Object.keys(filters).length?`<a class="lk" href="#/work-traces">${t('清除筛选')}</a>`:''}</form>
      ${overview(data,filters)}
      <div class="small faint" data-trace-note role="status">${esc(message)}</div>
      ${incomplete?`<p role="alert">${t('部分工作报告暂不可读')} <button class="btn btn-secondary sm" data-trace-retry>${t('重试')}</button></p>`:''}
      <section class="workspace-surface">${rows.length?
        `<ul class="workspace-list">${rows.map((row,index)=>reportRow(row,index,from)).join('')}</ul>`:
        incomplete?'':`<p class="workspace-document small faint">${t('暂无工作报告')}</p>`}
        ${listPagerHtml(route,filters,data)}</section>`;
    host.querySelector('[data-trace-retry]')?.addEventListener('click',ev=>{ev.currentTarget.disabled=true;void load();});
    const form=host.querySelector('form');
    form.onsubmit=ev=>{
      ev.preventDefault();
      const fields=Object.fromEntries(new FormData(form));
      ctx.go(listRoute(route,{...(!fields.kind && {category:filters.category,result:filters.result}),...fields}));
    };
    form.querySelector('select').onchange=()=>form.requestSubmit();
    for(const button of host.querySelectorAll('[data-trace-clean]')){
      button.addEventListener('click',()=>void clean(rows[Number(button.dataset.traceClean)],button));
    }
  }

  async function clean(row, button) {
    button.disabled = true;
    const ok = await confirmModal({ title: tr('清理工作报告'), confirmText: tr('清理'), danger: true,
      body: esc(tr('将清理以下记录')) + '<p><code>' + esc([row.kind, row.scope, row.name].join('/')) + '</code></p>' });
    if (!current() || !ok) {
      button.disabled = false;
      if (current()) button.focus({ preventScroll: true });
      return;
    }
    let response;
    try {
        response = await ctx.api.deleteObject(row.kind, row.scope, row.name, row.resourceVersion,
          { fieldManager: 'console:work-traces', reasonRef: 'work-traces:cleanup' });
    } catch { /* Keep the selected row available for retry. */ }
    if (!current()) return;
    if (response?.ok) {
      await load(tr('已清理'));
    } else if (response?.status === 404) {
      await load(tr('记录已不存在或无法清理'));
    } else if (response?.status === 409) {
      await load(tr('记录已更新，请核对后重新清理'));
    } else {
      button.disabled = false;
      host.querySelector('[data-trace-note]').textContent = tr('清理失败') + (response?.status ? ' · HTTP ' + response.status : '');
    }
  }

  await load();
}
