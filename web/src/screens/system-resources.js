import { esc, fmtAbs } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listQuery, listRoute, listStateOf } from '../core/paged-list.js';
import { icon } from '../library/icons.js';
import { docRoute, objRoute } from '../render/chips.js';
import { designDocRoute } from './design-navigation.js';
import { approvalRecordHtml } from './approval-record.js';
import { workspaceHeading } from './workspace-heading.js';

const t = key => esc(tr(key));
const link = (path, text) => '<a href="#/' + esc(path) + '">' + esc(text) + '</a>';
const activity = {
  events: ['事件','events','事件中心'],
  reports: ['报告','work-traces','工作报告'],
  approvals: ['审批事件','approvals','处理审批'],
  sessions: ['Agent 会话','chatlist','对话与归档'],
};
export const dimensions = {
  documents: ['设计文档','designdoc'], providers: ['Provider','system/providers'], agents: ['Agent','agent-design'],
  aliases: ['Alias','aliases'], pools: ['Pool','system/pools'], workflows: ['Workflow','workflow-design'],
  secrets: ['秘密引用','secrets'], proposals: ['提案','proposals'],
  ...Object.fromEntries(Object.entries(activity).map(([key,[name]]) => [key,[name,key]])),
};

const facets = {
  events: ['level','级别', ['debug','info','warn','error','fatal']],
  approvals: ['decision','审批结果', ['granted','rejected']],
  reports: ['category','分类',['run','verification','diff','bug','plan','other']],
  proposals: ['status','状态',['draft','submitted','approved','rejected','landed']],
};
const facetNames = { granted:'通过', rejected:'驳回', run:'运行', verification:'验收报告', diff:'差异', bug:'缺陷', submitted:'待审批', approved:'已批准', draft:'草稿', landed:'已落地', plan:'计划', other:'其他' };
const object = r => objRoute(r.kind, r.scope, r.name);
const groupKey = r => r.scope + '/' + r.name;
const rowViews = {
  documents: r => [r.title || r.path, [r.docType,r.path], designDocRoute(r), r.updatedAt],
  providers: r => [r.name, [r.scope,r.system === 'all' ? tr('共享') : r.system], objRoute('Provider',r.scope,r.name)],
  aliases: r => [r.name,[r.scope],listRoute('aliases',{q:'Alias/'+groupKey(r)})],
  pools: r => [r.name,[r.scope],listRoute('system/pools',{object:groupKey(r)})],
  workflows: r => [r.name,[r.scope],objRoute('Workflow',r.scope,r.name)],
  agents: r => [r.name, [r.scope], listRoute('system/agents',{object:groupKey(r)})],
  secrets: r => [r.name, r.providers || [], listRoute('secrets',{name:r.name}), r.updatedAt],
  proposals: r => [r.title || r.name, [r.name,r.status], listRoute('proposals/' + encodeURIComponent(r.name),{scope:r.scope}),r.createdAt],
  events: r => [r.type, [r.involved,r.source,r.scope], 'event/' + encodeURIComponent(r.eventId),r.ts,r.level],
  reports: r => [r.alias || r.title || r.name || r.workflow, [r.kind,r.system,r.unit,r.run ? '#' + r.run : ''],
    r.kind === 'Report' ? object(r) : r.run ? (r.workflow ? 'wf/' + encodeURIComponent(r.workflow) + '/r/' + Number(r.run) : listRoute('workflows',{run:r.run})) : object(r),
    r.startedAt,r.status || r.category],
  sessions: r => [r.node || r.name, [r.workflow,r.run ? '#' + r.run : '',r.scope],docRoute('SessionLog',r.scope,r.name),r.capturedAt,r.status || r.phase],
};

export function resourceRows(key, rows) {
  if (key === 'approvals') return rows.map(row => approvalRecordHtml(row)).join('');
  return '<ul class="resource-list">' + rows.map(row => {
    const [title, meta, path, time, state] = rowViews[key](row);
    return '<li>' + icon(dimensions[key][1]) + '<div>' + link(path,title) +
      '<small>' + esc(meta.filter(Boolean).join(' · ')) + '</small></div>' +
      (state ? '<span class="chip tiny mute">' + t(Object.hasOwn(facetNames,state) ? facetNames[state] : state) + '</span>' : '') +
      (time ? '<time>' + esc(fmtAbs(time)) + '</time>' : '') + '</li>';
  }).join('') + '</ul>';
}

