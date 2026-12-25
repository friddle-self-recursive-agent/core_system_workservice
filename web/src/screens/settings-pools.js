import { actionBar } from '../ui/kit.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listStateOf } from '../core/paged-list.js';
import { objRoute, involvedRoute } from '../render/chips.js';
import { chatEditRoute } from '../core/chat-edit-entry.js';
import { loadYaml } from '../render/md.js';
import { filterSearch } from '../render/list-filters.js';
import { readSettingsObjects } from './settings-objects.js';

const t = key => esc(tr(key));

function poolRow(pool, selected) {
  const {scope, name, editable, spec} = pool;
  const members = spec?.members || [];
  const path = objRoute('Pool',scope,name);
  const buttons = actionBar('pool-' + encodeURIComponent(scope + '/' + name), [
    {label:'查看 Scheme', route:path},
    editable && {label:'对话编辑', route:chatEditRoute({kind:'Pool',scope,name})},
    editable && {label:'编辑', route:path+'/edit'},
  ]);
  return '<details class="pool-row"' + (selected ? ' open' : '') + '><summary><b>' + esc(name) + '</b> · ' +
    esc(scope) + '<small>' + (spec ? esc(spec.type || 'Pool') + ' · ' + members.length + ' ' + t('个成员') : t('读取失败')) +
    '</small></summary><div class="pool-tools">' + buttons + '</div>' + members.map(member => {
      const route = involvedRoute(member.ref);
      return '<div class="pool-member">' + (route ? '<a href="#/' + esc(route) + '">' + esc(member.ref) + '</a>' : esc(member.ref)) +
        '<small>' + t('权重') + ' · ' + esc(member.weight ?? '—') + '</small></div>';
    }).join('') + '</details>';
}

export async function mountPools(host,ctx,admin) {
  host.innerHTML = '<div class="settings-tools"><h2>Pool</h2>' + filterSearch({label:tr('搜索模型池或成员')}) +
    '<a href="#/obj/Pool" class="btn btn-secondary sm">' + t('对象编辑器') + '</a></div><div data-pools></div>';
  const list = host.querySelector('[data-pools]'), search = host.querySelector('input');
  list.className = 'settings-empty';
  list.textContent = tr('读取中…');
  const result = await ctx.api.request('v1/objects/Pool?scope=',{signal:ctx.signal}).catch(()=>null);
  if (!list.isConnected || ctx.signal?.aborted) return;
  if (!result?.ok) {list.textContent = tr('读取失败');return;}
  const refs = result.data.objects || [];
  const reads = await readSettingsObjects(refs,ctx.signal,async r=>{
    const res = await ctx.api.object('Pool',r.scope,r.name,{signal:ctx.signal,editor:true});
    return res.ok ? {spec:loadYaml(res.data.content)?.spec,editable:admin && res.data.editable === true} : {};
  });
  if (!list.isConnected || ctx.signal?.aborted) return;
  const rows = refs.map((r,i)=>({...r,...reads[i].value}));
  const selected = listStateOf(host.ownerDocument.defaultView.location.hash).object;
  list.className = '';
  function paint() {
    const q = search.value.trim().toLowerCase();
    const filtered = rows.filter(r=>[r.scope,r.name,r.spec?.type,...(r.spec?.members || []).map(m=>m.ref)].join(' ').toLowerCase().includes(q));
    list.innerHTML = filtered.map((row,i)=>poolRow(row,selected ? row.scope+'/'+row.name===selected : !i)).join('') ||
      '<p class="settings-empty">' + t('暂无匹配记录') + '</p>';
  }
  search.oninput = paint;
  paint();
}
