/* approval-remark.js —— #8 审批批注面（2026-12-06 用户裁决）：
 * ① 批准/驳回默认必填批注（驳回恒必填；批准默认必填、localStorage 可配置豁免）——
 *    空批注确认按钮直接拒绝提交并内联提示，不再零理由放行/终止；
 * ② 批注输入框旁「LLM 生成」：基于本次 digest/判定上下文由 chat 通路生成一段判定理由
 *    草稿，人可改可弃；通路缺席=显式报错不装可用（与 docFix 同口径）；
 * ③ 批注随判定上行：run 闸=ApprovalGranted/Rejected 载荷 note 字段（#276 人工介入留痕，
 *    引擎落 approval_log）；草稿 Apply=reasonRef 携带批注（approval_log reasonRef 账面）。
 * 纯函数 node 直测 + 弹窗装配。 */
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chatFaces as resolveChatFaces } from '../core/core-faces.js';
import { modalHost, modalBlocked } from './modal.js'; // #478 弹窗挂载点/互斥（挂 body=裸奔无遮罩）

/** 批准豁免配置键（localStorage——默认必填，配置后批准可免批注；驳回不受豁免影响）。 */
export const APPROVE_EXEMPT_KEY = 'ap-approve-remark-exempt';

/** 批准豁免读取（缺席/解析失败=false——默认必填）。 */
export function approveExemptRead() {
  try {
    return globalThis.localStorage && globalThis.localStorage.getItem(APPROVE_EXEMPT_KEY) === '1';
  } catch { return false; }
}

