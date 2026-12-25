/* approval-revise.js —— #357 复议屏（2026-12-08 用户裁决）：审批卡「复议」=对提案内容
 * 的协商修改入口（不是通用编辑器——「编辑器」形态已退役），点击进入「文档 + LLM 编辑」界面：
 *   左侧：提案目标文档当前全文（可编辑——工作副本手改；diff 视图保留）；
 *   右栏：LLM 对话窗——审批人自然语言下修改指令，LLM 出修订稿（docFix 契约同款，
 *          宿主 __CC.chatFaces.docFix → coreFaces 内置会话面兜底；两处缺席=显式缺席形态）；
 *   修订确认（写入草稿）→ 回审批卡：diff 更新为新稿 vs 基线，再走 批准（=Apply）/驳回；
 *   复议留痕：LLM 指令原文写进草稿 summary（GET /v1/drafts 回读 → 审批卡「上次修改」+
 *   批准确认框/落地回执形态；批准=console:approve 落 apply_log，来源可审计）。
 * 写通路唯一：只走既有 POST /v1/drafts（console:revise 稿）——零旁路；apply 仍由审批卡
 * 批准动作消费（本屏不直接 Apply——批准=两步 dry-run→确认，形态不变）。
 * 页面结构零依赖宿主 CSS——面板用内联 style 自洽渲染。 */

import { esc, trunc } from '../core/format.js';
import { chipGo, screenHead } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { chatFaces } from '../core/core-faces.js';
import { toast } from './modal.js';
import { pendingItems, draftPathWordFormBad } from './approvals-model.js';
import { sessionReadonly, readonlyGateHtml } from './approvals.js';

/** LLM 修改指令 → 修订稿提示词（纯函数，node 直测）：复用 #289 docFix 形态——
 * 意图 + 对象锚 + 正文基线，只要求回全文。 */
export function revisePromptOf(intent, ref) {
  const r = ref && typeof ref === 'object' ? ref : {};
  const anchor = [r.kind, r.scope || 'global', r.name].filter(Boolean).join('/');
  return '你是文档修订助手。对象=' + anchor + '。修改意图=' + String(intent || '') +
    '\n请只输出修订后的全文（不要解释、不要 diff、不要代码围栏包裹）。\n当前正文基线：\n' +
    String(r.base || '');
}

/** 工作副本草稿词（纯函数，node 直测）：#357 复议留痕——指令原文进 summary（截断 180），
 * fieldManager 固定 console:revise（审批卡「上次修改」/批准回执同源形态）。 */
export function reviseSummaryOf(intent) {
  return '复议修改指令：' + trunc(String(intent || ''), 180);
}
export const REVISE_FIELD_MANAGER = 'console:revise';

/** 复议项定位（item.key 原文比对——router 整段解码回原文；纯 run 号不猜）。 */
export function findReviseItem(ctx, id) {
  const key = String(id || '');
  if (!key) return null;
  return pendingItems(ctx).find((it) => it && it.kind === 'draft' && String(it.key) === key) || null;
}

/** 复议屏渲染。#160 同款取项口径：pendingItems 命中即画；未命中=诚实空态（待批项已处理）。 */
export function render(el, ctx) {
  const id = String((ctx && ctx.params && ctx.params.id) || '');
  const it = findReviseItem(ctx, id);
  el.innerHTML = '<div class="view-inner workspace-page approval-revise">' +
    screenHead(tr('复议'), it ? apSubjectOf(it) : tr('深链定位'),
      chipGo(tr('回审批详情'), 'approval/' + encodeURIComponent(id), 'mute', true) + ' ' +
      chipGo(tr('回人机协同'), 'approvals', 'mute', true)) +
    (it ? revisePaneHtml(it) : '<div class="empty"><div class="small faint">' +
      esc(tr('待批项不在册（可能已批准/驳回或已修改重提）——回审批清单看最新清单。')) + '</div></div>') +
    '</div>';
  el.querySelectorAll('[data-go]').forEach((x) => x.addEventListener('click', () => ctx.go(x.dataset.go)));
  if (!it) return;
  bindRevisePane(ctx, it, el);
}

function apSubjectOf(it) {
  const d = (it && it.draft) || {};
  return String(d.kind || '') + '/' + String(d.scope || 'global') + '/' + String(d.name || '');
}

