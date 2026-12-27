import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

const enc = encodeURIComponent;

function authChip(item) {
  if (!item.authSecret) return '';
  return item.authenticated
    ? '<span class="chip ok">' + esc(tr('已授权')) + '</span>'
    : '<span class="chip bad">' + esc(tr('未授权')) + '</span>';
}

export function providerWorkHtml(data, message = '') {
  const rows = Array.isArray(data?.work) ? data.work : [];
  const canManage = data?.canManage === true;
  const items = rows.map((item) => {
    const id = String(item?.id || '');
    const active = item?.surface && !['closed', 'expired', 'failed'].includes(String(item.surface.state || ''));
    const action = canManage
      ? '<button type="button" class="btn btn-secondary sm" data-work-open="' + esc(id) + '">' +
        esc(tr(active ? '重新打开终端' : (item.authSecret && !item.authenticated ? '登录' : '打开终端'))) + '</button>'
      : '';
    return '<div class="workspace-document workspace-stack" data-work-item="' + esc(id) + '">' +
      '<div class="row"><strong>' + esc(item.title || id) + '</strong>' + authChip(item) + action + '</div>' +
      (item.hint ? '<div class="small faint">' + esc(item.hint) + '</div>' : '') +
      '</div>';
  }).join('');
  return '<div class="workspace-section-heading"><div class="row"><h2>' + esc(tr('工作')) + '</h2>' +
    '<span class="small faint">' + esc(tr('手动操作')) + '</span></div>' +
    '<div class="row"><button type="button" class="btn btn-secondary sm" data-work-refresh>' +
    esc(tr('刷新')) + '</button></div></div>' +
    (items || '<p class="faint">' + esc(tr('该 Provider 未声明手动工作。')) + '</p>') +
    '<div data-work-message role="status" class="small">' + esc(message) + '</div>';
}

export async function mountProviderWork(el, ctx, ref) {
  const host = el.querySelector('[data-provider-work]');
  if (!host || !ctx.api?.request) return;
  const base = 'v1/provider-work/' + enc(ref.scope || 'global') + '/' + enc(ref.name);
  let current = null;
  let message = '';
  let busy = false;
  let timer = null;
  let surfaceId = '';
  const draw = (nextMessage = message) => {
    message = nextMessage;
    host.innerHTML = current ? providerWorkHtml(current, message) :
      '<div class="workspace-section-heading"><h2>' + esc(tr('工作')) + '</h2>' +
      '<span class="small faint" role="status">' + esc(tr('读取中…')) + '</span></div>';
  };
  const stopPolling = () => { if (timer) { clearTimeout(timer); timer = null; } };
  async function load(nextMessage) {
    const res = await ctx.api.request(base, { signal: ctx.signal, optional: true });
    if (!host.isConnected || ctx.signal?.aborted) return;
    if (!res.ok) { draw(res.error || tr('读取失败')); return; }
    current = res.data;
    draw(nextMessage);
    const item = (current.work || []).find((x) => x.id && x.authSecret);
    if (item && !item.authenticated && timer === null && (surfaceId || item.surface)) {
      // Keep polling while the login terminal is open so the badge flips to 已授权.
      timer = setTimeout(async () => {
        timer = null;
        if (!host.isConnected) return;
        await load();
      }, 4000);
    }
    if (item && item.authenticated && surfaceId) {
      surfaceId = '';
      draw(tr('已授权，凭据已保存。'));
    }
  }
  async function open(id, trigger) {
    if (busy) return;
    busy = true;
    host.setAttribute('aria-busy', 'true');
    let popup = null;
    try {
      popup = window.open('', 'provider-work-' + ref.name, 'width=1100,height=720,resizable=yes,scrollbars=yes');
    } catch { popup = null; }
    try {
      const res = await ctx.api.request(base + '/open', { method: 'POST', body: { id, fresh: true }, timeout: 30000 });
      if (!res.ok) {
        try { popup?.close(); } catch { /* ignore */ }
        draw(res.error || tr('打开失败'));
        return;
      }
      const href = String(res.data?.href || (res.data?.surface?.id ? '/?surface=' + enc(res.data.surface.id) : ''));
      surfaceId = String(res.data?.surface?.id || '');
      if (href) {
        if (popup) {
          try { popup.location.href = href; } catch { window.location.assign(href); }
        } else {
          const a = host.querySelector('[data-work-link]');
          draw(tr('终端已创建；弹窗被浏览器拦截，请点击打开：'));
          const msg = host.querySelector('[data-work-message]');
          if (msg) {
            msg.innerHTML = esc(tr('终端已创建；弹窗被浏览器拦截，请')) + ' <a class="lk" target="_blank" rel="noopener" href="' +
              esc(href) + '">' + esc(tr('点此打开终端')) + '</a>';
          }
        }
        await load(tr('终端已打开——在终端页面中完成操作，完成后本页状态会自动刷新。'));
      } else {
        draw(tr('未返回终端地址'));
      }
    } catch (e) {
      try { popup?.close(); } catch { /* ignore */ }
      draw(String((e && e.message) || e));
    } finally {
      busy = false;
      host.removeAttribute('aria-busy');
    }
  }
  host.addEventListener('click', (e) => {
    const refresh = e.target.closest('[data-work-refresh]');
    if (refresh) { stopPolling(); void load(); return; }
    const btn = e.target.closest('[data-work-open]');
    if (btn) void open(btn.dataset.workOpen, btn);
  });
  if (ctx.signal) ctx.signal.addEventListener('abort', stopPolling, { once: true });
  await load('');
}
