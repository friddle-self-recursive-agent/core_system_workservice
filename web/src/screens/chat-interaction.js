import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { humanWord } from '../core/human-words.js';
import { icon } from '../library/icons.js';
import { btn } from '../ui/kit.js';
import { CHAT } from './chat-state.js';
import { completedPreview, editablePreview, previewRoute } from './chat-document-change.js';
import { previewDocument } from './chat-results.js';
import { completedTask, hasTaskReceipt, showDeliverable, taskDeliverable } from './chat-deliverable.js';
import { wfRunRouteOf } from './workflow-actions.js';

const icons = { Task: 'tasks', Report: 'report', Proposal: 'proposals', Workflow: 'workflows', WorkflowDesign: 'workflow-design' };
const labels = { Report: '报告', Workflow: '工作流', WorkflowDesign: '工作流设计' };
export const modeLabel = kind => tr(labels[kind] || humanWord(kind));
const panel = el => el?.querySelector?.('[data-cc-target-bar]');
const taskKey = row => JSON.stringify([CHAT.sessionId, row.seq, row.run, row.completedEvent || row.taskIntake]);
const currentTask = (bar, row) => bar?.task?.key === taskKey(row) ? bar.task.output : null;

export function interactionHtml(kind, name, action = '', status = '') {
  const label = tr('交互模式');
  const mode = '<button type="button" class="chat-target-control' + (kind ? ' is-bound' : '') +
    '" data-cc-target-open aria-haspopup="dialog" aria-label="' + esc(kind ? label + ' · ' + modeLabel(kind) : label) +
    '" title="' + esc(label) + '">' + icon(kind ? icons[kind] || 'designdoc' : 'system/scheme') +
    (kind ? '<span class="chat-interaction-label">' + esc(label) + '</span><strong>' + esc(modeLabel(kind)) +
      '</strong><span class="chat-target-chevron" aria-hidden="true"></span>' : '') + '</button>';
  if (!kind) return mode;
  return '<div class="chat-interaction">' + mode +
    '<div class="chat-interaction-item"><span class="chat-interaction-label">' + esc(tr('交互物')) + '</span>' +
    '<bdi title="' + esc(name) + '">' + esc(name) + '</bdi></div>' +
    (status ? '<span class="chat-interaction-status">' + esc(tr(status)) + '</span>' : '') + action + '</div>';
}

export function latestInteraction(bar) {
  const rows = CHAT.lastNodes || [];
  const floor = bar?.selection?.sid === CHAT.sessionId ? bar.selection.seq : 0;
  const latest = rows.findLast(n => n.kind === 'assistant' && (n.run || n.proposedWorkflow || n.documentPreview));
  if (!latest || latest.seq <= floor || latest.seq <= (CHAT.destinationTurn?.endSeq || CHAT.artifact?.seq || 0)) return;
  if (latest.documentPreview && completedPreview(rows) !== latest) return;
  return latest;
}

const viewButton = (seq, label, attr) => btn(label, { attrs: 'data-cc-' + attr + '="' + Number(seq) + '"' });
function runButton(row) {
  return btn('查看运行', { route: wfRunRouteOf(row.workflow, row.run) });
}

export function receiptBar(row, bar) {
  if (row.documentPreview) {
    const doc = row.documentPreview;
    const editable = !doc.path && editablePreview(CHAT);
    const action = viewButton(row.seq, '查看文档', 'preview-document') +
      (editable ? btn('确认', { variant: 'primary', route: previewRoute(CHAT.sessionId, row.seq, doc),
        title: tr('编辑草稿'), attrs: 'data-cc-document-intent' }) : '');
    return interactionHtml(doc.docType === 'Report' ? 'Report' : 'Doc', doc.title, action, editable ? '待确认' : '');
  }
  if (row.proposedWorkflow) {
    return interactionHtml('Workflow', row.proposedWorkflow,
      btn('确认', { variant: 'primary', route: 'wf/' + encodeURIComponent(row.proposedWorkflow), title: tr('查看工作流') }), '待确认');
  }
  const output = currentTask(bar, row);
  if (output) {
    const report = output.format === 'report';
    return interactionHtml(report ? 'Report' : 'Doc', output.title,
      viewButton(row.seq, report ? '查看报告' : '查看文档', 'task-output'));
  }
  const status = !row.completedEvent ? '' : completedTask(row) ? '运行已完成' :
    ['canceled', 'cancelled'].includes(row.runStatus) ? '运行已取消' : '运行失败';
  return interactionHtml('Task', row.workflow + ' #' + row.run, runButton(row), status);
}

