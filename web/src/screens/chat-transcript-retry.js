/* chat-transcript-retry.js —— 转录读面瞬时失败的退避重试与提示（503/超时保留既有内容）。 */
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { loadRetryHtml } from '../core/load-guard.js';

const RETRY_MS = [1000, 2000, 4000, 8000, 15000];
const state = { sid: '', attempt: 0, timer: 0 };

export function clearRetry() {
  if (state.timer) clearTimeout(state.timer);
  state.timer = 0;
}

/** 同会话重试保留退避档位；切换会话则清空计时与档位。 */
export function beginRetry(sid) {
  if (state.sid !== sid) {
    clearRetry();
    state.sid = sid;
    state.attempt = 0;
  }
  clearRetry();
}

export function resetRetry(sid) {
  clearRetry();
  state.sid = sid;
  state.attempt = 0;
}

export function nextRetryDelay() {
  const delay = RETRY_MS[Math.min(state.attempt, RETRY_MS.length - 1)];
  state.attempt += 1;
  return delay;
}

export function scheduleRetry(delay, fn) {
  state.timer = setTimeout(() => {
    state.timer = 0;
    fn();
  }, delay);
}

export function transcriptFailureMessage(status, detail) {
  if (status) return tr('转录暂不可读（') + String(status) + (detail ? ' · ' + detail : '') + tr('）。');
  return tr('转录现读超时或失败——') + (detail || tr('读面不可用'));
}

export function autoRetryLabel(delay) {
  return tr('约 ') + String(Math.max(1, Math.round(delay / 1000))) + tr(' 秒后自动重试');
}

export function transientNoticeHtml(status, auto) {
  return '<span>' + esc(tr('连接暂时不可用（') + (status || tr('网络')) + tr('），保留当前内容，') + auto + tr('。')) + '</span>' +
    '<button type="button" class="btn btn-ghost sm" data-cc-retry="transcript">' + esc(tr('立即重试')) + '</button>';
}

export function transcriptErrorHtml(reason, auto = '') {
  const suffix = auto ? ' · ' + esc(auto) : '';
  return '<div class="chat-col" data-cc-col><div class="chat-empty"><div class="chat-empty-sub">' +
    esc(reason) + suffix + '</div>' + loadRetryHtml('', 'transcript') + '</div></div>';
}

/** 返回 { hard }；瞬时失败保留既有转录、安排退避重试，硬失败替换为空态。 */
export function showTranscriptFailure(box, { sid, status, detail, thrown, keep, retry, onAuto }) {
  const reason = transcriptFailureMessage(status, detail || thrown);
  const transient = status === 0 || status === 408 || status === 429 || status >= 500;
  const retryBtn = () => box.querySelector('[data-cc-retry="transcript"]');
  if (!transient) {
    resetRetry(sid);
    box.innerHTML = transcriptErrorHtml(reason);
    const btn = retryBtn();
    if (btn) btn.addEventListener('click', () => { btn.disabled = true; retry(); });
    return { hard: true };
  }
  const delay = nextRetryDelay();
  const auto = autoRetryLabel(delay);
  if (keep && box.querySelector('[data-cc-col]')) {
    const note = box.querySelector('[data-cc-transient]');
    const noteHTML = transientNoticeHtml(status, auto);
    if (note) note.innerHTML = noteHTML;
    else {
      const col = box.querySelector('[data-cc-col]');
      const markup = '<div class="chat-transient" data-cc-transient role="status">' + noteHTML + '</div>';
      if (col) col.insertAdjacentHTML('beforebegin', markup);
      else box.insertAdjacentHTML('afterbegin', markup);
    }
  } else {
    box.innerHTML = transcriptErrorHtml(reason, auto);
  }
  const btn = retryBtn();
  if (btn) btn.addEventListener('click', () => { btn.disabled = true; resetRetry(sid); retry(); });
  scheduleRetry(delay, onAuto);
  return { hard: false };
}
