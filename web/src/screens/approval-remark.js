/* approval-remark.js —— #8 审批批注面（2026-12-06 用户裁决；2026-12-26 用户改口）：
 * ① 批准不再单设 LLM 按钮：批注留空即默认在提交时自动调 LLM 生成批注并自动批准；
 *    手写批注则直接用于批准。驳回仍必填批注，并可先起草再改。
 * ② 批注随判定上行：run 闸=ApprovalGranted/Rejected 载荷 note 字段（#276 人工介入留痕，
 *    引擎落 approval_log）；草稿 Apply=reasonRef 携带批注（approval_log reasonRef 账面）。
 * 纯函数 node 直测 + 弹窗装配。 */
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chatFaces as resolveChatFaces } from '../core/core-faces.js';
import { createConfirmDialog, showDialog } from '../library/dialog.js';

/** 批准豁免配置键（localStorage——默认必填，配置后批准可免批注；驳回不受豁免影响）。 */
export const APPROVE_EXEMPT_KEY = 'ap-approve-remark-exempt';

/** 批准豁免读取（缺席/解析失败=false——默认必填）。 */
export function approveExemptRead() {
  try {
    return globalThis.localStorage && globalThis.localStorage.getItem(APPROVE_EXEMPT_KEY) === '1';
  } catch { return false; }
}

/** 手写批注必填判定（纯函数）：驳回恒必填；批准留空自动生成批注，不要求手写。 */
export function remarkRequired(decision, exemptApprove) {
  return String(decision) !== 'approve';
}

/** 批注规整（纯函数）：trim + 上限 500 字符（超出截断——账面字段长度护栏）。 */
export function remarkOfText(v) {
  const s = String(v == null ? '' : v).trim();
  return Array.from(s).slice(0, 500).join('');
}

/** 批注是否有效（纯函数）：非空即有效。 */
export function remarkValid(text) {
  return remarkOfText(text).length > 0;
}

/** 批注块 HTML（纯函数）：手写批注和按判定类型区分的辅助操作。 */
export function remarkBlockHtml(decision, contextText) {
  const approve = decision === 'approve';
  const req = remarkRequired(decision, approveExemptRead());
  return '<div class="ap-remark mt-25">' +
    '<div class="small mb-1"><b>' + esc(tr('批注')) +
    (req ? ' <span  class="kx-color-var-danger">*</span>' : '') + '</b> ' +
    '<span class="small faint">' + esc(approve ? tr('留空将自动生成批注并提交批准，也可以手写批注后确认。') : tr('驳回理由必填，确认后记入审批记录。')) + '</span></div>' +
    '<textarea class="inp kx-width-100 kx-min-height-5-5em kx-resize-vertical" data-ap-remark rows="3"  placeholder="' +
    esc(approve ? tr('填写批准理由（留空自动生成）') : tr('填写驳回理由')) +
    '" data-ap-remark-ctx="' + esc(String(contextText == null ? '' : contextText).slice(0, 2000)) + '"></textarea>' +
    '<div class="mt-1 d-flex align-items-center gap-2">' +
    (approve ? '' : '<button type="button" class="btn sm btn-secondary" data-ap-remark-llm>' + esc(tr('生成驳回理由草稿')) + '</button>') +
    '<span class="small faint" role="status" data-ap-remark-hint></span></div></div>';
}

/** LLM 生成批注提示词（纯函数）：判定上下文 → 一段人读判定理由（不编造未提供的事实）。 */
export function llmRemarkPrompt(decision, contextText) {
  return tr('你是审批助手。请为下面这次') + (String(decision) === 'reject' ? tr('驳回') : tr('批准')) +
    tr('判定写一段判定理由批注（中文，2~4 句）：说明关键依据与影响；只依据给定上下文，不编造未提供的事实；直接输出批注正文，不要解释。\n判定上下文：\n') +
    String(contextText == null ? '' : contextText).slice(0, 2000);
}

/** 转录 → 最后一条助手文本（纯函数）。 */
export function assistantTextOf(data) {
  const evs = (data && Array.isArray(data.events)) ? data.events : [];
  for (let i = evs.length - 1; i >= 0; i--) {
    const e = evs[i] || {};
    const d = e.data || {};
    if (e.type !== 'assistant/message') continue;
    const msg = d.message || d;
    const blocks = Array.isArray(msg.content) ? msg.content : [];
    const text = blocks.filter((b) => b && b.type === 'text').map((b) => b.text).join('\n').trim();
    if (text) return text;
  }
  return '';
}

/** LLM 生成批注：chat 通路（宿主优先、core 兜底）create→send→轮询 transcript；
 * 通路缺席/发送失败/超时=显式错误抛出（不装可用、不静默）。 */
