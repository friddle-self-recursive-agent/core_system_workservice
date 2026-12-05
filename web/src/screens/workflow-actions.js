/* workflow-actions.js —— workflow 手动触发按钮 + 设计文档展示（后端 POST /v1/workflows/{name}/runs 已就绪，
 * run 类型=ManualRun、source 由后端标 ManualRun，前端只出「触发源=手动」词形）。
 * 两条行为分支（用户裁决）：
 *   ① timer / 无事件触发：点按钮=确认免（confirm-free）直触 POST → runId + run 详情深链 + 状态 chip；
 *   ② 声明了事件触发（entryEvents/eventTypes）：点按钮=小面板（modal 复用 htmlModal）——勾选声明事件类型
 *      + 可选 involved（Kind/scope/name）/ level / dedupKey → 提交 POST body {eventType, involved, level, dedupKey}。
 * 错误词形：401=api 层统一跳登录；403=显式拒绝（原因原样上屏）；404=workflow 不在册。
 * 设计文档面：canonical=concepts/workflow.md（designdoc 路由已存在）+ 名称匹配的 WorkflowDesign 对象清单
 * + 三段式 edit path 一句话说明。依赖单向：本模块只读 parts/chips/modal/i18n 叶子件，不被它们反引用。 */
import { esc } from '../core/format.js';
import { chip, chipGo } from '../render/chips.js';
import { htmlModal, toast } from './modal.js';
import { t as tr } from '../core/i18n.js';
import { wfTriggerSummary } from './workflow-parts.js';

/* ── 触发源判读（纯函数） ── */

/** 声明的事件触发类型（spec.triggers.events.types ∪ logSource.events ∪ entryPoints events——
 * 与 workflow-parts wfTriggerSummary 同源，不另立真相）。 */
export function wfEventTypesOf(wf) {
  const s = wfTriggerSummary(wf || {});
  return Array.isArray(s.types) ? s.types.map(String).filter(Boolean) : [];
}

/** 是否事件触发型 workflow（有声明事件类型=手动触发走「选事件填参」面板）。 */
export function wfHasEventTriggers(wf) {
  return wfEventTypesOf(wf).length > 0;
}

/** run 深链词位（与 workflow-runs-ui wfRunRowHtml 同形：wf/<name>/r/<no>）。 */
export function wfRunRouteOf(name, run) {
  return 'wf/' + encodeURIComponent(String(name || '')) + '/r/' + encodeURIComponent(String(run));
}

/* ── 按钮/面板/结果 HTML（纯函数——机械直测口径） ── */

/** 手动触发按钮 + 结果槽（结果槽就地回显 runId/深链/状态 chip——不弹走）。 */
export function wfManualRunBtnHtml(wf) {
  const ev = wfHasEventTriggers(wf);
  return '<button type="button" class="btn btn-chip sm" data-wf-manual-run' + (ev ? ' data-wf-manual-run-event="1"' : '') +
    ' data-nogo="1" title="' + esc(ev ? tr('选择触发事件并填参后手动触发一次 run') : tr('立即手动触发一次 run（timer 型免确认）')) + '">' +
    esc(tr('手动触发')) + '</button><span data-wf-run-result style="margin-left:8px"></span>';
}

/** 手动触发面板体（事件触发型）：声明事件类型勾选 + 可选 involved/level/dedupKey。 */
export function manualRunPanelHtml(wf) {
  const types = wfEventTypesOf(wf);
  const typeBoxes = types.map((x, i) =>
    '<label class="small" style="display:inline-flex;align-items:center;gap:4px;margin:0 10px 4px 0">' +
    '<input type="radio" name="wf-manual-event" value="' + esc(x) + '"' + (i === 0 ? ' checked' : '') + ' /> ' + esc(x) + '</label>'
  ).join('');
  return '<div style="display:grid;gap:8px">' +
    '<div class="small faint">' + esc(tr('手动触发一次 run（ManualRun）：选声明的事件类型，可选填 involved / 级别 / dedupKey。')) + '</div>' +
    '<div><div class="small" style="margin-bottom:4px">' + esc(tr('触发事件类型（声明）')) + '：</div>' + typeBoxes + '</div>' +
    '<input class="inp mono" data-wf-manual-involved placeholder="Kind/scope/name（' + esc(tr('可留空')) + '）" />' +
    '<select class="inp" data-wf-manual-level style="max-width:180px">' +
    '<option value="">' + esc(tr('级别（缺省）')) + '</option>' +
    '<option value="info">info</option><option value="warn">warn</option><option value="error">error</option></select>' +
    '<input class="inp mono" data-wf-manual-dedup placeholder="dedupKey（' + esc(tr('可留空')) + '）" />' +
    '<div style="display:flex;gap:8px;align-items:center">' +
    '<button type="button" class="btn btn-primary sm" data-wf-manual-submit>' + esc(tr('提交触发')) + '</button>' +
    '<span class="small faint" data-wf-manual-msg></span></div></div>';
}

