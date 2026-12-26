import { actionBar, chip } from '../ui/kit.js';
import { icon } from '../library/icons.js';
import { dimensions, mountResource } from './system-resources.js';
import { planReason } from './plan-run-links.js';
import { esc } from '../core/format.js';
import { t } from '../core/i18n.js';
import { listRoute } from '../core/paged-list.js';
import { activityLabel } from './system-activity.js';
import { runStatusWord } from './run-identity.js';

const sortedNames = values => [...new Set(values.filter(Boolean))].sort();
const systemCount = count => count === 1 ? t('1 个系统') : count + t(' 个系统');
const options = (values, selected) => sortedNames(values).map(v =>
  `<option value="${esc(v)}"${selected === v ? ' selected' : ''}>${esc(v)}</option>`).join('');
const url = args => '#' + '/' + esc(listRoute('concepts', args));
const filters = ({scope='', q='', state=''}) => ({scope, q, state});
const displayState = s => s.aggregateState || s.state;
const assistSuffix = s => {
  if (s.state !== 'depending') return '';
  const version = s.assistVersion ? ' v' + Number(s.assistVersion) : '';
  const deps = (s.assistDependsOn || []).map(d => d.system + (d.version ? ' v' + Number(d.version) : '')).filter(Boolean);
  return version + (deps.length ? ' · ' + deps.join('、') : '');
};
export const systemStateLabel = s => (s.activity || s.stateLabel || displayState(s) || '未登记状态') + assistSuffix(s);
const label = systemStateLabel;

export function systemRows(data, facets) {
  const labels = new Map((data.lifecycle?.states || []).map(r => [r.state, r.label]));
  return (data.systems || []).map(s => {
    const f = facets?.systems?.[s.name] || {};
    const aggregateState = f.aggregateState || s.aggregateState || s.state;
    return {...s, parent:f.parent ?? s.parent ?? '', children:f.children || s.children || [], depth:f.depth || s.depth || 1,
      scopes:sortedNames(f.scopes?.length ? f.scopes : [s.scope]),
      aggregateState,
      activity:activityLabel(s),
      stateLabel:labels.get(aggregateState) || f.aggregateStateLabel || labels.get(s.state) || f.stateLabel};
  });
}

export function directory(rows, entry, unavailable) {
  const f = filters(entry);
  return `<div class="sm-filters">
    <label>Scope<select class="inp" data-filter="scope"><option value="">全部 Scope</option>${options([...rows.flatMap(s=>s.scopes), f.scope], f.scope)}</select></label>
    <label>系统状态<select class="inp" data-filter="state"><option value="">全部状态</option>${options([...rows.map(s=>s.state), ...rows.map(s=>displayState(s)), f.state],f.state)}</select></label>
    <label>搜索系统<input class="inp" type="search" data-filter="q" placeholder="输入系统名称" value="${esc(f.q)}"></label>
    <button class="btn btn-secondary" data-clear-filters>清空筛选</button>
    <span data-count aria-live="polite"></span></div>
    ${unavailable ? '<p class="note">系统列表读取失败，可刷新重试。</p>' : ''}
    <div class="sm-list" data-directory></div>`;
}

export function systemTreeRows(results, criteria) {
  if (!results.length) return '<p class="sm-empty">没有匹配的系统，请调整筛选条件。</p>';
  const byName = new Map(results.map(s => [s.name, s]));
  const children = new Map();
  const roots = [];
  for (const row of results) {
    const parent = row.parent && byName.has(row.parent) ? row.parent : '';
    if (parent) {
      if (!children.has(parent)) children.set(parent, []);
      children.get(parent).push(row);
    } else {
      roots.push(row);
    }
  }
  const byNameOrder = (a, b) => a.name.localeCompare(b.name);
  roots.sort(byNameOrder);
  const rowHtml = (row, depth) => `<a class="sm-link" href="${url({...criteria,system:row.name})}">
      <strong>${esc(row.name)}</strong><small>${esc(row.scopes.join(' · ') || '—')}</small>
      <span class="sys-state" data-status="${esc(displayState(row))}">${esc(label(row))}</span><span aria-hidden="true">›</span>
    </a>`;
  const render = (row, depth) => {
    const kids = (children.get(row.name) || []).sort(byNameOrder);
    if (!kids.length) return `<div class="sm-node" data-depth="${depth}">${rowHtml(row, depth)}</div>`;
    return `<details class="sm-node sm-group" open data-depth="${depth}">
      <summary>${rowHtml(row, depth)}</summary>
      <div class="sm-children" data-depth="${depth + 1}">${kids.map(k => render(k, depth + 1)).join('')}</div>
    </details>`;
  };
  return roots.map(r => render(r, 0)).join('');
}

