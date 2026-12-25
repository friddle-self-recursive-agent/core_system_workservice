import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { emptyBox } from '../render/chips.js';

export function designDocErrorHtml(title, result, action) {
  const reason = result?.status === 503 ? tr('文档服务暂时不可用，请稍后重试。') : tr('请重试读取设计文档。');
  const detail = result?.error ? '<details class="read-error-details"><summary>' + esc(tr('技术详情')) +
    '</summary><p>' + esc(String(result.error)) + '</p></details>' : '';
  return emptyBox(title, reason, action) + detail;
}

// The reader can stay mounted while a single-replica controller is rolling.
// Retry only the read, never an edit, a draft write, or an Apply.
const bodyRetryMs = [1000, 2500, 5000, 10000, 15000, 20000, 20000, 20000];

export function showDesignReadFailure({ box, signal, current, attempt, result, reload }) {
  const delay = [0, 408, 502, 503, 504].includes(result?.status) ? bodyRetryMs[attempt] : 0;
  const button = '<button type="button" class="btn btn-secondary sm" data-dd-retry-body>' + esc(tr('重试')) + '</button>';
  box.innerHTML = delay
    ? '<p>' + esc(tr('文档服务暂时不可用，正在自动重试。')) + '</p>' + button
    : designDocErrorHtml(tr('正文暂不可读'), result, button);
  let timer;
  const cancel = () => clearTimeout(timer);
  const retry = next => {
    cancel();
    signal?.removeEventListener('abort', cancel);
    if (!current()) return;
    box.textContent = tr('正在读取正文…');
    reload(next);
  };
  if (delay) {
    timer = setTimeout(() => retry(attempt + 1), delay);
    signal?.addEventListener('abort', cancel, { once: true });
  }
  box.querySelector('[data-dd-retry-body]')?.addEventListener('click', () => retry(0), { once: true });
}
