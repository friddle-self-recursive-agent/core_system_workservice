/* doc-page-dock.js —— 文档编辑页「页面坞」（对着产品页面编辑文档）。
 *
 * 页面承载 = browser surface（宿主机 driverless Chrome，chrome-driverless 同款纯 CDP，
 * 由 X-Frame-Options/CSP 限制的页面也能内嵌）：
 *   POST /v1/browser-sessions（开会话，同址复用）→ POST /v1/surfaces/{id}/attach（ticket）
 *   → mountScreenView（帧流 + 点击/输入/滚动回传，与 Surface 页同一 renderer 协议）。
 * 登录协助走 stream 的 command 事件（code=login，凭据 base64 一次性下发）——
 * 凭据不落盘、不入日志；地址记忆只存本机 localStorage。 */
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { mountScreenView } from '../core/surface-view.js';

const RECENT_KEY = 'cc.docpage.urls';
const RECENT_MAX = 8;

/** utf8b64：UTF-8 安全的 base64（命令载荷通道；账号密码可能是中文）。 */
export function utf8b64(s) {
  const bytes = new TextEncoder().encode(String(s == null ? '' : s));
  let bin = '';
  for (const b of bytes) bin += String.fromCharCode(b);
  return btoa(bin);
}

/** readRecentUrls：本机最近打开过的页面地址（新址在前，封顶 8 条）。 */
export function readRecentUrls() {
  try {
    const raw = globalThis.localStorage && globalThis.localStorage.getItem(RECENT_KEY);
    const list = raw ? JSON.parse(raw) : [];
    return Array.isArray(list) ? list.filter((u) => typeof u === 'string' && u).slice(0, RECENT_MAX) : [];
  } catch {
    return [];
  }
}

/** rememberUrl：记录本次地址（去重置顶）+ 每文档末次地址。写失败静默。 */
export function rememberUrl(docKey, url) {
  try {
    if (!globalThis.localStorage) return;
    const rest = readRecentUrls().filter((u) => u !== url);
    globalThis.localStorage.setItem(RECENT_KEY, JSON.stringify([url, ...rest].slice(0, RECENT_MAX)));
    if (docKey) globalThis.localStorage.setItem('cc.docpage.last.' + docKey, url);
  } catch { /* 隐私模式：记不住也不影响主路径 */ }
}

/** readLastUrl：该文档上次打开的页面地址（无记录/隐私模式=空）。 */
export function readLastUrl(docKey) {
  try {
    return (docKey && globalThis.localStorage && globalThis.localStorage.getItem('cc.docpage.last.' + docKey)) || '';
  } catch {
    return '';
  }
}

function dockHtml(recent, last) {
  const options = readRecentUrls().concat(last && !readRecentUrls().includes(last) ? [last] : []);
  return '<div class="ddedit-dock-bar">' +
    '<input class="inp" data-dpd-url list="dpd-url-options" placeholder="https://…" ' +
    'aria-label="' + esc(tr('页面地址')) + '" value="' + esc(last) + '">' +
    '<datalist id="dpd-url-options">' + options.map((u) => '<option value="' + esc(u) + '"></option>').join('') + '</datalist>' +
    '<button type="button" class="btn btn-secondary sm" data-dpd-open>' + esc(tr('打开')) + '</button>' +
    '<button type="button" class="btn btn-ghost sm" data-dpd-reload disabled title="' + esc(tr('刷新页面')) + '">' + esc(tr('刷新')) + '</button>' +
    '<button type="button" class="btn btn-ghost sm" data-dpd-login disabled title="' + esc(tr('输入账号密码由系统协助登录')) + '">' + esc(tr('登录…')) + '</button>' +
    '<button type="button" class="btn btn-ghost sm" data-dpd-close disabled title="' + esc(tr('关闭页面会话')) + '">' + esc(tr('关闭')) + '</button>' +
    '</div>' +
    '<div class="ddedit-dock-view" data-dpd-view><div class="small faint dpd-hint">' +
    esc(tr('输入页面地址后点「打开」：页面由宿主机 driverless Chrome 承载，可点击/输入/滚动；需要登录时点「登录…」。')) +
    '</div></div>' +
    '<div class="ddedit-dock-status" data-dpd-status role="status"></div>' +
    '<div class="ddedit-dock-login" data-dpd-login-box hidden>' +
    '<div class="row"><input class="inp" data-dpd-user placeholder="' + esc(tr('账号')) + '" autocomplete="off"></div>' +
    '<div class="row"><input class="inp" type="password" data-dpd-pass placeholder="' + esc(tr('密码')) + '" autocomplete="new-password"></div>' +
    '<div class="row tiny faint"><label><input type="checkbox" data-dpd-submit checked> ' + esc(tr('填完自动提交')) + '</label></div>' +
    '<details><summary class="tiny faint">' + esc(tr('高级：控件选择器（缺省自动识别）')) + '</summary>' +
    '<div class="row"><input class="inp" data-dpd-usel placeholder="' + esc(tr('用户名选择器')) + '"></div>' +
    '<div class="row"><input class="inp" data-dpd-psel placeholder="' + esc(tr('密码选择器')) + '"></div>' +
    '<div class="row"><input class="inp" data-dpd-ssel placeholder="' + esc(tr('提交选择器')) + '"></div></details>' +
    '<div class="row">' +
    '<button type="button" class="btn btn-secondary sm" data-dpd-login-go>' + esc(tr('填入并登录')) + '</button>' +
    '<button type="button" class="btn btn-ghost sm" data-dpd-login-cancel>' + esc(tr('取消')) + '</button>' +
    '</div></div>';
}