/** 批注必填判定（纯函数）：驳回恒必填；批准=默认必填、豁免配置在场才放行。 */
export function remarkRequired(decision, exemptApprove) {
  return String(decision) === 'reject' ? true : !exemptApprove;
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

/** 批注块 HTML（纯函数）：textarea + 「LLM 生成」按钮 + 内联提示槽。 */
export function remarkBlockHtml(decision, contextText) {
  const req = remarkRequired(decision, approveExemptRead());
  return '<div class="ap-remark" style="margin-top:10px">' +
    '<div class="small" style="margin-bottom:4px"><b>' + esc(tr('批注')) +
    (req ? ' <span style="color:var(--danger)">*</span>' : '') + '</b> ' +
    '<span class="small faint">' + esc(tr('判定理由必填，随判定入审批账，可追溯')) + '</span></div>' +
    '<textarea class="inp" data-ap-remark rows="3" style="width:100%;min-height:5.5em;resize:vertical" placeholder="' +
    esc(tr('为什么批/为什么驳回（必填）——可手写，也可点「LLM 生成」出草稿后修改')) +
    '" data-ap-remark-ctx="' + esc(String(contextText == null ? '' : contextText).slice(0, 2000)) + '"></textarea>' +
    '<div style="margin-top:4px;display:flex;align-items:center;gap:8px">' +
    '<button type="button" class="btn btn-secondary sm" data-ap-remark-llm>' + esc(tr('LLM 生成')) + '</button>' +
    '<span class="small faint" data-ap-remark-hint></span></div></div>';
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
  const f = resolveChatFaces();
  if (!f || typeof f.create !== 'function' || typeof f.send !== 'function' || typeof f.transcript !== 'function') {
    throw new Error(tr('LLM 会话通路未注入——批注请手写。'));
  }
  const cr = await f.create();
  if (cr.status !== 200 || !cr.data || !cr.data.sessionId) {
    throw new Error(tr('LLM 会话创建失败（') + String(cr.status) + tr('）——批注请手写。'));
  }
  const sid = String(cr.data.sessionId);
  const sr = await f.send(sid, llmRemarkPrompt(decision, contextText), 'queue');
  if (sr.status !== 200) {
    throw new Error(tr('LLM 发送失败（') + String(sr.status) + tr('）——批注请手写。'));
  }
  const deadline = Date.now() + (Number(opts.timeoutMs) || 60000);
  while (Date.now() < deadline) {
    await new Promise((r) => setTimeout(r, 1500));
    const trs = await f.transcript(sid, 20);
    if (trs.status === 200 && trs.data && Array.isArray(trs.data.events)) {
      const text = assistantTextOf(trs.data);
      if (text) return remarkOfText(text);
    }
  }
  throw new Error(tr('LLM 生成超时——批注请手写。'));
}

/** 带批注的判定确认弹窗：confirmModal 扩展——正文 + 批注块；空批注（必填档）确认不关闭、
 * 内联提示。resolve {ok, note}（ok=false=取消/关闭）。 */
export function remarkConfirmModal(opts) {
  const o = opts || {};
  const decision = String(o.decision || 'approve');
  return new Promise((resolve) => {
    if (modalBlocked()) { resolve({ ok: false, note: '', blocked: true }); return; } // #478 模态互斥
    const modal = document.createElement('div');
    modal.className = 'chat-modal';
    modal.setAttribute('data-cc-modal', '1');
    const confirmCls = o.danger ? 'btn btn-ghost btn-danger' : 'btn btn-primary';
    modal.innerHTML = '<div class="chat-modal-mask" data-cc-modal-mask></div>' +
      '<div class="chat-modal-panel" style="width:520px;max-width:calc(100vw - 48px)">' +
      '<div class="chat-modal-head"><div class="chat-modal-title">' + esc(tr(o.title || tr('确认操作'))) + '</div></div>' +
      '<div class="chat-modal-body"><div class="small" style="line-height:1.6;white-space:pre-line">' + (o.body || '') + '</div>' +
      remarkBlockHtml(decision, o.contextText || '') + '</div>' +
      '<div style="display:flex;justify-content:flex-end;gap:8px;padding:12px 16px 16px">' +
      '<button type="button" class="btn btn-secondary sm" data-cc-modal-cancel>' + esc(tr(o.cancelText || '取消')) + '</button>' +
      '<button type="button" class="' + confirmCls + ' sm" data-cc-modal-ok>' + esc(tr(o.confirmText || '确定')) + '</button>' +
      '</div></div>';
    const done = (v) => {
      modal.remove();
      document.removeEventListener('keydown', onKey, true); // #478 ESC 关闭（confirmModal 同纪律）
      resolve(v);
    };
    const onKey = (e) => { if (e.key === 'Escape') done({ ok: false, note: '' }); };
    document.addEventListener('keydown', onKey, true);
    const ta = modal.querySelector('[data-ap-remark]');
    const hint = modal.querySelector('[data-ap-remark-hint]');
    const okBtn = modal.querySelector('[data-cc-modal-ok]');
    modal.querySelector('[data-cc-modal-cancel]').addEventListener('click', () => done({ ok: false, note: '' }));
    modal.querySelector('[data-cc-modal-mask]').addEventListener('click', () => done({ ok: false, note: '' }));
    const llmBtn = modal.querySelector('[data-ap-remark-llm]');
    if (llmBtn) llmBtn.addEventListener('click', async () => {
      llmBtn.disabled = true;
      llmBtn.textContent = tr('生成中…');
      try {
        const text = await llmGenerateRemark(decision, (ta && ta.getAttribute('data-ap-remark-ctx')) || '');
        if (ta) ta.value = text;
        if (hint) hint.textContent = tr('已生成草稿——可修改后提交');
      } catch (e) {
        if (hint) hint.textContent = String((e && e.message) || e);
      } finally {
        llmBtn.disabled = false;
        llmBtn.textContent = tr('LLM 生成');
      }
    });
    okBtn.addEventListener('click', () => {
      const note = remarkOfText(ta && ta.value);
      if (remarkRequired(decision, approveExemptRead()) && !remarkValid(note)) {
        if (hint) hint.textContent = tr('批注必填——请填写判定理由后再提交。');
        if (ta) ta.focus();
        return; // 不关闭弹窗（空批注禁止提交）
      }
      done({ ok: true, note });
    });
    modalHost().appendChild(modal); // #478：挂 .cc-app 样式树（挂 body=零样式命中裸奔）
    if (ta) ta.focus(); // 入文档树后再聚焦（先聚焦后挂载=焦点落空，首次输入不进框）
    else okBtn.focus();
  });
}

/** 草稿 Apply 的 reasonRef 批注携带（纯函数）：批注在场=「console:approve · 批注：<note>」；
 * 豁免空批注=既有词形不变。 */
export function approveReasonRefOf(note) {
  const n = remarkOfText(note);
  return n ? 'console:approve · 批注：' + n : 'console:approve';
}
