/* login.js —— #254 控制台登录页（#/login）+ 顶栏登录态。
 *
 * 两条主体来源并存（issue 边界：单机自用不强制登录）：
 *   ① authentik SSO：按钮 → GET /v1/auth/login-url → 浏览器跳 authentik → 回跳
 *      /v1/auth/callback（服务端兑换 code+PKCE，写现有 usersys 会话账，Set-Cookie）；
 *   ② builtin token：账号 + token 表单 → POST /v1/users/login（既有 #169 通路）。
 *
 * 登录成功后把主体写入 localStorage.cc.subject——api.js 的 X-Core-Subject 写面头即取此处
 * （user/roles/groups）；退出时清除，回到既有「单操作员缺省主体」路径。
 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { toast } from './modal.js';

export const LOGIN_ROUTE = 'login';

/** 从 hash（#/login?error=…）取错误词（router 只切路径，query 留在这里解析）。 */
export function loginErrorFromHash(hash) {
  const raw = String(hash || '');
  const q = raw.indexOf('?');
  if (q < 0) return '';
  try {
    return new URLSearchParams(raw.slice(q + 1)).get('error') || '';
  } catch { return ''; }
}

/** T-SEC-01：从 hash 取 next（登录成功后回原视图；须以 / 开头防外跳）。 */
export function loginNextFromHash(hash) {
  const raw = String(hash || '');
  const q = raw.indexOf('?');
  if (q < 0) return '';
  try {
    const n = new URLSearchParams(raw.slice(q + 1)).get('next') || '';
    return n.startsWith('/') && !n.startsWith('//') ? n : '';
  } catch { return ''; }
}

/** T-SEC-01：next 视图词 → hash 路由词（/xxx?y → #/xxx?y；根=回 home）。 */
export function nextToHash(next) {
  const n = String(next || '');
  if (!n.startsWith('/') || n.startsWith('//')) return '#/home';
  if (n === '/' || n === '') return '#/home';
  return '#' + n;
}

/** /v1/users/me 回执 → 可入 X-Core-Subject 的主体（只挑权限判定字段）。 */
export function subjectFromMe(me) {
  const m = me && typeof me === 'object' ? me : {};
  return {
    user: String(m.user || ''),
    roles: Array.isArray(m.roles) ? m.roles.map(String) : [],
    groups: Array.isArray(m.groups) ? m.groups.map(String) : [],
  };
}

/** 记住登录主体（写面头来源；localStorage 不可用=静默降级，服务端会话仍会注入主体）。 */
export function rememberSubject(me) {
  const subj = subjectFromMe(me);
  if (!subj.user) return subj;
  try { localStorage.setItem('cc.subject', JSON.stringify(subj)); } catch { /* 降级 */ }
  return subj;
}

/** 清除登录主体（退出后回到缺省操作员路径）。 */
export function forgetSubject() {
  try { localStorage.removeItem('cc.subject'); } catch { /* 降级 */ }
}

/** 登录页纯函数（机械直测）：SSO 主按钮 + builtin token 备选表单 + 错误词。 */
export function loginScreenHtml(errorText = '') {
  return '<div class="view-inner" data-cc-login="1">' +
    '<div class="login-wrap"><section class="card login-card">' +
    '<div class="login-brand"><span class="logo-mark">F</span><span class="login-title">' + esc(tr('登录')) + '</span></div>' +
    '<div class="small faint login-sub">' + esc(tr('未登录也可只读浏览；写面（apply/密钥/审批）需要登录主体。')) + '</div>' +
    (errorText ? '<div class="login-err" data-login-error="1">' + esc(errorText) + '</div>' : '') +
    '<div class="login-sso"><button type="button" class="btn acc" data-sso-login="1">' +
    esc(tr('使用 authentik 账号密码登录')) + '</button>' +
    '<div class="small faint" data-login-sso-msg></div></div>' +
    '<div class="login-sep"><span>' + esc(tr('或使用内置 token')) + '</span></div>' +
    '<form data-login-token="1">' +
    '<div class="small faint">' + esc(tr('账号')) + '</div>' +
    '<input class="inp mono" data-login-user value="user/global/builtin-user" style="width:100%" />' +
    '<div class="small faint" style="margin-top:6px">' + esc(tr('token（只用于本次校验，不落盘不回显）')) + '</div>' +
    '<input class="inp mono" type="password" data-login-cred autocomplete="current-password" style="width:100%" />' +
    '<div style="margin-top:10px;display:flex;gap:8px;align-items:center">' +
    '<button type="submit" class="btn">' + esc(tr('用 token 登录')) + '</button>' +
    '<span class="small faint" data-login-token-msg></span></div></form>' +
    '</section></div></div>';
}