/** 触发回执 HTML（纯函数）：401/403/404 语义化 + accepted=false 显式 reason + run 深链。 */
export function wfManualRunOutcomeHtml(name, r) {
  if (!r || !r.ok) return '<span class="chip esc tiny">' + esc(wfManualRunErrorOf(r)) + '</span>';
  const d = (r.data && typeof r.data === 'object') ? r.data : {};
  if (d.accepted === false) {
    return '<span class="chip warn tiny">' + esc(tr('未受理：') + String(d.reason || tr('后端拒绝（原因见 reason）'))) + '</span>';
  }
  const raw = d.run != null ? d.run : '';
  const no = (raw && typeof raw === 'object') ? (raw.run != null ? raw.run : raw.no) : raw;
  const noTxt = no != null && no !== '' ? String(no) : '';
  return chip(tr('触发源=手动'), 'ok') + ' ' +
    chip(noTxt ? tr('已触发 run #') + noTxt : tr('已受理'), 'ok') + ' ' +
    (noTxt ? chipGo(tr('看 run 详情'), wfRunRouteOf(name, noTxt), 'acc', true, tr('去这次 run 的详情')) : '');
}

/** 401/403/404 人话映射（401 已由 api 层统一跳登录——此处仍出兜底词形）。 */
export function wfManualRunErrorOf(r) {
  const st = Number(r && r.status) || 0;
  const reason = String((r && (r.error || (r.data && (r.data.error || r.data.reason)))) || '');
  if ((r && r.unauthorized) || st === 401) return tr('未授权（401）：需要登录或 token');
  if (st === 403) return tr('显式拒绝：') + (reason || tr('权限不足（403）'));
  if (st === 404) return tr('workflow 不在册（404）');
  return (reason ? reason + ' ' : '') + tr('触发失败（') + st + tr('）');
}

/** POST body（send what exists——空值键不出，后端接受 {}）。 */
export function wfManualRunPayloadOf(fields = {}) {
  const f = fields || {};
  const out = {};
  if (f.eventType) out.eventType = String(f.eventType);
  if (f.involved) out.involved = String(f.involved);
  if (f.level) out.level = String(f.level);
  if (f.dedupKey) out.dedupKey = String(f.dedupKey);
  return out;
}

/* ── 行为绑定 ── */

/** 单点触发执行：POST /v1/workflows/{name}/runs → 结果槽就地回执 + toast。
 * resultHost 缺省取页面首个结果槽（详情页单钮）；列表多行时由调用方传行内槽。 */
export async function runManualTrigger(ctx, name, payload = {}, btn = null, resultHost = null) {
  if (btn) { btn.disabled = true; btn.textContent = tr('触发中…'); }
  const r = await ctx.api.triggerWorkflow(String(name || ''), wfManualRunPayloadOf(payload));
  if (btn) { btn.disabled = false; btn.textContent = tr('手动触发'); }
  const host = resultHost || (typeof document !== 'undefined' ? document.querySelector('[data-wf-run-result]') : null);
  if (host) host.innerHTML = wfManualRunOutcomeHtml(name, r);
  if (!r || !r.ok) toast(wfManualRunErrorOf(r), 'error');
  else toast(tr('已手动触发：') + String(name), 'accent');
  return r;
}

/** 事件触发型的小面板（复用 htmlModal drawer 词形）。 */
export function openManualRunPanel(wf, ctx, name) {
  const form = document.createElement('div');
  form.innerHTML = manualRunPanelHtml(wf);
  const submit = form.querySelector('[data-wf-manual-submit]');
  if (submit) submit.addEventListener('click', async () => {
    const ev = form.querySelector('input[name="wf-manual-event"]:checked');
    const payload = {
      eventType: ev ? ev.value : '',
      involved: String((form.querySelector('[data-wf-manual-involved]') || {}).value || ''),
      level: String((form.querySelector('[data-wf-manual-level]') || {}).value || ''),
      dedupKey: String((form.querySelector('[data-wf-manual-dedup]') || {}).value || ''),
    };
    const msg = form.querySelector('[data-wf-manual-msg]');
    if (msg) msg.textContent = tr('触发中…');
    const r = await runManualTrigger(ctx, name, payload);
    if (msg) msg.textContent = r && r.ok ? tr('已触发。') : wfManualRunErrorOf(r);
  });
  htmlModal({ title: tr('手动触发 · ') + String(name || ''), node: form });
}