export function bindDirectory(root, rows) {
  const fields = Array.from(root.querySelectorAll('[data-filter]'));
  const draw = (sync = true) => {
    const f = Object.fromEntries(fields.map(i=>[i.dataset.filter,i.value]));
    const pool = f.state === 'delete' ? rows : rows.filter(s => s.state !== 'delete');
    const results = pool.filter(s=>(!f.scope || s.scopes.includes(f.scope)) && (!f.state || displayState(s)===f.state) &&
      s.name.toLowerCase().includes(f.q.trim().toLowerCase()));
    root.querySelector('[data-count]').textContent = `${results.length} / ${systemCount(rows.length)}`;
    root.querySelector('[data-directory]').innerHTML = systemTreeRows(results, f);
    if (sync && globalThis.location?.hash?.startsWith('#/concepts')) {
      globalThis.history?.replaceState(globalThis.history.state, '', '#/' + listRoute('concepts',f));
    }
  };
  for (const input of fields) input[input.tagName==='SELECT' ? 'onchange' : 'oninput'] = ()=>draw();
  root.querySelector('[data-clear-filters]').onclick = ()=>{ for(const i of fields) i.value=''; draw(); };
  draw(false);
}

export function systemEnvironmentsHtml(environments) {
  const list = Array.isArray(environments) ? environments.filter(e => e && e.name) : [];
  if (!list.length) return '';
  const multi = list.length > 1;
  return `<p class="sm-environments" data-system-environments data-multi="${multi ? '1' : '0'}">` +
    `<span class="faint">${esc(t(multi ? '多环境状态' : '环境'))}</span>` +
    `<span class="sm-env-values">` +
    list.map(e => chip(e.name + ' · ' + (e.status || 'pending'), e.status === 'synced' ? 'ok' : 'warn', true,
      `data-env="${esc(e.name)}" title="${esc((e.docs || []).join('、'))}"`)).join('') + '</span></p>';
}