/** 顶栏登录态（异步注水；未登录=登录入口，已登录=用户名+退出）。 */
export async function paintAuthControl(root, ctx) {
  if (!root || !ctx || !ctx.api) return;
  const slot = root.querySelector('[data-auth-slot]');
  if (!slot) return;
  let me = null;
  try {
    const r = await ctx.api.usersMe();
    if (r && r.ok && r.data && r.data.user) me = r.data;
  } catch { /* 读失败=未登录词形（不冒充已登录） */ }
  if (!slot.isConnected) return;
  /* #292：探测有果才亮槽位——首帧不再有「绿点在线 + 登录」并存的词形矛盾。 */
  slot.hidden = false;
  if (me) {
    rememberSubject(me);
    const name = String(me.display || me.user);
    slot.innerHTML = '<span class="topbar-user" data-auth-user title="' + esc(me.user) + '">' +
      esc(name) + '</span><button type="button" class="topbar-icon topbar-logout" data-auth-logout="1" title="' +
      esc(tr('退出登录')) + '" aria-label="' + esc(tr('退出登录')) + '">⏻</button>';
    const btn = slot.querySelector('[data-auth-logout]');
    if (btn) btn.addEventListener('click', () => logout(ctx));
    return;
  }
  forgetSubject();
  slot.innerHTML = '<button type="button" class="topbar-link" data-go="' + LOGIN_ROUTE + '">' +
    esc(tr('登录')) + '</button>';
}

/** 退出：清本地主体 + POST /v1/auth/logout（服务端删会话票并给 end-session URL）。 */
export async function logout(ctx) {
  forgetSubject();
  let target = '/#/home';
  try {
    const r = await ctx.api.authLogout();
    if (r && r.ok && r.data && r.data.logoutUrl) target = String(r.data.logoutUrl);
  } catch { /* 网络失败=本地退出照常成立 */ }
  if (typeof location !== 'undefined') location.href = target;
}

/** 登录页渲染 + 交互接线。 */
export function render(el, ctx) {
  const err = loginErrorFromHash(typeof location !== 'undefined' ? location.hash : '');
  el.innerHTML = loginScreenHtml(err);
  const ssoMsg = el.querySelector('[data-login-sso-msg]');
  const tokenMsg = el.querySelector('[data-login-token-msg]');

  const sso = el.querySelector('[data-sso-login]');
  if (sso) {
    sso.addEventListener('click', async () => {
      if (ssoMsg) ssoMsg.textContent = tr('正在获取 authentik 登录地址…');
      const hash = typeof location !== 'undefined' ? String(location.hash || '') : '';
      const here = hash ? (hash.startsWith('#') ? '/' + hash : hash) : '';
      const r = await ctx.api.authLoginUrl(here);
      if (!r.ok || !r.data || !r.data.url) {
        if (ssoMsg) ssoMsg.textContent = tr('SSO 登录不可用：') + String((r && r.error) || 'login-url 未返回');
        return;
      }
      if (typeof location !== 'undefined') location.href = String(r.data.url);
    });
  }

  const form = el.querySelector('[data-login-token]');
  if (form) {
    form.addEventListener('submit', async (ev) => {
      ev.preventDefault();
      const next = loginNextFromHash(typeof location !== 'undefined' ? location.hash : '');
      const user = String((el.querySelector('[data-login-user]') || {}).value || '').trim();
      const cred = String((el.querySelector('[data-login-cred]') || {}).value || '');
      if (!cred) { if (tokenMsg) tokenMsg.textContent = tr('token 不能为空'); return; }
      if (tokenMsg) tokenMsg.textContent = tr('校验中…');
      let ok = false;
      /* ① builtin 账号+token（usersys 既有通路）。 */
      const r = await ctx.api.usersLogin(user || 'user/global/builtin-user', cred);
      const credEl = el.querySelector('[data-login-cred]');
      if (credEl) credEl.value = ''; // 凭据受理即弃（页面零残留）
      if (r.ok) {
        ok = true;
        const me = await ctx.api.usersMe();
        if (me.ok && me.data) rememberSubject(me.data);
      } else {
        /* ② T-SEC-01 env-token 通路：GET ?token= 命中即服务端落 HttpOnly cookie
         * （token 不进前端存储）；再 probe 秘密面（最严读面）判 401 与否验证 cookie 生效。 */
        await ctx.api.authTokenVerify(cred);
        const probe = await ctx.api.secretsProbe();
        if (!probe.ok && probe.status === 401) {
          if (tokenMsg) tokenMsg.textContent = tr('登录失败：token 不被接受（') + String(r.error || r.status) + tr('）');
          return;
        }
        ok = true; // probe 放行=cookie 已生效（probe 自身 401 已由 api.js 豁免跳转——本页在 login）
      }
      if (!ok) { if (tokenMsg) tokenMsg.textContent = tr('登录失败：') + String(r.error || r.status); return; }
      toast(tr('已登录'), 'accent');
      if (typeof location !== 'undefined' && next) {
        location.hash = nextToHash(next); // 登录后回原视图（T-SEC-01 next 通路）
        return;
      }
      if (ctx.router) ctx.router.go('home');
    });
  }

  /* T-SEC-01：SSO 未配置（/v1/auth/status configured:false）=隐藏 authentik 按钮——
   * 单机 env-token 部署不给一个点了必失败的假入口。 */
  (async () => {
    try {
      const st = await ctx.api.authStatus();
      if (st && st.ok && st.data && st.data.configured === false) {
        const wrap = el.querySelector('.login-sso');
        if (wrap) wrap.style.display = 'none';
      }
    } catch { /* 探测失败=按钮照显（点了给显式错误词） */ }
  })();
}