async function resources(api, key, query, signal, nodes) {
  const {system,q,cursor,offset,node} = query;
  const opts = {signal};
  const facet = facets[key]?.[0];
  const base = {system,q,cursor,...(facet ? {[facet]:query[facet]} : {})};
  const paths = {
    documents: listQuery('v1/design-docs',{...base,view:'catalog'}),
    reports: listQuery('v1/work-reports',base),
    proposals: listQuery('v1/proposals',base),
    events: listQuery('v1/events',{...base,view:'catalog',sort:'time-desc'}),
    sessions: listQuery('v1/objects/SessionLog',{...base,node,view:'runs'}),
    approvals: listQuery('v1/approvals',{...base,offset},21),
    providers: listQuery('v1/objects/Provider',base),
    secrets: listRoute('v1/secrets',{system,view:'providers'}),
  };
  const filter = value => String(value).toLowerCase().includes((q || '').toLowerCase());
  const kind = {agents:'Agent',pools:'Pool',aliases:'Alias',workflows:'Workflow'}[key];
  if (kind) {
    if (!Array.isArray(nodes)) throw new Error('graph');
    const targets = new Set(nodes.filter(n => n.owner === system).flatMap(n => (n.links || []).map(link=>link.to)));
    const refs = nodes.filter(n => n.kind===kind && (n.owner===system || targets.has(n.id)))
      .map(n => ({scope:n.scope,name:n.name})).filter(r=>r.name && filter(groupKey(r)));
    return {rows:refs};
  }
  const response = await api.request(paths[key],opts);
  if (!response?.ok) throw new Error('read');
  const data = response.data;
  if (key === 'secrets') return { rows: (data.secrets || []).filter(r => !r.name.startsWith('document/') &&
    (r.system === system || r.providers?.length) && filter([r.name,...(r.providers || [])].join(' '))) };
  if (key === 'approvals') return {rows:data.approvals.slice(0,20), more:data.approvals.length>20};
  const rows = data.items || data.objects || data.events || data.docs || data.proposals;
  if (!Array.isArray(rows)) throw new Error('shape');
  return {rows, more:data.hasMore, next:data.nextCursor, partial:data.partial};
}