export function systemDetail(s, entry, rules, plan, operations) {
  const next = rules?.find(r=>r.state===s.state)?.next || [];
  const route = tab => url({...filters(entry),system:s.name,tab});
  const tab = entry.tab || 'overview';
  const tabs = { ...dimensions, overview:['运行状态','concepts'], plans:['变更计划','tasks'],
    workflows:['相关工作流','workflow-design'], reports:['运行记录','workflows'], workReports:['工作报告','report'] };
  const sections = [['系统',['overview','documents','plans','workflows','proposals']],
    ['关联对象',['providers','agents','aliases','pools','secrets']],
    ['运行时',['reports','events','workReports','approvals','sessions']]];
  const navigation = sections.map(([label,keys])=>'<section><h3>'+esc(t(label))+'</h3>'+keys.map(k=>
    '<a class="btn btn-ghost" href="'+route(k)+'"'+(tab===k?' aria-current="page"':'')+'>'+icon(tabs[k][1])+esc(t(tabs[k][0]))+'</a>'
  ).join('')+'</section>').join('');
  const parent = s.parent ? `<a class="lk" href="${url({...filters(entry), system:s.parent})}">${esc(s.parent)}</a>` : `<span class="faint">${esc(t('无（根系统）'))}</span>`;
  const childLinks = (s.children || []).map(c => `<a class="sm-child" href="${url({...filters(entry), system:c})}">${esc(c)}</a>`).join('');
  const children = childLinks || `<span class="faint">${esc(t('无'))}</span>`;
  const scopes = (s.scopes || []).filter(Boolean).map(v => `<span class="sm-scope">${esc(v)}</span>`).join('') || `<span class="faint">—</span>`;
  return `<a class="sm-back lk" href="${url(filters(entry))}"><span aria-hidden="true">←</span>${esc(t('返回系统管理'))}</a>
    <section class="sm-summary">
    <div class="sm-head"><h2>${esc(s.name)}</h2>
      <span class="sys-state" data-status="${esc(displayState(s))}">${esc(label(s))}</span></div>
    <dl class="sm-facts">
      <div class="sm-fact"><dt>${esc(t('上级系统'))}</dt><dd>${parent}</dd></div>
      <div class="sm-fact"><dt>${esc(t('下级系统'))}</dt><dd class="sm-child-links">${children}</dd></div>
      <div class="sm-fact"><dt>${esc(t('Scope'))}</dt><dd>${scopes}</dd></div>
      ${systemEnvironmentsHtml(s.environments)}
    </dl>
    ${s.reason ? `<p class="sm-reason">${planReason(s.reason, plan?.stages)}</p>` : ''}
    ${s.state==='waiting' ? `<p class="sm-reason sm-queue" data-system-queue>${esc(t('等待同步'))} · ${esc(t('波次'))} ${esc(s.wave || '—')} · ${esc(t('队列'))} ${esc(String(s.queuePosition ?? '—'))} · ${esc(t('合并修订'))} ${esc(String(s.queuedRevisions ?? 0))}${s.latestRevision ? ` · ${esc(String(s.latestRevision).slice(0, 12))}` : ''}</p>` : ''}
    ${s.state==='depending' ? `<p class="sm-reason sm-assist">${esc(t('等待协助'))} · ${esc(t('版本'))} v${esc(String(s.assistVersion ?? '—'))}${(s.assistDependsOn || []).map(d => ` <span class="chip tiny mute">${esc(d.system)} · v${esc(String(d.version))}${d.report ? ' · ' + esc(d.report) : ''}</span>`).join('')}</p>` : ''}
    <div class="sm-summary-actions">${actionBar('system-actions', [
      {label:'文档对齐',route:listRoute('document-alignment',{system:s.name})},
      next.length && {label:'修改状态',variant:'primary',attrs:'data-edit-state'},
      operations?.some(o => o.name === 'rename') && {label:'重命名系统',attrs:'data-rename-system'},
      s.state==='outofsync' && next.includes('syncing') && {label:'重试同步',attrs:'data-system="'+esc(s.name)+'" data-switch="syncing"'},
      {label:'状态规则',route:'designdoc/cored-builtin/concepts%2Fsystem-lifecycle.md'},
      next.includes('disable') && {label:'暂停',more:true,attrs:'data-system="'+esc(s.name)+'" data-switch="disable"',title:t('暂停新任务，保留在途任务回执')},
    ])}</div>
    ${tab==='plans' && s.state==='syncing' && s.planPhase==='AwaitingEvidence' && s.stageRun>0 ? `<details class="sm-extra">
      <summary>补报执行机失败证据 · #${esc(s.stageRun)}</summary>
      <p>请先核实本次执行机日志、进程已退出、工作区已解锁且未交付。未产生会话时填 launchFailure。已有失败回执但缺执行机观察时填 sessionFailure 和原 session。两种证据只能选一种。</p>
      <p>请提供本次尝试的标识、执行机、观察时间和锁状态。证据中填写退出时间 finishedAt 和原始日志摘要 logSHA256。无法确认时请保留现场。提交后由 SystemLoop 发起恢复询问。</p>
      <label>执行机观察记录（JSON）<textarea class="inp" rows="6" data-launch-report maxlength="8192" placeholder="仅填写结构化观察和日志摘要值，请勿粘贴日志正文或凭据"></textarea></label>
      <button type="button" class="btn btn-secondary" data-launch-submit>提交失败证据</button>
      <p role="status" data-launch-feedback></p></details>` : ''}
    </section>
    <div class="sm-dimensions"><nav class="sm-tabs" aria-label="系统详情">${navigation}</nav>
    <div><section data-system-panel></section>${tab==='plans'?'<div data-plans></div>':''}</div></div>`;
}

