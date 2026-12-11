/* load-guard.js —— #9 P0-2 首帧加载态护栏：
 * 现象：#/session 与 #/chatlist 多次「正在加载…」永久停留（数据实际已可用或读面挂死），
 * 无重试按钮、无错误提示。护栏=读面 Promise.race 超时（缺省 8s）→ 超时/失败=显式错误词
 * + 「重试」按钮出口，不再永久卡加载。纯函数 + 竞速器，node 直测。 */
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

/** 加载超时缺省阈值（毫秒）——首帧读面 8s 无回执即出出口。 */
export const LOAD_TIMEOUT_MS = 8000;

/** 读面竞速：p 先到=透传；超时=reject Error（message=timeout）。ms<=0=不设限。 */
export function loadRace(p, ms) {
  const limit = Number(ms == null ? LOAD_TIMEOUT_MS : ms);
  if (!(limit > 0)) return p;
  return Promise.race([
    p,
    new Promise((_resolve, reject) => setTimeout(() => reject(new Error('timeout')), limit)),
  ]);
}

/** 加载失败/超时占位（纯函数）：显式原因 + 重试按钮（retryKey 由调用方接线）。 */
export function loadRetryHtml(word, retryKey) {
  return '<div class="chat-load-guard"><div class="small faint">' + esc(String(word || '')) + '</div>' +
    '<button type="button" class="btn btn-secondary sm" style="margin-top:6px" data-cc-retry="' +
    esc(String(retryKey || '')) + '">' + esc(tr('重试')) + '</button></div>';
}

/** 超时判别（纯函数）：loadRace 的 reject 统一收敛为「读取超时」词形。 */
export function isLoadTimeout(e) {
  return String((e && e.message) || e) === 'timeout';
}
