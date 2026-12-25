/* run-control.js —— #278 run 视图人工介入控制 + #326 P0 重构（纯函数零 DOM，node --test 直测）：
 *   1. waitSummaryHtml：常规等待态一行说明（此刻发生了什么 + 你需不需要动手）——控制区只出这行；
 *   2. manualControlCardHtml：急救刀（手动继续/重派 session）只在卡死/超时态展开
 *      （isRunStuck——runRescueActionsOf 空集=不装卡）；计划项/节点入参换 schema 结构化表单
 *      （key/title/involved 分字段），提交前 diff 预览（planItemPreviewHtml）+ 确认；
 *   3. 动作经 POST /v1/workflows/runs/{run}/manual-resume 等写面落引擎通路，留痕
 *      （history on=manual-resume 行 + manual-* 介入点）；「变更留痕」人话（濃根退役）。
 */
import { esc, trunc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { waitSummaryOf, runRescueActionsOf } from './run-status.js';

/* ---------- schema 结构化表单（计划项：key/title/involved 分字段） ---------- */

/** 计划项结构化表单行（#326 P0：裸 JSON textarea 退役——分字段出表单）。 */
function planEditHtml(run, t) {
  const runNo = String(run.run != null ? run.run : '');
  return '<div class="mt-25"><div class="panel-h">' + esc(t('修改下一步：计划项（WorkflowPlan/plan-run' + runNo + '）')) + '</div>' +
    '<div class="d-grid gap-2 mt-15 kit-mw-520">' +
    '<label class="small">' + esc(t('计划项编号')) +

    '<input class="inp mono w-100 mt-05" data-plan-key placeholder="' + esc(t('如 12')) + '"></label>' +
    '<label class="small">' + esc(t('标题（这条计划要做什么）')) +
    '<input class="inp w-100 mt-05" data-plan-title></label>' +
    '<label class="small">' + esc(t('涉及对象（Repository/范围/名字#编号）')) +
    '<input class="inp mono w-100 mt-05" data-plan-involved placeholder="Repository/org/repo#12"></label>' +

    '</div>' +
    '<div class="mt-15"><button type="button" class="btn btn-ghost sm" data-plan-save>' + esc(t('保存计划项（保存前先看变更预览）')) + '</button></div></div>';
}

/** 节点入参结构化表单行（phase + 常用附加说明字段——不再裸 JSON）。 */
function nodeParamsEditHtml(run, t) {
  return '<div class="mt-25"><div class="panel-h">' + esc(t('修改下一步：节点执行参数')) + '</div>' +
    '<div class="d-grid gap-2 mt-15 kit-mw-520">' +
    '<label class="small">' + esc(t('执行阶段名')) +

    '<input class="inp mono w-100 mt-05" data-np-phase value="' + esc(String(run.phase || '')) + '"></label>' +
    '<label class="small">' + esc(t('人工补充说明（随执行一起下发）')) +
    '<input class="inp w-100 mt-05" data-np-note></label>' +

    '<label class="small">' + esc(t('其他参数（JSON，可选——不确定就留空）')) +
    '<textarea class="mono small w-100 mt-05" data-np-params rows="2"  placeholder=\'{"briefNote":"…"}\'></textarea></label>' +
    '</div>' +
    '<div class="mt-15"><button type="button" class="btn btn-ghost sm" data-np-save>' + esc(t('保存参数（保存前先看变更预览）')) + '</button></div></div>';
}

/* ---------- diff 预览（提交前确认） ---------- */

/** 从结构化表单收集计划项载荷（key/title/involved；空字段不进载荷）。 */
export function planItemFromForm(root) {
  const q = (s) => root && root.querySelector ? root.querySelector(s) : null;
  const val = (s) => String(((q(s) || {}).value) || '').trim();
  const item = {};
  const key = val('[data-plan-key]');
  const title = val('[data-plan-title]');
  const involved = val('[data-plan-involved]');
  if (key) item.key = key;
  if (title) item.title = title;
  if (involved) item.involved = involved;
  return { key, item };
}

/** 计划项 diff 预览行（人话 + 变更留痕口径；空差异=null 不装确认弹）。 */
export function planItemPreviewWords(current, next) {
  const cur = (current && typeof current === 'object') ? current : {};
  const nx = (next && typeof next === 'object') ? next : {};
  const rows = [];
  for (const k of ['key', 'title', 'involved']) {
    if (!(k in nx)) continue;
    const a = String(cur[k] != null ? cur[k] : '');
    const b = String(nx[k] != null ? nx[k] : '');
    if (a === b) continue;
    const label = k === 'key' ? '计划项编号' : (k === 'title' ? '标题' : '涉及对象');
    rows.push(label + '：' + (a || '（空）') + ' 改为 ' + (b || '（空）'));
  }
  if (!rows.length) return null;
  return rows;
}

/** 预览 HTML（确认弹窗体；data-plan-preview 锚测试）。 */
export function planItemPreviewHtml(rows, tr0) {
  const t = tr0 || tr;
  const list = Array.isArray(rows) ? rows : [];
  if (!list.length) return '';
  return '<div class="lh-18" data-plan-preview >' +
    '<div class="small faint">' + esc(t('提交前变更预览（保存后随介入点留变更记录，可追溯）：')) + '</div>' +
    list.map((r) => '<div class="small">· ' + esc(r) + '</div>').join('') + '</div>';
}

/** 节点入参 diff 预览词（phase 必填校验 + 说明词）。 */
export function nodeParamsPreviewWords(phase, params) {
  const ph = String(phase || '').trim();
  if (!ph) return { error: '执行阶段名未填——请先填阶段名再保存。', rows: null };
  const p = (params && typeof params === 'object' && Object.keys(params).length) ? params : {};
  const rows = ['执行阶段：' + ph];
  const note = String(p.briefNote || '');
  if (note) rows.push('人工补充说明：' + trunc(note, 80));
  const rest = Object.keys(p).filter((k) => k !== 'briefNote');
  if (rest.length) rows.push('其他参数：' + rest.map((k) => k + '=' + String(p[k])).join('、'));
  return { error: '', rows };
}

/* ---------- 控制卡 ---------- */

export function runRespawnLabel(run, t = tr) {
  return t(run?.suspendWhy === 'fanout' ? '重新派发子任务' : '重试当前节点');
}

/** #326 人工介入控制卡：常规等待态=一行说明（无急救刀）；卡死/超时态=说明+急救按钮+结构化编辑面。
 * 自动放行 run / 非挂起 run / 审批闸挂起=空串不装卡。 */
export function manualControlCardHtml(run, tr0) {
  const t = tr0 || tr;
  const r = run || {};
  if (!r || String(r.status || '') !== 'suspended') return '';
  if (String(r.phase || '') === 'AwaitingApproval') return ''; // 审批闸——批准/驳回通路有专属入口
  if (r.planManaged || r.runRequest?.stage) {
    const system = r.runRequest?.system || /^ChangePlan\/([^/]+)\//.exec(r.involved || '')?.[1];
    const route = '#/concepts?tab=plans' + (system ? '&system=' + encodeURIComponent(system) : '');
    return '<div class="mb-4"><a class="lk" href="' + esc(route) + '">' + esc(t('查看变更计划')) + '</a></div>';
  }
  const acts = runRescueActionsOf(r);
  const why = String(r.suspendWhy || '');
  if (!acts.length && !['service', 'inner-agent', 'connectops', 'nodeExecute', 'plan-session', 'fanout', 'escalate-pause', ''].includes(why)) return '';
  const runNo = String(r.run != null ? r.run : '');
  const summary = waitSummaryOf(r, t);
  const stuck = !!acts.length;
  const buttons = stuck
    ? '<div class="d-flex flex-wrap gap-2 align-items-center my-2">' +
      acts.map((a) => a === 'skip'
        ? '<button type="button" class="btn btn-primary sm" data-run-manual="skip">' + esc(t('手动继续（跳过等待）')) + '</button>'
        : '<button type="button" class="btn btn-ghost sm" data-run-manual="respawn">' + esc(runRespawnLabel(r, t)) + '</button>'
      ).join(' ') +
      '<span class="small faint">' + esc(t('急救操作会作废在途等待并留下操作记录——动作前会再弹确认。')) + '</span></div>'
    : '';
  const editPanels = stuck
    ? planEditHtml(r, t) + nodeParamsEditHtml(r, t)
    : '';
  return '<div class="card mb-4" data-run-control-card >' +
    '<div class="card-h"><span class="h-title">' + esc(t('此刻发生了什么')) + '</span>' +
    '<span class="h-right">' + chip(t(stuck ? '需要处理（等待过久）' : '无需操作'), stuck ? 'warn' : 'mute') + '</span></div>' +
    '<div class="card-b">' +
    summary.html +
    buttons +
    editPanels +
    '<input type="hidden" data-run-control-run value="' + esc(runNo) + '">' +
    '</div></div>';
}