/** 复议面板 HTML（可测形态）：左=文档全文 textarea + diff 计数；右=LLM 指令窗 + 留痕说明。 */
export function revisePaneHtml(it) {
  const d = (it && it.draft) || {};
  const ro = sessionReadonly();
  return '<div class="revise-grid kx-display-flex kx-gap-12px kx-align-items-flex-start kx-flex-wrap-wrap">' +
    '<div class="revise-doc kx-flex-1-1-380px kx-min-width-320px">' +
      '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('提案目标文档')) + '</span>' +
      '<span class="h-right"><span class="small faint mono">' + esc(apSubjectOf(it)) + '</span></span></div>' +
      '<div class="card-b">' +
      '<div class="small faint">' + esc(tr('全文可编辑——修改后「写入草稿」，回审批卡 diff 更新为新稿 vs 基线，再批准（=Apply）/驳回。')) + '</div>' +
      '<textarea class="inp mono w-100 mt-2" data-revise-doc rows="16"  readonly placeholder="' +
      esc(tr('文档全文现读中…')) + '"></textarea>' +
      '<div class="small faint mt-1" data-revise-diffstat >' + esc(tr('基线现读中…')) + '</div>' +
      '</div></div>' +
    '</div>' +
    '<div class="revise-chat kx-flex-1-1-340px kx-min-width-300px">' +
      '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('LLM 修改指令')) + '</span>' +
      '<span class="h-right"><span class="chip mute tiny">' + esc(tr('docFix 通道')) + '</span></span></div>' +
      '<div class="card-b">' +
      (ro ? readonlyGateHtml() :
      '<div class="small faint">' + esc(tr('用自然语言下修改指令（如「把这条规则改成 X」「证据段加上 Y」），LLM 出修订稿——确认后写入草稿。')) + '</div>' +
      '<textarea class="inp w-100 mt-2" data-revise-intent rows="3"  placeholder="' +
      esc(tr('修改指令，如：把这条规则改成 X；证据段加上 Y…')) + '"></textarea>' +
      '<div class="d-flex gap-2 mt-2 flex-wrap">' +
      '<button class="btn btn-secondary" data-revise-ask>' + esc(tr('请求 LLM 修订稿')) + '</button>' +
      '<button class="btn btn-secondary sm" data-revise-accept hidden>' + esc(tr('确认修订——写入草稿')) + '</button>' +
      '</div>' +
      '<div class="mt-25" data-revise-out ><div class="small faint">' +
      esc(tr('修订建议现读于此——写入草稿后回审批卡走批准（=Apply）。')) + '</div></div>' +
      '<div class="small faint kx-margin-top-10px kx-border-top-1px-dashed-var-border kx-padding-top-6px">' +
      esc(tr('留痕：写入草稿时，修改指令原文随稿进 summary（审批卡「上次修改」可读；批准=console:approve 落 apply_log）。')) + '</div>') +
      '</div></div>' +
    '</div>' +
  '</div>';
}