function workflowPanel(data,s) {
  const entries=new Set((data.nodes || []).filter(n=>n.kind==='Workflow' && n.owner===s.name).map(n=>n.id));
  const shared=new Map();
  const labels={bootstrap:'初始化',development:'开发',operations:'维护',deployment:'部署',verification:'验证'};
  const bindings=data.systemWorkflows?.[s.name];
  for(const [stage,label] of Object.entries(labels)) {
    const refs=bindings?.[stage] || [];
    for(const ref of refs) {
      entries.add(ref);
      if(!shared.has(ref)) shared.set(ref,[]);
      shared.get(ref).push(t(label) + (refs.length>1 ? ' · '+t('绑定冲突') : ''));
    }
  }
  for(const plan of data.plans || []) {
    for(const stage of plan.stages || []) if(stage.system===s.name && stage.workflow) entries.add(stage.workflow);
  }
  return `<div class="cg-bar"><h3>相关工作流</h3><a class="lk" href="#/workflows?system=${encodeURIComponent(s.name)}">查看运行记录 ↗</a></div>` +
    (Array.from(entries).sort().map(ref=>{
      const parts=ref.split('/');
      return `<div class="sm-row"><a class="lk" href="#/obj/${parts.map(encodeURIComponent).join('/')}">${esc(ref)}</a>
        ${shared.has(ref) ? `<span class="faint">${esc(t('系统子树默认')+' · '+shared.get(ref).join('、'))}</span>` : ''}
        <a class="btn btn-secondary sm" href="#/workflows?system=${encodeURIComponent(s.name)}&amp;wf=${encodeURIComponent(parts.at(-1))}">查看运行</a></div>`;
    }).join('') || '<p>暂无关联的工作流。</p>');
}

async function reports(panel, api, s, page=1) {
  panel.innerHTML='<p>正在读取运行记录…</p>';
  const r=await api.workflowRunsPage({view:'workspace',system:s.name,limit:20,page,showJudge:1}).catch(()=>null);
  if(!r?.ok) { panel.textContent='运行报告读取失败，请刷新重试。';return; }
  const {runs=[],pages}=r.data;
  panel.innerHTML=`<div class="cg-bar"><h3>运行与报告</h3><a class="lk" href="#/work-traces?system=${encodeURIComponent(s.name)}">查看系统工作报告 ↗</a></div>`+(runs.filter(x=>x.system===s.name).map(run=>{
    const path=`#/wf/${encodeURIComponent(run.workflow)}/r/${Number(run.run)}`;
    return `<div class="sm-row"><a class="lk" href="${path}">#${Number(run.run)}　${esc(run.workflow)}</a>
      <span>${esc(runStatusWord(run))}</span><a class="btn btn-secondary sm" href="${path}">执行详情</a>
      ${run.involved?.startsWith('ChangePlan/') ? `<a class="btn btn-secondary sm" href="${path}?tab=acceptance">查看验收报告</a>` : ''}</div>`;
  }).join('') || '<p>暂无相关运行。</p>')+ (pages>1 ? `<div class="cg-bar"><button class="btn btn-secondary" data-prev ${page===1?'disabled':''}>上一页</button>${page} / ${pages}<button class="btn btn-secondary" data-next ${page>=pages?'disabled':''}>下一页</button></div>`:'');
  if(pages>1) for(const [sel,num] of [['[data-prev]',page-1],['[data-next]',page+1]]) panel.querySelector(sel).onclick=()=>reports(panel,api,s,num);
}

