/* approval-diff379.js —— #379 审批项逐项 diff 域（R-ENG-7 拆分件：approvals.js 超 800 行
 * 红线在案，本域整体新落不回灌——与 #380 去重域 approvals-dedup380.js 同款拆分纪律）。
 *
 * 病灶（2026-12-08 用户实证）：同一份 rule_ctx.md 补全提案多波派发出多条链，四张审批卡
 * 一模一样且都不展示各自 diff——「看不出区别」=diff 面缺失（#380 只收了去重半边，
 * 逐项 diff 这半边由本件补齐）。
 *
 * 职责（三条，供 approvals.js / approvals-dedup380.js 消费）：
 *   ① proposalDiffHtml —— 提案卡内联 diff 区骨架（目标文档词形条 + 注水占位）；
 *      数据由 hydrateProposalDiff 原位回填（审批屏渲染域无 await）。
 *   ② hydrateProposalDiff —— 逐份关联草稿现读（GET 稿 working vs GET 面 base）→
 *      ±对照 diff 区；面缺席（纯新增）=「新增全文预览」而非空白；稿全缺席（快照行/
 *      稿已消费）=提案正文预览半边——任何一条路径都不给空白，也不假造 diff。
 *   ③ proposalFullDiffModal —— 卡内「点开全文+diff」弹窗（#371 htmlModal 同族：弹窗内
 *      diff 块 + Markdown 全文，不离开审批上下文；同键连点复用已开弹窗防串台）。
 *
 * 数据源锚：同目标多链共享同一目标文档稿——稿锚来自 proposal.draftObjs（#318 投影）
 * ∪ 草稿 anchor=本提案对象键（draft.AnchorKey 词形：显式 anchor 优先，空=对象键退化）
 * 反查 store.drafts；与草稿审批卡 hydrateDiff 同一对读法（零自建第二套口径）。
 * 写面零变更：本件只读（drafts/objects 两路 GET），批准/驳回仍走既有 Apply 判定通路。 */