/** 复议面板接线（注水 + 事件）：文档全文/基线现读 → LLM 修订 → 确认写稿 → 回审批卡。 */
export function bindRevisePane(ctx, it, root = document) {
  const d = (it && it.draft) || {};
  const scope = String(d.scope || 'global');
  const docTa = root.querySelector('[data-revise-doc]');
  const statEl = root.querySelector('[data-revise-diffstat]');
  const intentTa = root.querySelector('[data-revise-intent]');
  const askBtn = root.querySelector('[data-revise-ask]');
  const acceptBtn = root.querySelector('[data-revise-accept]');
  const out = root.querySelector('[data-revise-out]');
  if (!docTa || !statEl || !intentTa || !askBtn || !acceptBtn || !out) return;

  let base = '';       // 面（已保存值）——diff 基线
  let draftExists = false;
  const loadDoc = async () => {
    const [draftR, faceR] = await Promise.all([
      ctx.api.draft(d.kind, d.name, scope),
      d.kind === 'DesignDoc' ? (draftPathWordFormBad(d) ? null : ctx.api.designDoc(scope, d.name))
        : ctx.api.object(d.kind, scope, d.name),
    ]);
    if (draftR && draftR.ok && draftR.data && typeof draftR.data.content === 'string') {
      docTa.value = draftR.data.content;
      docTa.readOnly = false;
      draftExists = true;
    } else if (faceR && faceR.ok && faceR.data && faceR.data.content != null) {
      docTa.value = String(faceR.data.content); // 无草稿=对象现值起步（批准即创建语义对称）
      docTa.readOnly = false;
    } else {
      docTa.value = '';
      docTa.readOnly = true;
      statEl.textContent = tr('目标文档暂不可读（') + String((draftR && (draftR.error || draftR.status)) || (faceR && (faceR.error || faceR.status)) || tr('网络')) + tr('）——重进即恢复。');
      return;
    }
    if (d.kind === 'DesignDoc' && (!faceR?.ok || typeof faceR.data?.content !== 'string')) {
      statEl.textContent = draftPathWordFormBad(d) ? tr('路径格式不正确') : tr('原文暂不可读，无法核对差异');
      return;
    }
    base = faceR && faceR.ok && faceR.data && faceR.data.content != null ? String(faceR.data.content) : '';
    const add = docTa.value.split('\n').filter((l) => !base.split('\n').includes(l)).length;
    const del = base.split('\n').filter((l) => !docTa.value.split('\n').includes(l)).length;
    statEl.textContent = (draftExists ? tr('编辑草稿现读') : tr('对象现值起步')) + tr(' · vs 基线 +') + add + '/-' + del +
      (faceR?.ok ? '' : tr('（对象尚未保存——批准即创建）'));
  };
  loadDoc();

  const faces = chatFaces();
  const canAi = !!(faces && typeof faces.docFix === 'function');
  if (!canAi) {
    askBtn.disabled = true;
    askBtn.title = tr('LLM 通道未注入（宿主 __CC.chatFaces.docFix 与 core 内置会话面均缺席）——可在左侧手编后写入草稿。');
    out.innerHTML = '<div class="small faint">' + esc(tr('LLM 通道未注入——指令窗不可用；左侧文档全文仍可手编（写入草稿后照走批准）。')) + '</div>';
  }

  askBtn.addEventListener('click', async () => {
    const intent = intentTa.value.trim();
    if (!intent) return;
    askBtn.disabled = true;
    out.innerHTML = '<div class="small faint">' + esc(tr('LLM 修订中…')) + '</div>';
    try {
      const sug = await faces.docFix(revisePromptOf(intent, { kind: d.kind, scope, name: d.name, base: docTa.value }),
        { kind: d.kind, scope, name: d.name, base: docTa.value });
      const text = String(sug == null ? '' : sug);
      if (!text.trim()) throw new Error(tr('空建议'));
      docTa.value = text; // 修订稿进左侧全文——人可再手编微调
      acceptBtn.hidden = false;
      out.innerHTML = '<div class="small faint">' + esc(tr('LLM 修订已到（') + text.length + tr('B）——已放入左侧全文；确认后写入草稿，回审批卡 diff 更新。')) + '</div>';
    } catch (e) {
      out.innerHTML = '<div class="small faint">' + esc(tr('LLM 修订失败（')) + esc(String((e && e.message) || e)) + '）</div>';
    } finally {
      askBtn.disabled = false;
    }
  });

  // 确认修订 → 写入草稿（POST /v1/drafts，fieldManager=console:revise，summary=指令原文留痕）。
  acceptBtn.addEventListener('click', async () => {
    acceptBtn.disabled = true;
    const summary = reviseSummaryOf(intentTa.value || tr('（手编——无指令原文）'));
    const r = await ctx.api.saveDraft({
      kind: d.kind, scope, name: d.name, content: docTa.value,
      fieldManager: REVISE_FIELD_MANAGER, summary,
      ...(d.kind === 'DesignDoc' && d.reasonRef ? {reasonRef: d.reasonRef} : {}),
      baseResourceVersion: Number(d.baseResourceVersion) || 0,
      anchor: String(d.anchor || ''),
    });
    acceptBtn.disabled = false;
    if (!r || !r.ok) {
      toast(esc(tr('草稿写入失败（') + String((r && (r.error || r.status)) || tr('网络')) + tr('）——未写入，工作副本保留。')), 'error');
      return;
    }
    toast(esc(tr('修订已写入草稿——回审批卡：diff 更新（最新草稿 vs 基线），再走 批准（=Apply）/驳回。')), 'ok');    ctx.go('approvals'); // 回审批卡——diff 现读即新稿
  });
}