export async function bindDetail(root,api,data,s,entry) {
  const panel=root.querySelector('[data-system-panel]');
  const submit=root.querySelector('[data-launch-submit]');
  if(submit) submit.onclick=async()=>{
    const message=root.querySelector('[data-launch-feedback]');
    const input=root.querySelector('[data-launch-report]');
    let report;
    try { report=JSON.parse(input.value); }
    catch { message.textContent='请输入有效的 JSON。';return; }
    if(report?.plan!==s.stateReceipt || report?.run!==s.stageRun || !!report.launchFailure === !!report.sessionFailure || (report.sessionFailure && (typeof report.session!=='string' || !report.session.trim()))) {
      message.textContent='请核对当前计划、运行编号和证据类型。已产生会话时还需填写原 session。';return;
    }
    submit.disabled=true;
    const result=await api.reportLaunchFailure(report).catch(()=>null);
    if(result?.ok) {
      input.value='';
      message.textContent='已记录失败证据。请刷新计划并查看恢复询问。';
    } else {
      submit.disabled=false;
      message.textContent=result?.data?.error || result?.error || '提交失败，请核对观察记录和当前阶段。';
    }
  };
  if(entry.tab==='plans') return;
  if(entry.tab==='workflows') { panel.innerHTML=workflowPanel(data,s);return; }
  if(entry.tab==='reports') return reports(panel,api,s);
  const key = entry.tab === 'workReports' ? 'reports' : entry.tab;
  if (Object.hasOwn(dimensions,key)) return mountResource(panel, api, key, {system:s.name,nodes:data.nodes});
  panel.innerHTML='<p>正在读取实例与指标…</p>';
  const result=await api.systemObservations?.(s.name).catch(()=>null);
  if(!result?.ok || result.data?.system!==s.name) {
    panel.textContent='运行状态读取失败，请刷新重试。';return;
  }
  const {instances=[],metrics=[]}=result.data;
  const scopes=sortedNames([...instances.map(i=>i.scope),...metrics.map(m=>m.scope)]);
  const current=scopes.includes(entry.scope) ? entry.scope : '';
  panel.innerHTML=`<div class="cg-bar"><h3>运行状态</h3><span></span><label>指标 Scope
    <select class="inp" data-metric-scope><option value="">全部 Scope</option>${options(scopes,current)}</select></label><button class="btn btn-secondary sm" data-refresh-observations>刷新状态</button></div>
    <div data-observations aria-live="polite"></div>`;
  const select=panel.querySelector('select');
  const draw=()=>{
    const match=x=>!select.value||select.value===x.scope;
    const services=instances.filter(match);
    const samples=metrics.filter(match);
    const when=v=>v && Number.isFinite(Date.parse(v)) ? new Date(v).toLocaleString() : '—';
    panel.querySelector('[data-observations]').innerHTML=`<div class="sm-observations"><section><h4>实例与心跳</h4>${
      services.map(i=>`<div class="sm-row"><strong>${esc(i.name)}</strong><small>${esc(i.scope)}</small>
        <span>${esc(i.phase || '状态未知')}</span><span>${i.fresh?'心跳正常':i.lastHeartbeat?'心跳过期':'暂无心跳'}</span>
        <small>${esc(when(i.lastHeartbeat))}</small></div>`).join('') || '<p class="faint">此范围暂无实例回执。</p>'}
      </section><section><h4>系统指标</h4>${samples.map(m=>`<div class="sm-row"><strong>${esc(m.name)}</strong>
        <small>${esc(m.scope)}${m.instance?' · '+esc(m.instance):''}</small><b>${Number.isFinite(m.value)?esc(String(m.value)):'暂无样本'}</b>
        ${m.at?`<small>${esc(when(m.at))}</small>`:''}</div>`).join('') || '<p class="faint">此范围未接入系统指标。</p>'}</section></div>`;
  };
  panel.querySelector('[data-refresh-observations]').onclick=()=>bindDetail(root,api,data,s,{...entry,scope:select.value});
  select.onchange=draw;draw();
}