import { esc, trunc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { diffLines, renderDiff, diffStats } from '../render/diff.js';
import { renderMarkdown } from '../render/md.js';
import { t as tr } from '../core/i18n.js';
import { htmlModal } from './modal.js';

/** 提案对象键（与 approvals.js itemHtml/判定链同词形——data-ap-pdiff/data-ap-prop 同域）。 */
export function proposalKeyOf(p) {
  const o = p && typeof p === 'object' ? p : {};
  return 'proposal|' + String(o.scope || 'global') + '|' + String(o.name || '');
}

/** 目标文档锚词形（chip 文案）：外链原样截断；对象键形 Kind/scope/name；缺席=「目标文档未声明」
 * （R-ENG-9 缺项不占位、也不编造词形）。 */
export function proposalTargetLabel(t) {
  if (!t) return tr('目标文档未声明');
  return String(t.target || '');
}

/** 提案对象（含 proposalDetailCache 注水面）→ landing 词形条（去重保序，可单测）。
 * 来源优先级：landing.ref（后端 proposalRow 投影）→ spec.landing.ref → 旧词 landingRef；
 * 对象键形 Kind/scope/name 才当锚（自由文/外链只出词形不出假深链）。 */
export function proposalTargetsOf(p) {
  const o = p && typeof p === 'object' ? p : {};
  const landing = (o.landing && typeof o.landing === 'object') ? o.landing : ((o.spec && o.spec.landing) || {});
  const refs = [landing.ref, o.landingRef].map((x) => String(x == null ? '' : x).trim()).filter(Boolean);
  const out = [];
  const seen = new Set();
  for (const raw of refs) {
    if (/^https?:\/\//i.test(raw)) {
      const t = { external: true, target: raw };
      if (!seen.has(t.target)) { seen.add(t.target); out.push(t); }
      continue;
    }
    if (!/^([A-Za-z][A-Za-z0-9]*)\/(.+)\/([^/\s]+)$/.test(raw)) continue; // 非对象键=不当锚
    if (!seen.has(raw)) { seen.add(raw); out.push({ external: false, target: raw }); }
  }
  return out;
}

/** 提案项 → 关联草稿键清单（{kind,scope,name}，去重保序，可单测）——同目标多链共享同一
 * 目标文档稿：来源=proposal.draftObjs（#318 供 run 卡的草稿投影）→ 草稿 anchor=本提案
 * 对象键（draft.AnchorKey 词形）反查 store.drafts。 */
export function proposalDraftTargetsOf(ctx, it) {
  const p = (it && it.proposal) || {};
  const selfKey = 'Proposal/' + String(p.scope || 'global') + '/' + String(p.name || '');
  const drafts = (ctx && ctx.store && typeof ctx.store.drafts === 'function') ? (ctx.store.drafts() || []) : [];
  const out = [];
  const seen = new Set();
  const push = (d) => {
    if (!d || !d.kind || !d.name) return;
    const t = { kind: String(d.kind), scope: String(d.scope || 'global'), name: String(d.name) };
    const k = t.kind + '/' + t.scope + '/' + t.name;
    if (seen.has(k)) return;
    seen.add(k); out.push(t);
  };
  (Array.isArray(p.draftObjs) ? p.draftObjs : []).forEach(push);
  for (const d of drafts) {
    if (String((d && d.anchor) || '') === selfKey) push(d);
  }
  return out;
}

/** diff 块头（目标词形 + 增删统计 chips / 新增全文预览 badge）。 */
function diffHeadHtml(t, stats, isNew) {
  return '<div style="display:flex;gap:6px;align-items:center;flex-wrap:wrap;margin-bottom:4px">' +
    '<span class="mono small">' + esc(trunc(proposalTargetLabel(t), 64)) + '</span>' +
    (isNew ? chip(tr('新增全文预览'), 'warn') :
      '<span class="chip ok tiny">+' + stats.add + '</span> <span class="chip esc tiny">-' + stats.del + '</span>') +
    '</div>';
}

/** 单目标 diff 块（面在=±对照；面缺席/404=新增全文预览；面读失败=诚实词形，不假造）。 */
function targetDiffHtml(t, working, base, faceOk, faceStatus) {
  if (!faceOk) {
    if (Number(faceStatus) === 404) {
      // 纯新增（对象尚未保存/未生效）：新增全文预览而非空白（#379 修法 3 明词）。
      return diffHeadHtml(t, { add: 0, del: 0 }, true) +
        '<div class="small faint" style="margin-bottom:4px">' + esc(tr('（对象尚未保存——批准即创建；下方为新增全文预览）')) + '</div>' +
        '<div class="ap-pdiff-new" style="max-height:220px;overflow:auto;border:1px solid var(--border);border-radius:6px;padding:6px;background:var(--bg)">' +
        renderMarkdown(working) + '</div>';
    }
    return diffHeadHtml(t, { add: 0, del: 0 }, false) +
      '<div class="small faint" style="margin-bottom:6px">' +
      esc(tr('面现值暂不可读——diff 留空不假造（重进即恢复）。')) + '</div>';
  }
  if (!String(base || '').trim()) {
    // 面在但空正文=等效纯新增：新增全文预览而非空白。
    return diffHeadHtml(t, { add: 0, del: 0 }, true) +
      '<div class="small faint" style="margin-bottom:4px">' + esc(tr('（对象尚未保存——批准即创建；下方为新增全文预览）')) + '</div>' +
      '<div class="ap-pdiff-new" style="max-height:220px;overflow:auto;border:1px solid var(--border);border-radius:6px;padding:6px;background:var(--bg)">' +
      renderMarkdown(working) + '</div>';
  }
  const lines = diffLines(base, working);
  return diffHeadHtml(t, diffStats(lines), false) + renderDiff(lines, 26);
}

/** 卡内联 diff 区骨架（同步出——注水前占位词形）。data-ap-pdiff 键=提案对象键。 */
export function proposalDiffHtml(it) {
  const p = (it && it.proposal) || {};
  const targets = proposalTargetsOf(p);
  const targetWord = targets.length
    ? targets.map((t) => chip(trunc(proposalTargetLabel(t), 64), 'mute')).join(' ')
    : chip(tr('目标文档未声明'), 'warn');
  return '<div class="ap-pdiff" data-ap-pdiff="' + esc(proposalKeyOf(p)) + '" style="margin-top:8px;border-top:1px dashed var(--border);padding-top:8px">' +
    '<div style="display:flex;gap:6px;align-items:center;flex-wrap:wrap">' +
    '<b class="small">' + esc(tr('改动内容（diff）')) + '</b>' + targetWord +
    '<span class="lk small" data-ap-pdiff-full="' + esc(proposalKeyOf(p)) + '" role="button" tabindex="0" title="' +
    esc(tr('点开全文+diff（弹窗）——不离开审批上下文')) + '">' + esc(tr('点开全文+diff')) + '</span>' +
    '</div>' +
    '<div class="small faint" style="margin-top:4px">' + esc(tr('diff 现读中…')) + '</div>' +
    '</div>';
}

/** 提案卡内联 diff 区注水（itemHtml 渲染域无 await——本函数异步回填）。
 * 对每份关联草稿：GET 稿（working）+ GET 面（base）→ ±对照/新增全文预览；
 * 稿全缺席（快照行/已消费稿）=「以提案正文为准」预览半边（正文≠空时），仍不空白。 */
export async function hydrateProposalDiff(ctx, it, root = document) {
  const p = (it && it.proposal) || {};
  const key = proposalKeyOf(p);
  const box = root && root.querySelector ? root.querySelector('[data-ap-pdiff="' + key + '"]') : null;
  if (!box) return;
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const drafts = proposalDraftTargetsOf(ctx, it);
  const parts = [];
  for (const d of drafts) {
    const anchor = { external: false, target: d.kind + '/' + d.scope + '/' + d.name };
    try {
      const [draftR, faceR] = await Promise.all([
        ctx.api.draft(d.kind, d.name, d.scope),
        ctx.api.object(d.kind, d.scope, d.name),
      ]);
      if ((typeof location !== 'undefined' ? location.hash : '') !== stamp) return; // 已切屏——不回写
      const working = draftR && draftR.ok && draftR.data && draftR.data.content != null ? String(draftR.data.content) : '';
      const faceOk = !!(faceR && faceR.ok && faceR.data && faceR.data.content != null);
      const base = faceOk ? String(faceR.data.content) : '';
      if (working.trim()) parts.push(targetDiffHtml(anchor, working, base, faceOk, faceR && faceR.status));
      else if (!faceOk) parts.push(diffHeadHtml(anchor, { add: 0, del: 0 }, false) +
        '<div class="small faint" style="margin-bottom:6px">' + esc(tr('草稿与面现值均暂不可读——diff 留空，不假造。')) + '</div>');
    } catch {
      parts.push(diffHeadHtml(anchor, { add: 0, del: 0 }, false) +
        '<div class="small faint" style="margin-bottom:6px">' + esc(tr('diff 现读失败——留空不假造（重试即恢复）。')) + '</div>');
    }
  }
  if (!parts.length) {
    const body = String(p.content || '').trim() || String(p.summary || '').trim();
    if (body) {
      parts.push('<div class="small faint" style="margin-bottom:4px">' +
        esc(tr('目标文档草稿暂不可读（清单行/已消费）——以下为提案正文预览：')) + '</div>' +
        '<div class="ap-pdiff-new" style="max-height:220px;overflow:auto;border:1px solid var(--border);border-radius:6px;padding:6px;background:var(--bg)">' +
        renderMarkdown(body) + '</div>');
    } else {
      parts.push('<div class="small faint">' + esc(tr('改动面暂不可读（草稿与正文均缺席）——批准前请先复议补草稿，别盲批。')) + '</div>');
    }
  }
  box.innerHTML = parts.map((x) => '<div style="margin-top:6px">' + x + '</div>').join('');
}

/** 全文+diff 弹窗（#371 htmlModal 同族——弹窗内 diff 块 + Markdown 全文）。
 * 同键连点复用已开弹窗（window.__ccPropDiffModalFor——#371 同款防串台）；弹窗已关不回写。 */
export function proposalFullDiffModal(ctx, it) {
  if (typeof document === 'undefined') return;
  const p = (it && it.proposal) || {};
  const key = proposalKeyOf(p);
  if (window.__ccPropDiffModalFor === key) return; // 同提案弹窗已开——不叠窗
  window.__ccPropDiffModalFor = key;
  const close = () => { if (window.__ccPropDiffModalFor === key) window.__ccPropDiffModalFor = ''; };
  const title = String(p.title || '').trim() || String(p.name || '');
  const pModal = htmlModal({ title: trunc(title, 40) || tr('提案'),
    html: '<div class="small faint" style="margin-bottom:8px">' + esc(tr('全文+diff 注水中…')) + '</div>',
    wide: true }).then(close);
  void pModal;
  (async () => {
    const drafts = proposalDraftTargetsOf(ctx, it);
    const blocks = [];
    for (const d of drafts) {
      const anchor = { external: false, target: d.kind + '/' + d.scope + '/' + d.name };
      try {
        const [draftR, faceR] = await Promise.all([
          ctx.api.draft(d.kind, d.name, d.scope),
          ctx.api.object(d.kind, d.scope, d.name),
        ]);
        const working = draftR && draftR.ok && draftR.data && draftR.data.content != null ? String(draftR.data.content) : '';
        const faceOk = !!(faceR && faceR.ok && faceR.data && faceR.data.content != null);
        const base = faceOk ? String(faceR.data.content) : '';
        if (working.trim()) blocks.push(targetDiffHtml(anchor, working, base, faceOk));
      } catch { /* 单稿失败不挡整窗——卡内联区已有失败词形 */ }
    }
    const body = String(p.content || '').trim();
    const inner = (blocks.length
      ? blocks.map((x) => '<div style="margin-bottom:10px">' + x + '</div>').join('')
      : '<div class="small faint" style="margin-bottom:8px">' + esc(tr('目标文档草稿暂不可读——以下为提案正文预览：')) + '</div>') +
      (body ? '<div class="ap-doc-body" style="max-height:40vh;overflow:auto;border:1px solid var(--border);border-radius:6px;padding:8px">' + renderMarkdown(body) + '</div>' : '');
    if (window.__ccPropDiffModalFor !== key) return; // 弹窗已关——不回写
    const box = document.querySelector('[data-cc-modal]:last-of-type .chat-modal-body');
    if (box) box.innerHTML = inner;
  })().catch(() => {});
}