// The global runtime page, per-system view and tree use identical queries.
export async function mountResource(host, api, key, {system='',nodes=[],compact=false,signal,initial={}}={}) {
  const [name] = dimensions[key];
  const state = {system, q:initial.q || ''};
  const facet = facets[key];
  const select = facet ? '<select class="inp" name="' + facet[0] + '" aria-label="' + t(facet[1]) + '"><option value="">' +
    t(facet[1]) + ' · ' + t('全部') + '</option>' + facet[2].map(id => '<option value="' + id + '">' +
      t(facetNames[id] || id) + '</option>').join('') + '</select>' : '';
  const full = activity[key] ? listRoute('activity/'+key,{system}) : key === 'documents' ? listRoute('designdoc',{system}) :
    key === 'providers' ? listRoute('concepts',{system,tab:key}) : key === 'proposals' ? listRoute('proposals',{system}) : '';
  const locked = !!system || compact;
  host.innerHTML = '<div class="resource-panel">' + (compact ? '' : '<form class="resource-tools">' +
    (!locked || initial.global ? '<select class="inp" name="system" aria-label="' + t('系统') + '"><option value="">' +
      t('全部系统') + '</option>' + (system ? '<option selected>' + esc(system) + '</option>' : '') + '</select>' : '') +
    select + (key === 'sessions' ? '<input class="inp" name="node" placeholder="' + t('节点') + '" aria-label="' + t('节点') + '">' : '') +
    '<input class="inp" type="search" name="q" value="' + esc(state.q) + '" aria-label="' + t('搜索') + '" placeholder="' +
    t('搜索') + ' ' + t(name) + '"><button class="btn btn-secondary sm">' + t('筛选') + '</button>' +
    '<button type="reset" class="btn btn-ghost sm">' + t('重置') + '</button></form>') +
    '<div data-resource-content aria-live="polite"></div></div>';
  const form = host.querySelector('form');
  const box = host.querySelector('[data-resource-content]');
  const current = () => box.isConnected && !signal?.aborted;
  const systems = form?.querySelector('[name=system]');
  if (systems) void api.systemFacets?.().then(r => {
    if (!r?.ok || !current()) return;
    const rows = systemTreeOrder(r.data?.systems || {}).filter(row => row.name !== system);
    systems.insertAdjacentHTML('beforeend', rows.map(row => '<option value="' + esc(row.name) + '">' + esc(systemTreeLabel(row)) + '</option>').join(''));
  }).catch(()=>{});
  const history = [];
  let request = 0;
  async function draw() {
    const version = ++request;
    box.innerHTML = '<p role="status">' + t('读取中…') + '</p>';
    try {
      const data = await resources(api,key,state,signal,nodes);
      if (!current() || version !== request) return;
      const rows = compact ? data.rows.slice(0,6) : data.rows;
      const pager = (history.length || data.more) && !compact ? '<button class="btn btn-secondary sm" data-previous ' +
        (!history.length?'disabled':'') + '>' + t('上一页') + '</button><span>' + (history.length+1) + '</span>' +
        '<button class="btn btn-secondary sm" data-next ' + (!data.more?'disabled':'') + '>' + t('下一页') + '</button>' : '';
      box.innerHTML = (data.partial ? '<p role="status">' + t('部分工作报告暂不可读') + '</p>' : '') +
        (rows.length ? resourceRows(key,rows) : '<p>' + t('暂无匹配记录') + '</p>') +
        '<footer>' + pager + (compact && full ? link(full,tr('查看全部')) : compact && (data.rows.length>6 || data.more)
          ? link(listRoute('concepts',{system,tab:key}),tr('查看全部')) : '') + '</footer>';
      const prev = box.querySelector('[data-previous]'), next = box.querySelector('[data-next]');
      if (prev) prev.onclick = () => { Object.assign(state,history.pop()); void draw(); };
      if (next) next.onclick = () => {
        history.push({cursor:state.cursor,offset:state.offset});
        state.cursor = data.next; state.offset = history.length*20;
        void draw();
      };
    } catch {
      if (!current() || version !== request) return;
      box.innerHTML = '<p>' + t('读取失败') + ' <button class="btn btn-secondary sm">' + t('重试') + '</button></p>';
      box.querySelector('button').onclick = draw;
    }
  }
  if (form) {
    const apply = () => {
      history.length = 0;
      state.offset = state.cursor = '';
      for (const field of form.elements) if (field.name) state[field.name] = field.value.trim();
      if (initial.global && globalThis.location?.hash.startsWith('#/activity/')) {
        const url = listRoute('activity/'+key,state);
        globalThis.history.replaceState(null,'','#/'+url);
        host.closest('.activity-page').querySelectorAll('[data-activity]').forEach(a => {
          a.hash = '#/' + listRoute('activity/'+a.dataset.activity,{system:state.system});
        });
      }
      void draw();
    };
    for (const field of form.elements) if (field.name && initial[field.name]) state[field.name] = field.value = initial[field.name];
    form.onsubmit = e => {e.preventDefault();apply();};
    form.onchange = e => { if (e.target.tagName==='SELECT') apply(); };
    form.onreset = e => {e.preventDefault();for(const field of form.elements) if(field.name) field.value=''; apply();};
  }
  await draw();
}

export function render(el,ctx) {
  const key = Object.hasOwn(activity,ctx.params.dimension) ? ctx.params.dimension : 'events';
  if (key === 'approvals') {
    return import('./approvals.js').then(screen => {
      if (!ctx.signal?.aborted) return screen.render(el, ctx);
    });
  }
  const [title,route,caption] = activity[key];
  const query = listStateOf();
  const tabs = Object.entries(activity).map(([id,[name]]) => '<a data-activity="' + id + '" href="#/' +
    esc(listRoute('activity/'+id,{system:query.system})) + '"' + (key===id ? ' aria-current="page"' : '') + '>' +
    icon(dimensions[id][1]) + t(name) + '</a>').join('');
  el.innerHTML = '<div class="view-inner workspace-page activity-page">' +
    workspaceHeading(tr('运行时')+' · '+tr(title),'<a class="btn btn-secondary sm" href="#/' +
      esc(listRoute(route,key==='reports'?{system:query.system}:{})) + '">' + t(caption) + '</a>') +
    '<nav class="resource-tabs">' + tabs + '</nav><section class="workspace-surface" data-activity-list></section></div>';
  return mountResource(el.querySelector('[data-activity-list]'),ctx.api,key,{system:query.system,signal:ctx.signal, initial:{...query,global:true}});
}
