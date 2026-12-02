/* approval-detail.js —— #160 审批详情页（#/approval/<id>）：
 * 待批项（草稿/挂起 run/提案/审批事件）整页展开——判据/diff/判决文档/批准驳回动作
 * 与审批中心卡片同源（复用 approvals.itemHtml + bindApprovalActions + hydrateApprovalDetail），
 * 只有版面不同：整页一份、无双栏、深链可复制。run 类条目仍从总览去运行详情（#/wf/:name/r/:n），
 * 本页供其它待批项直达，同时兼容 run id 的深链直达（卡片内批闸照旧可用）。
 * 零自建状态：清单仍读 approvals.pendingItems 单点；失效项给诚实空态，不冒充在册。 */

import { esc } from '../core/format.js';
import { chip, chipGo, emptyBox, screenHead } from '../render/chips.js';
import { copyLinkBtn } from '../core/trace.js';
import { t as tr } from '../core/i18n.js';
import { pendingItems } from './approvals-model.js';
import {
  itemHtml, bindApprovalActions, hydrateApprovalDetail,
  approvalDetailRouteOf, apHumanTitleOf, apKindLabelOf, apInternalIdOf, apAgeOf,
} from './approvals.js';

/** 待批项定位（id=item.key 整段编码，router 解码后原样比对——不猜近似项）。 */
export function findApprovalItem(ctx, id) {
  const key = String(id || '');
  if (!key) return null;
  return pendingItems(ctx).find((it) => String(it.key) === key) || null;
}

export function render(el, ctx) {
  const id = String((ctx && ctx.params && ctx.params.id) || '');
  const it = findApprovalItem(ctx, id);
  if (!it) {
    el.innerHTML = '<div class="view-inner approval-detail">' +
      screenHead(tr('审批详情'), tr('深链定位')) +
      emptyBox(tr('待批项不在册（可能已处理或尚未提交）'),
        tr('地址：') + '#/approval/' + esc(id),
        chipGo(tr('回 Agent 辅助'), 'approvals', 'acc', true) + ' ' + chipGo(tr('回总览'), 'welcome', 'mute', true)) +
      '</div>';
    el.querySelectorAll('[data-go]').forEach((x) => x.addEventListener('click', () => ctx.go(x.dataset.go)));
    return;
  }
  const route = approvalDetailRouteOf(it);
  const age = apAgeOf(it);
  el.innerHTML = '<div class="view-inner approval-detail">' +
    screenHead(tr('审批详情'), apHumanTitleOf(it),
      chipGo(tr('回 Agent 辅助'), 'approvals', 'mute', true) + ' ' + chipGo(tr('回总览'), 'welcome', 'mute', true)) +
    '<div class="card"><div class="card-h"><span class="h-title">' + esc(apKindLabelOf(it)) + '</span>' +
    // #221 用户令「复制 icon 放组件右上角，不要写什么复制详情链接」：详情页头卡与审批卡同形。
    '<span class="h-right">' + copyLinkBtn(route, '') + '</span></div><div class="card-b">' +
    '<div style="display:flex;gap:6px;flex-wrap:wrap">' +
    chip(apKindLabelOf(it), 'mute') + (age ? chip(age, 'mute') : '') +
    '</div>' +
    '<div class="small faint mono" style="margin-top:8px">' + esc(apInternalIdOf(it)) + '</div>' +
    '<div class="small faint" style="margin-top:4px">' + esc(tr('深链：')) + esc('#/' + route) + '</div>' +
    '<div class="small faint" data-ap-detail-note style="margin-top:6px"></div>' +
    '</div></div>' +
    itemHtml(ctx, it, 0, false, true) +
    '</div>';
  bindApprovalActions(ctx, el);
  // 判据注水：草稿 diff/判决文档、run 判决文档与审批中心同一实现；死稿/探针稿只出注记，
  // 不把双栏清单误画进详情屏（apRerender 在 route='approval' 下改走回审批中心）。
  hydrateApprovalDetail(ctx, it, el, () => {
    const note = el.querySelector('[data-ap-detail-note]');
    if (note) note.textContent = tr('待批项已失效（草稿不存在或来源核验未过）——返回 Agent 辅助查看最新清单。');
  });
}