// Only cache the selected document, never a run trace. Rerendering or reopening
// an existing chat is passive. Only a new receipt or an explicit click may pop up.
export async function readTaskOutput(el, row, repaint, mode) {
  const manual = mode === 'manual';
  const bar = panel(el);
  if (!bar || !hasTaskReceipt(row)) return;
  const key = taskKey(row);
  const cache = bar.task;
  if (cache?.key === key && cache.output) {
    if (manual) void showDeliverable(cache.output);
    return;
  }
  if (cache?.key === key && (!manual || cache.pending)) return;
  const state = { key, pending: true };
  bar.task = state;
  const sid = CHAT.sessionId;
  const output = await taskDeliverable(CHAT.ctx, sid, row).catch(() => null);
  state.pending = false;
  if (!el.isConnected || panel(el) !== bar || bar.task !== state || CHAT.sessionId !== sid ||
      CHAT.view !== 'chat' || (!manual && (CHAT.readOnly || latestInteraction(bar)?.seq !== row.seq))) return;
  state.output = output;
  repaint(el);
  if (output && mode !== 'restore') void showDeliverable(output);
  else if (manual) CHAT.ctx?.go?.(wfRunRouteOf(row.workflow, row.run));
}

export function interactionHistory(form, el, openTask) {
  const seen = new Set();
  const rows = [...(CHAT.lastNodes || [])].reverse().filter(n => {
    if (n.kind !== 'assistant') return false;
    if (n.documentPreview || n.proposedWorkflow) return true;
    if (!n.run || seen.has(n.run)) return false;
    seen.add(n.run);
    return true;
  });
  if (!rows.length) return;
  const sid = CHAT.sessionId;
  const history = document.createElement('details');
  history.className = 'chat-interaction-history';
  history.innerHTML = '<summary>' + esc(tr('交互记录')) + ' · ' + rows.length + '</summary>' + rows.map(row => {
    const name = row.documentPreview?.title || row.proposedWorkflow || row.workflow + ' #' + row.run;
    const actions = row.documentPreview ? viewButton(row.seq, '查看文档', 'preview-document') :
      row.proposedWorkflow ? btn('查看工作流', { route: 'wf/' + encodeURIComponent(row.proposedWorkflow) }) :
        (hasTaskReceipt(row) ? viewButton(row.seq, '查看产物', 'task-output') : '') + runButton(row);
    return '<div class="chat-receipt"><strong dir="auto">' + esc(name) + '</strong>' + actions + '</div>';
  }).join('');
  history.addEventListener('click', ev => {
    const button = ev.target.closest('button');
    const modal = history.closest('[data-cc-modal]');
    if (!button || !modal) return;
    const row = rows.find(n => n.seq === Number(button.dataset.ccPreviewDocument || button.dataset.ccTaskOutput));
    if (!row) return;
    modal.addEventListener('hidden.bs.modal', () => {
      if (!el.isConnected || CHAT.sessionId !== sid) return;
      if (row.documentPreview) void previewDocument(row.documentPreview, CHAT.ctx.api, true);
      else void openTask(el, row.seq);
    }, { once: true });
    modal.querySelector('[data-cc-modal-x]')?.click();
  });
  form.appendChild(history);
}
