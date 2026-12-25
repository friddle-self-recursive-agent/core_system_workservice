import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { screenHead } from '../render/chips.js';
import { confirmModal } from './modal.js';

/** 秘密面回执归一：GET 只出 {name, updatedAt}——值字段零投影（零回显）。 */
export function secretRowsOf(data) {
  const d = data && typeof data === 'object' ? data : {};
  const rows = Array.isArray(d.secrets) ? d.secrets : [];
  return rows.map((r) => ({ name: String((r && r.name) || ''), ...(r?.system ? {system:String(r.system)} : {}), updatedAt: String((r && r.updatedAt) || '') }))
    .filter((r) => r.name && !r.name.startsWith('document/'));
}

/** 503（秘密存储未配置）/405（写路径未开启）诚实形态；零假装成功。 */
export function secretNoticeOf(res, action) {
  if (!res || !res.ok) {
    const status = res && res.status;
    if (status === 503) return tr('秘密存储未配置（后端缺秘密库装配）——当前不可') + String(action || tr('操作'));
    if (status === 405 || status === 403) return tr('写路径未开启（只读）——当前不可') + String(action || tr('操作'));
    return tr('读取失败：') + String((res && (res.error || res.status)) || tr('网络')) + tr('——重进页面即现读');
  }
  return '';
}

/** 秘密管理面 HTML（纯函数）：只见名称/更新时间；零值回显、零查看动作。 */
export function secretPanelHtml(state) {
  const { status, rows = [], notice = '' } = state || {};
  if (status !== 'ok') {
    const message = notice || tr(status === 'loading' ? '正在读取凭据…' : '秘密面暂不可读');
    return '<section class="workspace-surface" data-obj-secret><p class="workspace-document small faint" role="status">' +
      esc(message) + '</p></section>';
  }
  const latest = rows.map(({ name, updatedAt, system }) =>
    '<li class="workspace-list-row"><div class="workspace-list-copy"><b class="workspace-row-title">' +
    esc(name) + '</b><div class="small">' + esc(tr('适用系统')) + ' · ' + esc(system || 'all') + '</div>' + (updatedAt ? '<div class="small faint">' + esc(updatedAt.slice(0, 16)) + '</div>' : '') +
    '</div><button type="button" class="btn btn-ghost sm workspace-delete" data-sec-del="' + esc(name) + '">' +
    esc(tr('删除')) + '</button></li>').join('');
  return '<div class="workspace-stack" data-obj-secret><section class="workspace-surface"><div class="workspace-section-heading">' +
    '<h2>' + esc(tr('保存秘密')) + '</h2><span class="small faint">' + esc(tr('仅存值，不显示值')) + '</span></div>' +
    '<div class="workspace-document secret-fields"><label class="settings-field">' + esc(tr('秘密名称')) +
    '<input class="inp mono" data-sec-name autocomplete="off"></label><label class="settings-field">' +
    esc(tr('适用系统')) + '<input class="inp mono" data-sec-system autocomplete="off" placeholder="新建默认 all，更新留空保留原范围"></label><label class="settings-field">' +
    esc(tr('新值')) + '<input class="inp mono" data-sec-value type="password" autocomplete="new-password"></label>' +
    '<button type="button" class="btn btn-primary sm" data-sec-save>' + esc(tr('保存秘密')) + '</button>' +
    '<span class="small faint" data-sec-msg role="status">' + esc(notice) + '</span></div></section>' +
    '<section class="workspace-surface"><div class="workspace-section-heading"><h2>' + esc(tr('凭据列表')) + '</h2></div>' +
    (latest ? '<ul class="workspace-list">' + latest + '</ul>' : '<p class="workspace-document small faint">' +
      esc(tr('暂无已存秘密。')) + '</p>') + '</section></div>';
}

export function render(el, ctx) {
  el.innerHTML = '<div class="view-inner workspace-page">' + screenHead(tr('秘密管理')) +
    '<p class="small faint" data-obj-secret role="status">' + esc(tr('读取中…')) + '</p></div>';
  void hydrateSecrets(el, ctx);
}

