import { icon } from '../library/icons.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

export function dashboard(runs, groups, counts, waiting, sessions, page, labels) {
  const active = runs.filter(row => row.status === 'running');
  const total = Object.values(counts).reduce((sum, rows) => sum + rows.length, 0);
  const stats = [
    ['用户任务', page?.count ?? page?.total ?? total, 'obj', 'tasks'],
    ['运行中的流程', active.length, 'workflows', 'workflows?status=running'],
    ['待处理审批', waiting, 'approvals', 'approvals'],
    ['会话', sessions, 'chatlist', 'chatlist'],
  ];
  const values = page?.phaseCounts ? Object.entries(page.phaseCounts).sort((a,b)=>b[1]-a[1]).map(([id,n])=>
    [id,labels[id]?.label || id || tr('未设置'),n]) : groups.map(({id,label})=>[id,label,counts[id].length]);
  const bar = values.map(([id,label,n])=>'<div data-task-group="' + esc(id) + '"><span>' + esc(label) + '</span>' +
    '<meter min="0" max="' + Math.max(1,page?.phaseCounts?page.count:total) + '" value="' + Number(n) + '" aria-label="' + esc(label) +
    '"></meter><strong>' + Number(n) + '</strong></div>').join('');
  return '<section class="task-dashboard"><div class="dash-stats">' + stats.map(([label,n,glyph,link]) =>
    '<a href="#/' + link + '">' + icon(glyph) + '<span>' + esc(tr(label)) + '</span><strong>' + esc(n) + '</strong></a>').join('') +
    '</div><div class="dash-columns"><section class="dash-chart"><h2>' + esc(tr(page?.phaseCounts?'任务状态分布':'本页任务分布')) + '</h2>' + (bar || '<p class="faint">' + esc(tr('暂无任务')) + '</p>') +
    '</section><section class="dash-runs"><h2>' + esc(tr('近期流程')) + '<a href="#/workflows">' + esc(tr('查看全部')) +
    '</a></h2>' + '<div data-recent-runs>' + runLinks(runs) + '</div>' + '</section></div></section>';
}

function runLinks(runs) {
  const active = runs.filter(row=>row.status==='running');
  const latest = [...active, ...runs.filter(row => row.status !== 'running')].slice(0, 5).map(row =>
    '<a href="#/wf/' + encodeURIComponent(row.workflow) + '/r/' + Number(row.run) + '"><small>#' + Number(row.run) + '</small>' +
    '<span>' + esc(row.title || row.workflow) + '</span><small>' + esc(row.phase || row.status) + '</small></a>').join('');
  return latest || '<p class="faint">' + esc(tr('暂无运行记录')) + '</p>';
}

export async function refreshRuns(el,ctx) {
  const list = el.querySelector('[data-recent-runs]');
  if (!list || !ctx.api.workflowRunsPage) return;
  const r = await ctx.api.workflowRunsPage({view:'workspace',limit:5,showJudge:1}).catch(()=>null);
  if(!r?.ok || !list.isConnected || ctx.signal?.aborted || !Array.isArray(r.data?.runs)) return;
  list.innerHTML = runLinks(r.data.runs);
  const active = el.querySelector('.dash-stats a[href*="status=running"] strong');
  if (active && r.data.facets) active.textContent = String(r.data.facets.status?.running || 0);
}
