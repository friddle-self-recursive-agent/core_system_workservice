/* chat-mode-panel.js —— 对话模式预设面板（chat-edit / chat-install-system / chat-system-control）。
 * 模式只改变界面与行为预设，不限制工具。 */
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { CHAT } from './chat-state.js';

export const MODE_TITLES = {
  chat: '对话', 'chat-edit': '文档编辑', 'chat-install-system': '安装组件', 'chat-system-control': '系统状态',
  talk: '对话', 'doc-edit': '文档编辑', install: '安装引导', debug: '系统状态', task: '提交任务', direct: '直接交互',
};

export const modeTitleOf = (mode) => tr(Object.hasOwn(MODE_TITLES, String(mode || '')) ? MODE_TITLES[String(mode)] : String(mode || ''));

export function modePanelHtml(mode) {
  if (mode === 'chat-edit') {
    return '<section class="chat-mode-panel chat-mode-edit"><div class="chat-mode-head"><strong>' +
      esc(tr('完整文档编辑模式')) + '</strong><span class="small faint">' +
      esc(tr('修改先形成草稿并显示差异，确认后才写入；仍可使用沙箱工具查证资料。')) + '</span></div></section>';
  }
  if (mode === 'chat-install-system') {
    return '<section class="chat-mode-panel chat-mode-install"><div class="chat-mode-head"><strong>' +
      esc(tr('安装组件')) + '</strong><span class="small faint">' + esc(tr('选择组件后可让 Agent 开始安装；凭据只通过专用输入框提交。')) +
      '</span></div><div class="chat-mode-body" data-cc-mode-install>' + esc(tr('正在读取可安装组件…')) + '</div></section>';
  }
  if (mode === 'chat-system-control') {
    return '<section class="chat-mode-panel chat-mode-system"><div class="chat-mode-head"><strong>' +
      esc(tr('系统状态')) + '</strong><span class="small faint">' + esc(tr('当前可见的运行与等待项，点击卡片查看详情。')) +
      '</span></div><div class="chat-mode-body" data-cc-mode-system>' + esc(tr('正在读取系统状态…')) + '</div></section>';
  }
  return '';
}

export function renderInstallPanel(host, data) {
  if (!host) return;
  const comps = Array.isArray(data?.components) ? data.components : [];
  const mode = data?.execMode ? String(data.execMode) : '';
  if (!comps.length) {
    host.innerHTML = '<div class="small faint">' + esc(tr('当前没有已登记的可安装组件。可直接在对话里描述要安装的组件和模式。')) + '</div>';
    return;
  }
  host.innerHTML = (mode ? '<div class="small faint">' + esc(tr('安装执行模式')) + '：' + esc(mode) + '</div>' : '') +
    '<div class="chat-cards">' + comps.slice(0, 12).map((comp) => {
      const name = String(comp?.name || '').trim();
      const why = String(comp?.why || '').trim();
      const size = String(comp?.size || '').trim();
      return '<div class="chat-card chat-card-comp"><div class="chat-card-title">' + esc(name) + '</div>' +
        (why ? '<div class="chat-card-sub small faint">' + esc(why) + '</div>' : '') +
        (size ? '<div class="chat-card-sub small faint">' + esc(size) + '</div>' : '') +
        '<button type="button" class="btn btn-secondary sm" data-cc-mode-prompt="' +
        esc(tr('安装组件：') + name + (why ? '（' + why + '）' : '')) + '">' + esc(tr('选择安装')) + '</button></div>';
    }).join('') + '</div>';
}

export function renderSystemPanel(host, data) {
  if (!host) return;
  const rows = Array.isArray(data?.runs) ? data.runs : Array.isArray(data?.items) ? data.items : [];
  const active = rows.filter((r) => r && !['converged', 'done', 'failed', 'error', 'cancelled', 'canceled'].includes(String(r.status || '').toLowerCase()));
  if (!active.length) {
    host.innerHTML = '<div class="small faint">' + esc(tr('当前没有运行中的工作流。')) + '</div>';
    return;
  }
  host.innerHTML = '<div class="chat-cards">' + active.slice(0, 12).map((r) => {
    const workflow = String(r.workflow || '').trim();
    const run = Number(r.run) || 0;
    const status = String(r.status || '').trim();
    const phase = String(r.phase || '').trim();
    const href = workflow && run > 0 ? '#/wf/' + encodeURIComponent(workflow) + '/r/' + run : '';
    const title = workflow ? workflow + (run > 0 ? ' #' + run : '') : 'Run #' + run;
    const body = '<div class="chat-card-title">' + esc(title) + '</div>' +
      '<div class="chat-card-sub small faint">' + esc([status, phase].filter(Boolean).join(' · ')) + '</div>';
    return href ? '<a class="chat-card" href="' + esc(href) + '">' + body + '</a>'
      : '<div class="chat-card">' + body + '</div>';
  }).join('') + '</div>';
}

const panelSeq = new WeakMap();
export async function refreshModePanel(el) {
  const host = el.querySelector('[data-cc-mode-panel]');
  if (!host) return;
  const mode = String(CHAT.state?.mode || '');
  const html = modePanelHtml(mode);
  host.hidden = !html;
  if (!html) { host.innerHTML = ''; return; }
  const slot = host;
  if (slot.getAttribute('data-mode') !== mode || !slot.firstElementChild) {
    slot.innerHTML = html;
    slot.setAttribute('data-mode', mode);
  }
  const seq = (panelSeq.get(el) || 0) + 1;
  panelSeq.set(el, seq);
  const api = CHAT.ctx?.api;
  if (!api || typeof api.request !== 'function') return;
  if (mode === 'chat-install-system') {
    try {
      const r = await api.request('v1/setup/state');
      if (panelSeq.get(el) !== seq || String(CHAT.state?.mode || '') !== mode) return;
      renderInstallPanel(slot.querySelector('[data-cc-mode-install]'), r?.data || {});
    } catch { /* 面板读面缺席不阻断对话 */ }
  } else if (mode === 'chat-system-control') {
    try {
      const r = await api.request('v1/workflows/runs?source=store&limit=20');
      if (panelSeq.get(el) !== seq || String(CHAT.state?.mode || '') !== mode) return;
      renderSystemPanel(slot.querySelector('[data-cc-mode-system]'), r?.data || {});
    } catch { /* 面板读面缺席不阻断对话 */ }
  }
}
