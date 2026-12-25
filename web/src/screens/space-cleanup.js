import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { confirmModal, toast } from './modal.js';

const endpoint = 'v1/system/space-cleanup';

// 最近运行仅提交运行快照版本。即使预览也列出了原始会话，这里永远不选它们。
export async function clearEndedRuns({ api, signal }) {
  const preview = await api.request(endpoint, { signal });
  if (signal?.aborted) return false;
  const plan = preview.data;
  if (!preview.ok || !plan?.runsVersion || !Number.isInteger(plan.endedRuns)) {
    throw new Error(preview.error || tr('读取清理预览失败'));
  }
  if (!plan.writable) throw new Error(tr('当前实例以只读方式提供清理预览。'));
  if (!plan.endedRuns) {
    toast(tr('没有已结束的运行'));
    return false;
  }
  const ok = await confirmModal({
    title: tr('清理所有已结束的运行？'),
    body: '<p>' + esc(tr('运行记录 ') + plan.endedRuns + tr(' 条。') + tr('保留在途运行 ') + plan.activeRuns + tr(' 条。')) +
      '</p><p>' + esc(tr('覆盖所有工作流和分页，包括失败和取消的运行。保留工作流定义、原始会话和审计记录。清理后不可恢复。')) +
      '</p><p>' + esc(tr('清理会释放所选运行的专属工作区，之后无法从原工作区续跑。')) + '</p>',
    confirmText: tr('确认清理'), danger: true,
  });
  if (!ok || signal?.aborted) return false;
  const response = await api.request(endpoint, { method: 'POST', body: { runsVersion: plan.runsVersion } });
  if (signal?.aborted) return false;
  if (!response.ok || !Number.isInteger(response.data?.deletedRuns)) {
    throw new Error(response.error || tr('清理失败，请预览当前记录后重试。'));
  }
  const { deletedRuns, notDeletedRuns } = response.data;
  toast(tr('已清理运行 ') + deletedRuns + tr(' 条。') +
    (notDeletedRuns ? tr('有 ') + notDeletedRuns + tr(' 条未清理，可重新预览。') : ''), notDeletedRuns ? 'warn' : 'ok');
  return true;
}

export function spaceCleanupHtml() {
  return '<details class="workspace-surface sys-cleanup" data-space-cleanup>' +
    '<summary class="sys-cleanup-heading"><span>' + esc(tr('空间清理')) + '</span></summary>' +
    '<div class="sys-panel-body"><p>' + esc(tr('清理当前实例已结束的运行记录与原始会话。保留在途运行、派发输入和审计历史。')) + '</p>' +
    '<div data-space-preview></div><p role="status" data-space-result></p></div></details>';
}

export function bindSpaceCleanup(panel, api) {
  const preview = panel.querySelector('[data-space-preview]');
  const result = panel.querySelector('[data-space-result]');
  let busy = false;
  let plan;

  const load = async () => {
    plan = undefined;
    preview.textContent = tr('正在读取可清理记录…');
    const response = await api.request(endpoint);
    if (!panel.isConnected) return;
    if (!response.ok || !response.data) {
      preview.innerHTML = '<p>' + esc(response.error || tr('读取清理预览失败')) + '</p>' + refreshButton();
      return;
    }
    plan = response.data;
    preview.innerHTML = '<fieldset><legend>' + esc(tr('选择要清理的记录')) + '</legend>' +
      option('runs', tr('已结束的运行'), plan.endedRuns, plan.writable) +
      option('raw', tr('原始会话'), plan.rawSessions, plan.writable) + '</fieldset>' +
      '<p class="small faint">' + esc(tr('保留在途运行 ') + plan.activeRuns +
        tr(' 条，关联原始会话 ') + plan.activeRawSessions + tr(' 条，其他会话留痕 ') + plan.otherSessionLogs + tr(' 条。')) + '</p>' +
      (plan.writable ? '' : '<p>' + esc(tr('当前实例以只读方式提供清理预览。')) + '</p>') +
      '<div class="row gap">' + refreshButton() +
      '<button type="button" class="btn btn-danger" data-space-apply disabled>' + esc(tr('清理所选记录')) + '</button></div>';
  };

  panel.addEventListener('toggle', () => {
    if (panel.open && !busy) void load();
  });
  panel.addEventListener('change', () => {
    const apply = panel.querySelector('[data-space-apply]');
    if (apply) apply.disabled = busy || !panel.querySelector('[data-space-choice]:checked');
  });
  panel.addEventListener('click', async event => {
    const button = event.target.closest('button');
    if (!button || busy) return;
    if (button.hasAttribute('data-space-refresh')) {
      result.textContent = '';
      void load();
      return;
    }
    if (!button.hasAttribute('data-space-apply') || !plan?.writable) return;
    const runs = panel.querySelector('[data-space-choice="runs"]')?.checked;
    const raw = panel.querySelector('[data-space-choice="raw"]')?.checked;
    if (!runs && !raw) return;
    const selection = {};
    if (runs) selection.runsVersion = plan.runsVersion;
    if (raw) selection.rawVersion = plan.rawVersion;
    busy = true;
    button.disabled = true;
    try {
      const count = (runs ? tr('运行记录 ') + plan.endedRuns + tr(' 条。') : '') +
        (raw ? tr('原始会话 ') + plan.rawSessions + tr(' 条。') : '');
      const confirmed = await confirmModal({
        title: tr('确认空间清理'), body: esc(count + tr('清理后，这些记录会从当前工作列表移除。') +
          (runs ? tr('清理会释放所选运行的专属工作区，之后无法从原工作区续跑。') : '')),
        confirmText: tr('确认清理'), danger: true,
      });
      if (!confirmed || !panel.isConnected) return;
      result.textContent = tr('正在清理…');
      const response = await api.request(endpoint, { method: 'POST', body: selection });
      if (!panel.isConnected) return;
      if (response.ok) {
        const data = response.data || {};
        const left = (data.notDeletedRuns || 0) + (data.notDeletedRawSessions || 0);
        result.textContent = tr('已清理运行 ') + (data.deletedRuns || 0) +
          tr(' 条，原始会话 ') + (data.deletedRawSessions || 0) + tr(' 条。') +
          (left ? tr('有 ') + left + tr(' 条未清理，可重新预览。') : '');
      } else {
        result.textContent = response.error || tr('清理失败，请预览当前记录后重试。');
      }
      await load();
    } finally {
      busy = false;
      if (button.isConnected) button.disabled = !panel.querySelector('[data-space-choice]:checked');
    }
  });
}

function option(kind, label, count, writable) {
  return '<div><label><input type="checkbox" data-space-choice="' + kind + '"' +
    (writable && count > 0 ? '' : ' disabled') + '> ' + esc(label + ' · ' + count) + '</label></div>';
}

function refreshButton() {
  return '<button type="button" class="btn btn-ghost" data-space-refresh>' + esc(tr('刷新预览')) + '</button>';
}
