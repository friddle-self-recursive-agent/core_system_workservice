import { esc } from '../core/format.js';
import { t } from '../core/i18n.js';
import { button, configPath, fail, feedback, field, formAction, link, message, panel,
  renderReadError, state, tx } from './user-ui.js';

export async function renderCredentials(el, ctx, config, requested = '') {
  const [caps, me] = await Promise.all([
    ctx.api.request(configPath + '/credentials', { signal: ctx.signal }),
    ctx.api.usersMe(),
  ]);
  if (!el.isConnected) return;
  if (!caps.ok) {
    renderReadError(el, caps, () => renderCredentials(el, ctx, config, requested));
    return;
  }
  const data = caps.data;
  const account = data.account || me.data?.user || '';
  const loginLink = link('login?next=' + encodeURIComponent('/user/credentials'), '重新登录');
  el.innerHTML = '<div class="user-detail-grid">' + panel('登录密码',
    config.portal?.type === 'ldap' ? t('登录由 LDAP 管理。') : t('密码由当前账号的登录来源管理。'),
    data.canChangePassword ? '<form class="user-form" data-user-password>' +
      field('当前密码', 'current', { type: 'password', required: true, autocomplete: 'current-password' }) +
      field('新密码', 'new', { type: 'password', required: true, autocomplete: 'new-password' }) +
      field('确认新密码', 'confirm', { type: 'password', required: true, autocomplete: 'new-password' }) +
      '<p class="user-muted">' + tx('保存后需要重新登录。') + '</p><div class="user-actions">' +
      button('修改密码') + '</div>' + feedback() + '</form>' :
      state('当前会话无法在此修改密码')) +
    panel('内置账号 Token', t(config.portal?.type && config.portal.type !== 'builtin' ?
      '当前实例使用外部认证。账号 Token 用于启用内置认证后的登录。' :
      '用于内置账号登录。重置后原 Token 会失效，账号的会话将退出。'),
      (account ? '<dl class="user-facts"><div><dt>' + tx('当前账号') + '</dt><dd>' + esc(account) + '</dd></div></dl>' : '') +
      (data.canManageOthers ? '<form class="user-form user-token-lookup" data-token-lookup>' +
        field('目标账号', 'user', { value: requested || data.target, hint: '留空时查看本人的凭据。' }) +
        '<div class="user-actions">' + button('检查凭据', false) + '</div>' + feedback() + '</form>' : '') +
      '<div data-token-availability></div>') + '</div>';
  const targetSlot = el.querySelector('[data-token-availability]');
  function paintToken(capability) {
    if (!capability.canRotateToken) {
      targetSlot.innerHTML = state('此账号没有可在此重置的 Token', capability.target);
      return;
    }
    const target = capability.target;
    targetSlot.innerHTML = '<form class="user-form user-token-rotate" data-user-token>' +
      '<dl class="user-facts"><div><dt>' + tx('操作目标') + '</dt><dd>' + esc(target) + '</dd></div></dl>' +
      '<label class="user-confirm"><input type="checkbox" required><span>' +
      tx('确认重置此账号的 Token') + '</span></label><div class="user-actions">' + button('重置 Token') +
      '</div>' + feedback() + '</form>';
    formAction(targetSlot.querySelector('[data-user-token]'), async () => {
      const reply = await ctx.api.request('v1/users/token-rotate', { method: 'POST', body: { user: target } });
      if (reply.ok && targetSlot.isConnected) {
        targetSlot.innerHTML = '<div class="user-token-result" role="status"><strong>' +
          tx(reply.data.sessionsRevoked ? 'Token 已更新' : 'Token 已更新，其他会话的退出尚未确认') +
          '</strong><p>' + tx('请现在保存新 Token。离开页面后将无法再次查看。') + '</p>' +
          '<output data-user-token-result></output><div class="user-actions"><button class="btn btn-secondary" type="button" data-copy-token>' +
          tx('复制 Token') + '</button>' + (target === data.account ? loginLink : '') + '</div>' + feedback() + '</div>';
        const output = targetSlot.querySelector('output');
        output.textContent = String(reply.data.token || '');
        targetSlot.querySelector('[data-copy-token]').addEventListener('click', async () => {
          try {
            await navigator.clipboard.writeText(output.textContent);
            message(targetSlot, t('已复制'));
          } catch {
            message(targetSlot, t('复制失败，请选中 Token 手动复制'), true);
          }
        });
      }
      return reply;
    });
  }
  if (!requested || !data.canManageOthers) paintToken(data);
  const lookup = el.querySelector('[data-token-lookup]');
  formAction(lookup, async (values) => {
    targetSlot.innerHTML = state('正在检查凭据');
    const user = values.get('user').trim();
    const reply = await ctx.api.request(configPath + '/credentials' + (user ? '?user=' + encodeURIComponent(user) : ''),
      { signal: ctx.signal });
    if (reply.ok) paintToken(reply.data);
    else targetSlot.innerHTML = '';
    return reply;
  });
  lookup?.elements.user.addEventListener('input', () => { targetSlot.innerHTML = ''; });
  if (requested && data.canManageOthers) lookup.requestSubmit();
  formAction(el.querySelector('[data-user-password]'), async (values, form) => {
    const current = values.get('current');
    const password = values.get('new');
    if (password === current) return fail('新密码必须与当前密码不同');
    if (password !== values.get('confirm')) return fail('两次输入的新密码不一致');
    const reply = await ctx.api.request('v1/users/password', { method: 'POST', body: { current, new: password } });
    if (reply.ok && form.isConnected) {
      form.outerHTML = state(reply.data.sessionsRevoked ? '密码已修改，请重新登录' :
        '密码已修改，其他会话的退出尚未确认') + loginLink;
    }
    return reply;
  });
}