/** mountDocPageDock：挂载页面坞到 root（编辑页第 4 栏）。返回 { destroy }。
 * api=控制台 API 面（request）；docKey=文档标识（记忆末次地址用）。 */
export function mountDocPageDock({ win, doc, root, api, docKey }) {
  const last = readLastUrl(docKey);
  root.innerHTML = dockHtml(readRecentUrls(), last);
  const $ = (sel) => root.querySelector(sel);
  const url = $('[data-dpd-url]');
  const viewBox = $('[data-dpd-view]');
  const status = $('[data-dpd-status]');
  const loginBox = $('[data-dpd-login-box]');
  const btnReload = $('[data-dpd-reload]');
  const btnLogin = $('[data-dpd-login]');
  const btnClose = $('[data-dpd-close]');
  const say = (t) => { status.textContent = t; };
  let live = null; // mountScreenView 句柄
  let surfaceId = '';
  let busy = false;

  const setConnected = (on) => {
    btnReload.disabled = !on;
    btnLogin.disabled = !on;
    btnClose.disabled = !on;
  };
  const teardownView = () => {
    if (live) { live.close(); live = null; }
    setConnected(false);
    surfaceId = '';
  };

  async function open() {
    const target = String(url.value || '').trim();
    if (!target || busy) return;
    if (!/^https?:\/\//i.test(target)) {
      say(tr('地址需以 http:// 或 https:// 开头'));
      return;
    }
    busy = true;
    say(tr('正在打开页面…'));
    try {
      const opened = await api.request('v1/browser-sessions', { method: 'POST', body: { url: target } });
      if (!opened || !opened.ok) {
        say(tr('页面会话打开失败：') + String((opened && opened.error) || tr('服务无响应')));
        return;
      }
      const s = (opened.data && opened.data.surface) || {};
      surfaceId = String(s.id || '');
      if (!surfaceId) {
        say(tr('页面会话打开失败：') + tr('回执缺 surfaceId'));
        return;
      }
      const att = await api.request('v1/surfaces/' + encodeURIComponent(surfaceId) + '/attach', { method: 'POST', body: { mode: 'control' } });
      if (!att || !att.ok) {
        say(tr('画面接入失败：') + String((att && att.error) || tr('服务无响应')));
        return;
      }
      const a = att.data || {};
      live = mountScreenView({
        win, doc, root: viewBox, streamPath: a.streamPath || ('/v1/surfaces/' + encodeURIComponent(surfaceId) + '/stream'),
        ticket: a.ticket || '', mode: 'control', alt: target,
        wrapStyle: 'position:relative;display:flex;align-items:center;justify-content:center;height:100%;min-height:0;background:#111;outline:none',
        onStatus: (t) => say(t),
      });
      setConnected(true);
      rememberUrl(docKey, target);
      say(opened.data.reused ? tr('已连接（复用现有页面会话）') : tr('已连接'));
    } catch (e) {
      say(tr('页面会话异常：') + String((e && e.message) || e));
    } finally {
      busy = false;
    }
  }

  async function closeSession() {
    teardownView();
    viewBox.innerHTML = '<div class="small faint dpd-hint">' + esc(tr('页面已关闭。输入地址再开。')) + '</div>';
    say('');
    if (!surfaceId) return;
    const id = surfaceId;
    surfaceId = '';
    try { await api.request('v1/surfaces/' + encodeURIComponent(id) + '/close', { method: 'POST', body: {} }); } catch { /* 已关即视为成功 */ }
  }

  $('[data-dpd-open]').addEventListener('click', open);
  url.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); open(); } });
  btnReload.addEventListener('click', () => { if (live) live.send({ type: 'command', code: 'reload', text: '' }); });
  btnClose.addEventListener('click', closeSession);
  btnLogin.addEventListener('click', () => {
    loginBox.hidden = !loginBox.hidden;
    if (!loginBox.hidden) $('[data-dpd-user]').focus();
  });
  $('[data-dpd-login-cancel]').addEventListener('click', () => { loginBox.hidden = true; });
  $('[data-dpd-login-go]').addEventListener('click', () => {
    if (!live) return;
    const username = String($('[data-dpd-user]').value || '');
    const password = String($('[data-dpd-pass]').value || '');
    if (!username && !password) {
      say(tr('请先填写账号或密码'));
      return;
    }
    const payload = {
      username,
      password,
      submit: $('[data-dpd-submit]').checked,
      usernameSelector: String($('[data-dpd-usel]').value || '').trim(),
      passwordSelector: String($('[data-dpd-psel]').value || '').trim(),
      submitSelector: String($('[data-dpd-ssel]').value || '').trim(),
    };
    for (const k of ['usernameSelector', 'passwordSelector', 'submitSelector']) {
      if (!payload[k]) delete payload[k];
    }
    live.send({ type: 'command', code: 'login', text: utf8b64(JSON.stringify(payload)) });
    $('[data-dpd-pass]').value = ''; // 密码不驻留 DOM
    loginBox.hidden = true;
    say(tr('已提交登录：账号密码已在页面中填写，请在画面确认结果'));
  });

  return {
    destroy() {
      teardownView();
      root.replaceChildren();
    },
  };
}