/** 秘密面现读（GET /v1/secrets 零值回显；503=未配置诚实面）。 */
async function hydrateSecrets(el, ctx) {
  if (!ctx || !ctx.api || typeof ctx.api.request !== 'function') return;
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const res = await ctx.api.request('v1/secrets');
  if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
  if (res && res.status === 401) {
    // T-SEC-01 未授权：秘密管理面整体隐藏（api.js 已带词跳登录——本页零残留假面板）。
    const slotU = el.querySelector('[data-obj-secret]');
    if (slotU) slotU.replaceWith(document.createComment('secret panel hidden (unauthorized)'));
    return;
  }
  const state = res && res.ok
    ? { status: 'ok', rows: secretRowsOf(res.data), notice: '' }
    : { status: (res && res.status === 503) ? 'unconfigured' : 'error', rows: [], notice: secretNoticeOf(res, tr('查看')) };
  const slot = el.querySelector('[data-obj-secret]');
  if (slot) {
    const wrap = document.createElement('div');
    wrap.innerHTML = secretPanelHtml(state);
    if (wrap.firstElementChild) slot.replaceWith(wrap.firstElementChild);
    bindSecretActions(el, ctx);
    const name = new URLSearchParams(stamp.split('?')[1]).get('name');
    const match = name && [...el.querySelectorAll('[data-sec-del]')].find(button => button.dataset.secDel === name);
    if (match) {
      const row = match.closest('li');
      row.setAttribute('aria-current', 'true');
      row.scrollIntoView?.({block:'center'});
    }
  }
}

function bindSecretActions(el, ctx) {
  el.querySelectorAll('[data-sec-del]').forEach((b) => b.addEventListener('click', () => deleteSecret(el, ctx, b.dataset.secDel)));
  const save = el.querySelector('[data-sec-save]');
  if (save) save.addEventListener('click', () => saveSecret(el, ctx));
}

function secretMsg(el, text) {
  const n = el.querySelector('[data-sec-msg]');
  if (n) n.textContent = String(text || '');
}

/** 覆盖式写入（POST /v1/secrets——受理即吞值；回执零值）。 */
async function saveSecret(el, ctx) {
  const n = el.querySelector('[data-sec-name]');
  const v = el.querySelector('[data-sec-value]');
  const name = String((n && n.value) || '').trim();
  const value = String((v && v.value) || '');
  if (!name) { secretMsg(el, tr('秘密名称必填')); return; }
  if (name.startsWith('document/')) { secretMsg(el, tr('此名称前缀由文档导入保留，请换一个名称。')); return; }
  secretMsg(el, tr('正在保存…'));
  const res = await ctx.api.request('v1/secrets', { method: 'POST', body: { name, value, system: String(el.querySelector('[data-sec-system]')?.value || '').trim() } });
  if (!res.ok) { secretMsg(el, secretNoticeOf(res, tr('保存')) || tr('保存失败')); return; }
  if (v) v.value = '';
  secretMsg(el, tr('已保存：') + String((res.data && res.data.name) || name) + tr('（值不回显，无法查看）'));
  await hydrateSecrets(el, ctx);
}

/** 删除秘密（需逐字输入名字二次确认；DELETE /v1/secrets/{name}）。 */
async function deleteSecret(el, ctx, name) {
  let typed = '';
  const confirmP = confirmModal({
    initialFocus: '[data-sec-confirm]',
    title: tr('删除秘密'), confirmText: tr('删除'), danger: true,
    body: esc(tr('将删除秘密 ')) + '<b>' + esc(name) + '</b>' + esc(tr('。请输入名字确认：')) +
      '<input class="inp mono w-100 mt-25" data-sec-confirm  />',
  });
  const input = typeof document !== 'undefined' ? document.querySelector('.chat-modal [data-sec-confirm]') : null;
  const okBtn = typeof document !== 'undefined' ? document.querySelector('.chat-modal [data-cc-modal-ok]') : null;
  if (input && okBtn) {
    okBtn.disabled = true;
    input.addEventListener('input', () => { typed = input.value; okBtn.disabled = !(typed.trim() === name); });
    input.focus();
  }
  if (!await confirmP) return;
  if (!(typed.trim() === name)) { secretMsg(el, tr('名字未逐字匹配——删除未执行。')); return; }
  const res = await ctx.api.request('v1/secrets/' + encodeURIComponent(name), { method: 'DELETE' });
  if (!res.ok) { secretMsg(el, secretNoticeOf(res, tr('删除')) || tr('删除失败')); return; }
  secretMsg(el, tr('已删除秘密 ') + name);
  await hydrateSecrets(el, ctx);
}
