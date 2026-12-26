import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listRoute } from '../core/paged-list.js';
import { systemTreeLabel, systemTreeOrder } from '../core/system-tree.js';

const t = key => esc(tr(key));
const names = {scope:'Scope', system:'系统', tag:'标签', category:'分类', source:'来源'};
const sourceNames = {workflow:'Workflow', chat:'Chat', manual:'手动', unknown:'未知来源'};

export function workFilters(values, facets = {}, keys = ['scope','system','tag']) {
  return keys.map(key => {
    const value = values[key] || '';
    let options = Object.keys(facets?.[key] || {}).sort();
    let labels = facets?.[key] || {};
    if (key === 'system' && values.systems) {
      const allowed = new Set(options);
      const ordered = systemTreeOrder(values.systems).filter(row => allowed.has(row.name));
      const rest = options.filter(name => !ordered.some(row => row.name === name));
      options = [...ordered.map(row => row.name), ...rest];
      labels = Object.fromEntries(options.map(name => [name, ordered.find(row => row.name === name)
        ? systemTreeLabel(ordered.find(row => row.name === name)) : (labels[name] || name)]));
    }
    if (key==='source') return `<label>${t(names[key])}<select name="source" class="inp">
      <option value="">${t('全部')}</option>${Object.entries(sourceNames).map(([k,v]) =>
        `<option value="${k}"${value===k?' selected':''}>${t(v)}</option>`).join('')}</select></label>`;
    return `<label>${t(names[key])}<input class="inp" type="search" name="${key}" list="work-${key}"
      placeholder="${t('全部')}" value="${esc(value)}" autocomplete="off"></label>
      <datalist id="work-${key}">${options.map(v=>`<option value="${esc(v)}">${esc(labels[v])}</option>`).join('')}</datalist>`;
  }).join('');
}

export function workLabels(row) {
  return `<span class="work-labels" aria-label="${esc([row.scope,row.system,...(row.tags||[])].filter(Boolean).join(' · '))}"><span>Scope · ${esc(row.scope || '—')}</span>
    <span>${t('系统')} · ${esc(row.system || tr('未标注'))}</span>${(row.tags||[]).map(tag=>`<span class="chip tiny topic">${esc(tag)}</span>`).join('')}</span>`;
}

export function runLink(row) {
  if (!row.run) return '';
  const route = row.workflow ? 'wf/'+encodeURIComponent(row.workflow)+'/r/'+encodeURIComponent(row.run)
    : listRoute('workflows',{run:row.run});
  return `<a class="lk" href="#/${esc(route)}">${esc(row.workflow || 'Workflow')} #${esc(String(row.run))}</a>`;
}

export function proposalWork(row) {
  const landed = row.status==='landed' || !!row.landedAt;
  const accepted = landed || row.status==='approved';
  let source=t(sourceNames[row.source] || '未知来源');
  if (row.source==='workflow' && row.sourceRun) source=runLink({run:row.sourceRun});
  if (row.source==='chat' && row.sourceSession) {
    const id=row.sourceSession;
    source=id.startsWith('intake-sess-') ? 'Chat #'+esc(id) :
      `<a class="lk" href="#/session/${encodeURIComponent(id)}">Chat #${esc(id)}</a>`;
  }
  return `<div class="work-meta small">
    <span class="chip tiny acc">${esc(row.category || tr('未分类'))}</span>
    <span>${t('来源')} · ${source}</span>
    <span class="chip tiny ${accepted?'ok':'mute'}">${t(accepted?'已接受':row.status==='rejected'?'已拒绝':'待接受')}</span>
    <span class="chip tiny ${landed?'ok':'mute'}">${t(landed?'已落地':'未落地')}</span>${workLabels(row)}</div>`;
}