/** 就地绑定（详情页 dh-actions 用）：按钮已带 event/timer 分支属性，点行不冒泡（防行跳转吞掉）。 */
export function bindManualRun(el, ctx, wf, name) {
  el.querySelectorAll('[data-wf-manual-run]').forEach((b) => b.addEventListener('click', (ev) => {
    ev.preventDefault();
    ev.stopPropagation();
    const nm = String(name || (wf && wf.name) || '');
    if (b.getAttribute('data-wf-manual-run-event') === '1') openManualRunPanel(wf, ctx, nm);
    else void runManualTrigger(ctx, nm, {}, b);
  }));
}

/* ── 设计文档面（用户裁决：展示 workflow 的设计文档 + 三段式说明） ── */

/** canonical 设计文档路由（#/designdoc/core_design/concepts/workflow.md——路由已存在）。 */
export function wfDesignDocRoute() {
  return 'designdoc/' + encodeURIComponent('core_design') + '/' + encodeURIComponent('concepts/workflow.md');
}

/** 设计文档区：canonical concepts/workflow.md 恒出 + 名称匹配的 WorkflowDesign 对象清单 + 三段式一句话。 */
export function wfDesignDocsHtml(name, designRows = [], repoDocRows = []) {
  const needle = String(name || '').toLowerCase();
  const rows = (Array.isArray(designRows) ? designRows : [])
    .filter((o) => String((o && o.name) || '').toLowerCase().includes(needle))
    .map((o) => chipGo(String((o && o.kind) || 'WorkflowDesign') + '/' + String((o && o.name) || ''),
      'doc/' + encodeURIComponent(String((o && o.kind) || 'WorkflowDesign')) + '/' +
      encodeURIComponent(String((o && (o.scope || 'global')) || 'global')) + '/' + encodeURIComponent(String((o && o.name) || '')),
      'mute', true, tr('设计文档对象原文')));
  // 设计仓 WorkflowDesign 文档（2026-12-05 用户令：一 workflow 一设计文档，展示单独文档）——
  // /v1/design-docs 行形 {repo,path,sha}；匹配 <name>-design.md（或路径含 name），chip=文件名，链接=designdoc 路由。
  const repoRows = (Array.isArray(repoDocRows) ? repoDocRows : [])
    .filter((o) => { const p = String((o && o.path) || ''); return p.toLowerCase().includes(needle) && p.indexOf('-design.md') >= 0; })
    .map((o) => chipGo(String((o && o.path) || '').split('/').pop(),
      'designdoc/' + encodeURIComponent(String((o && o.repo) || 'core_design')) + '/' + encodeURIComponent(String((o && o.path) || '')),
      'acc', true, tr('该 workflow 的独立设计文档（WorkflowDesign）')));
  return '<h2 class="sec-title">' + esc(tr('设计文档')) + '</h2>' +
    '<div class="card wf-design-docs" data-wf-design-docs="1"><div class="card-h"><span class="h-title">' + esc(tr('设计文档')) + '</span></div><div class="card-b">' +
    '<div style="display:flex;flex-wrap:wrap;gap:6px;margin-bottom:8px">' +
    chipGo(tr('concepts/workflow.md（canonical）'), wfDesignDocRoute(), 'acc', true, tr('workflow 设计文档（canonical）')) +
    (rows.length ? ' ' + rows.join(' ') : '') +
    (repoRows.length ? ' ' + repoRows.join(' ') : '') +
    '</div>' +
    '<div class="small faint">' + esc(tr('修改 workflow = 修改 workflow 文档 → scheme 投影 → 代码接线（Apply 驱动，不在页面上发明第二真相）。')) + ' ' +
    chipGo(tr('看三段式说明'), wfDesignDocRoute(), 'mute', true, tr('去设计文档看三段式 edit path')) + '</div>' +
    '</div></div>';
}
