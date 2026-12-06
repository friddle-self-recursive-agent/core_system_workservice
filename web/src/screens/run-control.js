/* run-control.js —— #278 run 视图人工介入控制纯函数（零 DOM，node --test 直测）：
 *   1. manualControlCardHtml：挂起 run 的「手动继续」（跳过等待/重派节点）+「修改下一步」
 *      （计划项编辑 / 入参替换）控制卡——全部动作经 POST /v1/workflows/runs/{run}/manual-resume
 *      等写面落引擎通路，留痕（on=manual-resume history 行 + manual-* 介入点）。
 *   2. runManualActionsOf：挂起 run 可用动作集（skip/respawn；审批闸挂起不出本卡——
 *      批准走既有 ApprovalGranted 通路，不旁路状态机）。
 */
import { esc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

const MANUAL_SUSPEND_WHYS = ['service', 'inner-agent', 'connectops', 'nodeExecute', 'plan-session', 'fanout', 'escalate-pause'];

/** 挂起 run 的人工动作集：非审批闸挂起 = skip + respawn 可用；审批闸/终态/在途 = 空集
 * （审批闸挂起由 run-approval 批准/驳回通路承接——不旁路引擎状态机）。 */
export function runManualActionsOf(run) {
  if (!run || String(run.status || '') !== 'suspended') return [];
  const phase = String(run.phase || '');
  if (phase === 'AwaitingApproval') return []; // 审批闸——批准/驳回通路已有专属入口
  const why = String(run.suspendWhy || '');
  if (!MANUAL_SUSPEND_WHYS.includes(why)) return [];
  const acts = ['skip'];
  if (why !== 'fanout' || !(Array.isArray(run.subRuns) && run.subRuns.length)) acts.push('respawn');
  return acts;
}

/** 计划项编辑面板行（key + 新载荷 JSON textarea）——plan-run<N> 计划项面整项替换。 */
function planEditHtml(run, t) {
  const runNo = String(run.run != null ? run.run : '');
  return '<div style="margin-top:10px"><div class="panel-h">' + esc(t('修改下一步：计划项（WorkflowPlan/' + 'plan-run' + runNo + '）')) + '</div>' +
    '<div style="display:flex;flex-wrap:wrap;gap:6px;align-items:center;margin-top:6px">' +
    '<input class="mono" data-plan-key placeholder="' + esc(t('计划项 key（如 12）')) + '" style="width:160px">' +
    '<textarea class="mono small" data-plan-item rows="3" style="flex:1 1 320px" placeholder=\'{"key":"12","title":"…","involved":"Repository/org/repo#12"}\'></textarea>' +
    '</div>' +
    '<div style="margin-top:6px"><button type="button" class="btn btn-ghost sm" data-plan-save>' + esc(t('保存计划项（旧值→新值落痕）')) + '</button></div></div>';
}

/** 入参替换面板行（phase + params JSON textarea——重派/续行 spawn 载荷以人改后的为准）。 */
function nodeParamsEditHtml(run, t) {
  return '<div style="margin-top:10px"><div class="panel-h">' + esc(t('修改下一步：节点入参')) + '</div>' +
    '<div style="display:flex;flex-wrap:wrap;gap:6px;align-items:center;margin-top:6px">' +
    '<input class="mono" data-np-phase value="' + esc(String(run.phase || '')) + '" placeholder="' + esc(t('相位')) + '" style="width:160px">' +
    '<textarea class="mono small" data-np-params rows="3" style="flex:1 1 320px" placeholder=\'{"briefNote":"人工附加字段"}\'></textarea>' +
    '</div>' +
    '<div style="margin-top:6px"><button type="button" class="btn btn-ghost sm" data-np-save>' + esc(t('保存入参（旧值→新值落痕）')) + '</button></div></div>';
}

/** #278 人工介入控制卡：挂起 run 才渲染（非挂起=空串不装卡）。 */
export function manualControlCardHtml(run, tr0) {
  const t = tr0 || tr;
  const acts = runManualActionsOf(run);
  if (!acts.length) return '';
  const runNo = String(run.run != null ? run.run : '');
  const why = String(run.suspendWhy || '');
  const buttons = acts.map((a) => a === 'skip'
    ? '<button type="button" class="btn btn-primary sm" data-run-manual="skip">' + esc(t('手动继续（跳过等待）')) + '</button>'
    : '<button type="button" class="btn btn-ghost sm" data-run-manual="respawn">' + esc(t('重派本节点 session')) + '</button>'
  ).join(' ');
  return '<div class="card" data-run-control-card style="margin-bottom:16px">' +
    '<div class="card-h"><span class="h-title">' + esc(t('人工介入控制')) + '</span>' +
    '<span class="h-right">' + chip(t('挂起因由 ') + why, 'warn') + '</span></div>' +
    '<div class="card-b">' +
    '<div style="display:flex;flex-wrap:wrap;gap:8px;align-items:center">' + buttons +
    '<span class="small faint">' + esc(t('动作落痕：history on=manual-resume 行 + manual-resume/manual-respawn 介入点（主体+时间可溯）。')) + '</span>' +
    '</div>' +
    planEditHtml(run, t) +
    nodeParamsEditHtml(run, t) +
    '<div class="small faint" style="margin-top:8px">' + esc(t('审批闸挂起不在此放行——批准/驳回走审批通路（ApprovalGranted/ApprovalRejected），不旁路引擎状态机。')) + '</div>' +
    '<input type="hidden" data-run-control-run value="' + esc(runNo) + '">' +
    '</div></div>';
}