export async function llmGenerateRemark(decision, contextText, opts = {}) {
  const f = resolveChatFaces('create', 'send', 'transcript');
  if (!f || typeof f.create !== 'function' || typeof f.send !== 'function' || typeof f.transcript !== 'function') {
    throw new Error(tr('LLM 会话通路未注入——批注请手写。'));
  }
  const cr = await f.create();
  opts.signal?.throwIfAborted();
  if (cr.status !== 200 || !cr.data || !cr.data.sessionId) {
    throw new Error(tr('LLM 会话创建失败（') + String(cr.status) + tr('）——批注请手写。'));
  }
  const sid = String(cr.data.sessionId);
  // Use text-only suggestions so quoted workflow commands cannot dispatch a task.
  const prompt = llmRemarkPrompt(decision, contextText);
  const sr = f.suggestDocument ? await f.suggestDocument(sid, prompt) : await f.send(sid, prompt, 'queue');
  if (![200, 202].includes(sr.status) || sr.data?.ok === false) {
    throw new Error(tr('LLM 发送失败（') + String(sr.status) + tr('）——批注请手写。'));
  }
  const deadline = Date.now() + (Number(opts.timeoutMs) || 60000);
  while (Date.now() < deadline) {
    opts.signal?.throwIfAborted();
    const trs = await f.transcript(sid, 20);
    const events = trs.data?.events;
    if (trs.status === 200 && Array.isArray(events)) {
      const end = events.findLast(e => e.type === 'turn/end');
      const text = assistantTextOf(trs.data);
      if (events.some(e => e.type === 'notice/error') || (end && (end.data?.reason !== 'completed' || !text))) {
        throw new Error(tr('批注生成失败，未提交。请重试或手写批注。'));
      }
      if (text && (end || !events.some(e => e.type === 'turn/start'))) return remarkOfText(text);
    }
    await new Promise((r) => setTimeout(r, 1500));
  }
  throw new Error(tr('LLM 生成超时——批注请手写。'));
}

/** 带批注的判定确认弹窗：confirmModal 扩展——正文 + 批注块；空批注（必填档）确认不关闭、
 * 内联提示。resolve {ok, note}（ok=false=取消/关闭）。 */
export async function remarkConfirmModal(options = {}) {
  const decision = String(options.decision || 'approve');
  const modal = createConfirmDialog(options, {
    bodySuffix: remarkBlockHtml(decision, options.contextText || ''),
    wide: true,
  });
  let outcome = { ok: false, note: '' };
  let finish;
  const result = new Promise((resolve) => { finish = resolve; });
  const close = await showDialog(modal, {
    initialFocus: '[data-ap-remark]',
    onClose: () => finish(outcome),
  });
  if (!close) return { ...outcome, blocked: true };
  const ta = modal.querySelector('[data-ap-remark]');
  const hint = modal.querySelector('[data-ap-remark-hint]');
  const okBtn = modal.querySelector('[data-cc-modal-ok]');
  modal.querySelector('[data-cc-modal-cancel]').addEventListener('click', close);
  const llmBtn = modal.querySelector('[data-ap-remark-llm]');
  const cancel = new AbortController();
  modal.addEventListener('hide.bs.modal', () => cancel.abort(), { once: true });
  const approve = decision === 'approve';
  const okLabel = okBtn.textContent;
  let finished = false;
  let submitting = false;
  if (llmBtn) {
    const llmLabel = llmBtn.textContent;
    llmBtn.addEventListener('click', async () => {
      if (llmBtn.disabled || cancel.signal.aborted) return;
      llmBtn.disabled = okBtn.disabled = ta.readOnly = true;
      llmBtn.textContent = tr('生成中…');
      hint.textContent = '';
      try {
        const note = await llmGenerateRemark(decision, ta.getAttribute('data-ap-remark-ctx'), { signal: cancel.signal });
        if (cancel.signal.aborted || !modal.isConnected) return;
        if (!remarkValid(note)) throw new Error(tr('批注生成失败，未提交。请重试或手写批注。'));
        ta.value = note;
        hint.textContent = tr('已生成草稿——可修改后提交');
      } catch (e) {
        if (!cancel.signal.aborted) hint.textContent = String(e?.message || e);
      } finally {
        if (!cancel.signal.aborted) {
          ta.readOnly = okBtn.disabled = false;
          llmBtn.textContent = llmLabel;
        }
      }
    });
  }
  okBtn.addEventListener('click', async () => {
    if (okBtn.disabled || submitting || finished || cancel.signal.aborted) return;
    const note = remarkOfText(ta && ta.value);
    if (remarkValid(note)) {
      finished = true;
      outcome = { ok: true, note };
      close();
      return;
    }
    if (remarkRequired(decision, approveExemptRead())) {
      if (hint) hint.textContent = tr('批注必填——请填写判定理由后再提交。');
      if (ta) ta.focus();
      return; // 不关闭弹窗（空批注禁止提交）
    }
    // 批准留空=默认走自动 LLM 生成批注，生成后立即提交批准。
    submitting = true;
    okBtn.disabled = true;
    okBtn.textContent = tr('生成批注中…');
    ta.readOnly = true;
    hint.textContent = tr('正在自动生成批注并提交批准…');
    try {
      const generated = await llmGenerateRemark(decision, ta.getAttribute('data-ap-remark-ctx'), { signal: cancel.signal });
      if (cancel.signal.aborted || !modal.isConnected) return;
      if (!remarkValid(generated)) throw new Error(tr('批注生成失败，未提交。请重试或手写批注。'));
      finished = true;
      outcome = { ok: true, note: generated };
      close();
    } catch (e) {
      if (!cancel.signal.aborted) {
        hint.textContent = String(e?.message || e);
        if (ta) ta.focus();
      }
    } finally {
      submitting = false;
      if (!finished && !cancel.signal.aborted && modal.isConnected) {
        okBtn.disabled = false;
        okBtn.textContent = okLabel;
        ta.readOnly = false;
      }
    }
  });
  return result;
}

/** 草稿 Apply 的 reasonRef 批注携带（纯函数）：批注在场=「console:approve · 批注：<note>」；
 * 豁免空批注=既有形态不变。 */
export function approveReasonRefOf(note) {
  const n = remarkOfText(note);
  return n ? 'console:approve · 批注：' + n : 'console:approve';
}
