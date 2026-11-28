/* session-lifecycle.js —— 会话生命周期 UX 单一权威（issue #67）：
 * 会话两态（进行中可聊 / 已归档只读可查）+ LLM 整理名（uuid 降级详情元数据，清单绝不裸示）——
 * 纯函数零 DOM 直测，chat.js 与 home.js 共用同一判别，防两屏词形漂移。 */

import { esc, trunc } from './format.js';
import { t as tr } from './i18n.js';

/** 裸 uuid 判别（允许 session- 前缀；大小写不敏感）。 */
const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** 终态词表（宿主 state/status 字面；只认显式信号，无信号不猜=默认进行中，避免误锁活会话）。 */
const TERMINAL = new Set([
  'archived', 'archive', 'ended', 'end', 'done', 'finished', 'completed', 'complete',
  'closed', 'close', 'timeout', 'timed-out', 'stalled', 'aborted', 'terminated', 'terminal',
]);

/** isUuid：裸会话 uuid（去 session- 前缀后判）。 */
export function isUuid(v) {
  return UUID_RE.test(String(v == null ? '' : v).replace(/^session[-_]/i, ''));
}

/** sessionTitle：LLM 依首轮整理出的短名——title 为正且非裸 uuid 才认，否则空串（调用方兜底「会话」）。 */
export function sessionTitle(s) {
  const t = String((s && s.title) || '').trim();
  return (t && !isUuid(t)) ? t : '';
}

/** sessionLabel：清单行面名——LLM 名优先，缺席=「会话」（永不拿裸 uuid 当面）。 */
export function sessionLabel(s) {
  return sessionTitle(s) || tr('会话');
}

/** isArchived：已归档（终态/超时）判别。显式 archived=true 或终态 state/status；无信号=false。 */
export function isArchived(s) {
  if (!s) return false;
  if (s.archived === true || s.archived === 'true') return true;
  const st = String(s.state || s.status || s.phase || '').trim().toLowerCase();
  return TERMINAL.has(st);
}

/** sessionMetaHtml：详情元数据小字（uuid 降级位 + 复制锚）——只在详情渲染，清单绝不出现。 */
export function sessionMetaHtml(s) {
  const id = String((s && (s.sessionId || s.id)) || '');
  if (!id) return '';
  return '<div class="chat-sess-meta mono" data-cc-meta-id="' + esc(id) + '">' +
    '<span class="chat-sess-meta-k">' + esc(tr('会话 ID')) + '</span>' +
    '<span class="chat-sess-meta-v">' + esc(trunc(id, 48)) + '</span>' +
    '<button type="button" class="chat-sess-copy" data-cc-copy-id title="' + esc(tr('复制会话 ID')) + '">' +
    esc(tr('复制')) + '</button></div>';
}
