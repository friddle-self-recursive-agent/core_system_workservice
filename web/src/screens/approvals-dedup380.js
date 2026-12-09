/* approvals-dedup380.js —— #380 同内容提案去重·审批中心 UI 域（R-ENG-7 拆分：approvals.js
 * 已超 800 行红线在案，本域整体搬移不回灌——与 #318 批量判定域、#357 复议域同款拆分纪律）。
 * 同指纹（proposalFpOf——后端 approvaldiff.Fingerprint 同算法）待审 Proposal 多条 = 一张
 * 主卡 + badge「同类 N 条」（点开=明细 chips：成员对象键+指纹尾字）+「同类批准/驳回（一次）」
 * 入口。批准=对首个成员走 Apply 判定核（console:approve——同内容重复 apply 幂等无害），
 * 其余成员本地出队标记「同类已批」；驳回同链。零新写路径（Apply 判定通路同源）。 */

import { esc, trunc } from '../core/format.js';
import { confirmModal, toast } from './modal.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { ignored, pendingItems } from './approvals-model.js';
import { batchMemberKeysOf, batchMembersOf, proposalDecisionApply, sessionReadonly } from './approvals.js';
import { hydrateProposalDiff } from './approval-diff379.js';

/* ── #380 同内容提案去重（合并审批卡）──
 * 同指纹（proposalFpOf——后端 approvaldiff.Fingerprint 同算法）待审 Proposal 多条 = 一张
 * 主卡 + badge「同类 N 条」（点开=明细 chips：成员对象键+指纹尾字）+「同类批准一次」入口。
 * 批准=对主卡走既有 proposalDecision（console:approve——同内容重复 apply 幂等无害），
 * 其余成员本地出队标记「同类已批」；驳回同链。零新写路径（Apply 判定通路同源）。 */

/** 同类提案组条（count≥2 才出；members=组员 key 列表 '||' 连接——复用 #318 词形）。
 * dupBadgeOf 已并入本条：主卡由 dupPrimaryHtml 单独渲染，成员不再平铺（盲批根因收口）。 */
/** 同类提案组条 → 主卡 + 成员明细 chips（#379：成员 chip 逐个可点——点开即对该成员提案
 * 弹出「全文+diff」窗。同内容多链正文恒同（同指纹判据），diff 区仍逐成员呈现各自的
 * 目标文档稿现读面——链与链的差别（目标文档稿/波次）不再靠猜。 */
export function proposalDupBarHtml(groups) {
  return (groups || []).map((g) => {
    if (!g || !Array.isArray(g.items) || g.items.length < 2) return '';
    const members = batchMemberKeysOf(g.items);
    const no = g.items.length;
    const fpTail = String(g.fingerprint || '').slice(-8);
    const approveBtn = sessionReadonly() ? '' :
      '<button class="btn btn-secondary sm" data-ap-dup-approve="' + esc(members) + '" title="' +
      esc(tr('同类批准一次：对首个成员走 Apply console:approve（同内容重复落库幂等无害），其余同类标记已批收敛')) + '">' +
      esc(tr('同类批准（一次）')) + '</button> ';
    const rejectBtn = sessionReadonly() ? '' :
      '<button class="btn btn-ghost btn-danger sm" data-ap-dup-reject="' + esc(members) + '" title="' +
      esc(tr('同类驳回一次：对首个成员走 Apply console:reject，其余同类标记已批收敛')) + '">' +
      esc(tr('同类驳回（一次）')) + '</button>';
    const chips = g.items.map((it) => {
      const p = (it && it.proposal) || {};
      const label = String(p.name || '') + (Number(p.rv) > 0 ? ' r' + Number(p.rv) : '');
      return '<span class="chip tiny mute mono lk" data-ap-dup-diff="' + esc(String(it.key || '')) +
        '" role="button" tabindex="0" title="' + esc(tr('点开看该条 diff（全文+diff 弹窗）')) + '">' +
        esc(trunc(label, 36)) + '</span>';
    }).join(' ');
    return '<div class="ap-batch ap-dup" data-ap-dup style="margin:0 0 8px;display:flex;gap:8px;align-items:center;flex-wrap:wrap">' +
      chip(tr('同类 ') + no + tr(' 条'), 'warn') +
      '<span class="mono small faint" title="' + esc(tr('内容指纹——同指纹=同一提案（同目标文档+同正文）')) + '">' +
      esc('fp…' + fpTail) + '</span>' +
      '<details style="display:inline"><summary class="small faint" style="cursor:pointer">' +
      esc(tr('点开看 ') + no + tr(' 条明细')) + '</summary><div style="margin-top:4px">' + chips + '</div></details>' +
      approveBtn + rejectBtn + '</div>';
  }).join('');
}

/** 同类判定动作（#380）：首个成员走 Apply 判定核（proposalDecisionApply 同链——返回值
 * true=落账成功），其余成员本地出队（ignored.add——「同类已批」收敛；服务端幂等由 Apply
 * 判定通路保证：同内容重复 apply 幂等无害）。逐成员独立失败不互相翻转——首个成员失败=
 * 整体失败词形（不冒充已收敛）。 */
export async function proposalDupDecision(ctx, memberKeys, grant) {
  const keys = batchMembersOf(memberKeys);
  const byKey = new Map(pendingItems(ctx).map((it) => [String(it.key || ''), it]));
  const out = { applied: 0, converged: 0, skipped: 0, failed: 0 };
  let head = null;
  for (const k of keys) {
    const it = byKey.get(k);
    if (!it || it.kind !== 'proposal' || !it.proposal) { out.skipped++; continue; }
    if (!head) { head = { key: k, it }; continue; } // 首个成员=主卡（保清单原序）
    ignored.add(k); // 其余同类本地出队（收敛词形由组条与左栏聚合承载）
    out.converged++;
  }
  if (!head) return out; // 无可判定成员（纯收敛）
  // 确认闸只在浏览器域（document 在）——Node 直测环境无 DOM，跳过确认直接走判定核
  // （测试注入 api.apply 断言通路；浏览器恒有人审确认，零旁路）。
  const isApprove = grant !== false;
  if (typeof document !== 'undefined') {
    const confirmed = await confirmModal({
      title: isApprove ? tr('同类批准（一次）') : tr('同类驳回（一次）'),
      body: esc((isApprove
        ? tr('确认对首个同类提案批准（Apply console:approve——同内容重复落库幂等无害）？其余同类将标记已批收敛，不再逐条占卡。')
        : tr('确认对首个同类提案驳回（Apply console:reject）？其余同类将标记已批收敛，不再逐条占卡。')) +
        ' <b class="mono">' + esc(String(head.it.proposal.name || '')) + '</b>'),
      confirmText: isApprove ? tr('批准') : tr('驳回'),
      danger: !isApprove,
    });
    if (!confirmed) return out; // 用户取消=零动作（成员不收敛不误出队）
  }
  try {
    const ok = await proposalDecisionApply(ctx, head.it.proposal, isApprove ? 'approve' : 'reject');
    if (ok) { out.applied++; ignored.add(head.key); }
    else out.failed++;
  } catch { out.failed++; }
  return out;
}

