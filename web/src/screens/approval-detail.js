/* approval-detail.js —— #160 审批详情页（#/approval/<id>）：
 * 待批项（草稿/挂起 run/提案/审批事件）整页展开——判据/diff/判决文档/批准驳回动作
 * 与审批中心卡片同源（复用 approvals.itemHtml + bindApprovalActions + hydrateApprovalDetail），
 * 只有版面不同：整页一份、无双栏、深链可复制。run 类条目仍从总览去运行详情（#/wf/:name/r/:n），
 * 本页供其它待批项直达，同时兼容 run id 的深链直达（卡片内批闸照旧可用）。
 * 零自建状态：清单仍读 approvals.pendingItems 单点；失效项给诚实空态，不冒充在册。 */

import { esc, relAge } from '../core/format.js';
import { chip, chipGo, kv, emptyBox, screenHead } from '../render/chips.js';
import { copyLinkBtn } from '../core/trace.js';
import { t as tr } from '../core/i18n.js';
import { pendingItems } from './approvals-model.js';
import {
  itemHtml, bindApprovalActions, hydrateApprovalDetail, hydrateProposalDetails,
  approvalDetailRouteOf, apHumanTitleOf, apKindLabelOf, apInternalIdOf, apAgeOf,
} from './approvals.js';

/** 待批项定位（id=item.key 整段编码，router 解码后原样比对——不猜近似项）。 */
export function findApprovalItem(ctx, id) {
  const key = String(id || '');
  if (!key) return null;
  return pendingItems(ctx).find((it) => String(it.key) === key) || null;
}

/* 收件箱兜底（2026-12-03 用户实证：点进 #/approvals/:id 只剩空态，看不出在审什么）。
 * pendingItems 的 key 口径与收件箱行不一定同形，命中不了就**别直接判空**——
 * 用 GET /v1/inbox 按 link/eventId 反查同一条待批项，把「审什么/对话什么/怎么决定」三块照出来。 */
export async function inboxItemFor(ctx, id) {
  const api = ctx && ctx.api;
  if (!api || typeof api.request !== 'function' || !id) return null;
  try {
    const r = await api.request('v1/inbox');
    if (!r || !r.ok) return null;
    const items = (r.data && (r.data.items || (r.data.inbox && r.data.inbox.items))) || [];
    // 2026-12-04 实证 404：#approval/proposal%7Cglobal%7Copt-15-... 命中不了——
    // 载体里的 link 是**已编码**的（%7C），而路由解出来的是原文（|），直接比字符串必然不等。
    const want = String(id);
    let wantDec = want;
    try { wantDec = decodeURIComponent(want); } catch { /* 原样 */ }
    const norm = (v) => { let t = String(v || ''); try { t = decodeURIComponent(t); } catch { /* 原样 */ } return t; };
    const hit = items.find((x) => {
      const keys = [x.id, x.eventId, x.key, x.anchor].map(norm).filter(Boolean);
      if (keys.includes(want) || keys.includes(wantDec)) return true;
      const link = norm(x.link);
      if (!link) return false;
      return link === want || link === wantDec ||
        link.endsWith('/' + want) || link.endsWith('/' + wantDec) ||
        link.endsWith('#' + want) || link.endsWith('#' + wantDec);
    });
    return hit || null;
  } catch { return null; }
}

/** 收件箱行 → 详情三块（审什么 / 对话什么 / 怎么决定）。纯投影，零编造：缺字段就说缺。 */
export function inboxDetailHtml(it) {
  const x = it && typeof it === 'object' ? it : {};
  const cls = String(x.class || '');
  const kind = String(x.kind || '');
  const name = String(x.name || '');
  const scope = String(x.scope || 'global');
  const digest = String(x.digest || '');
  const at = String(x.at || '');
  const risk = /风险=(\w+)/.exec(digest);
  const riskWord = risk ? risk[1] : '';
  const reviewWhat = [
    '<div class="mini-row"><span class="mr-main"><span class="mr-sub small">' +
      '<span class="faint">待批对象</span> <span class="mono">' + esc(kind + '/' + scope + '/' + name) + '</span></span>' +
      (digest ? '<div class="mr-sub small">' + esc(digest) + '</div>' : '') +
      (at ? '<div class="mr-sub small faint">' + esc(tr('求批时间 ') + at) + '</div>' : '') +
      '</span></div>',
    kind === 'Workflow'
      ? '<div class="small faint">' + esc(tr('这是工作流在审批闸挂起等批复：批准=继续往下跑，驳回=本次 run 终态（可重新发起）。')) + '</div>'
      : '<div class="small faint">' + esc(tr('这是对象变更在等人批：批准=落地生效，驳回=不生效（可改完再提）。')) + '</div>',
  ].join('');
  const talkWhat = [
    '<div class="small">' + esc(tr('把「为什么这么改 / 风险在哪」说清楚再批——对话入口：')) + '</div>',
    '<div style="display:flex;gap:6px;flex-wrap:wrap;margin-top:6px">' +
      chipGo(tr('去 Agent 辅助看清单'), 'approvals', 'mute', true) +
      (kind === 'Workflow' && name ? ' ' + chipGo(tr('看这个 workflow'), 'wf/' + encodeURIComponent(name), 'mute', true) : '') +
      (kind && name ? ' ' + chipGo(tr('看对象工作台'), 'obj/' + encodeURIComponent(kind) + '/' + encodeURIComponent(scope) + '/' + encodeURIComponent(name), 'mute', true) : '') +
      '</div>',
  ].join('');
  const decide = [
    riskWord
      ? '<div class="small">' + esc(tr('风险等级：') + riskWord + (riskWord === 'low' ? tr('（低风险：符合 autoCriteria 时可自批）') : tr('（需人判断，别只看摘要批）'))) + '</div>'
      : '',
    '<div class="small faint" style="margin-top:4px">' +
      esc(tr('判据从哪来：workflow 的 spec.approval.autoCriteria + 本次 digest。摘要缺席时先补计划，别盲批——「计划摘要缺席」本身就是不该批的信号。')) +
      '</div>',
  ].join('');
  return '<div class="card"><div class="card-b">' +
    '<div class="small faint">' + esc(cls) + '</div>' +
    '<div style="margin-top:8px"><b>' + esc(tr('① 审核什么')) + '</b></div>' + reviewWhat +
    '<div style="margin-top:10px"><b>' + esc(tr('② 需要对话什么')) + '</b></div>' + talkWhat +
    '<div style="margin-top:10px"><b>' + esc(tr('③ 怎么决定')) + '</b></div>' + decide +
    '</div></div>';
}

/** 已收口 run 的兜底详情：审批已不在待批清单时，至少给出「这条审批对应的 run 现在怎样」
 * （2026-12-04 用户令：事件详情要能跳到审批详情，落点不能是一片空白）。纯函数。 */
export function runFallbackHtml(run, id) {
  const r = run && typeof run === 'object' ? run : {};
  const n = String(r.run != null ? r.run : id);
  const wf = String(r.workflow || '');
  const phase = String(r.phase || tr('相位未投影'));
  const status = String(r.status || '');
  const cls = /fail/i.test(status) ? 'esc' : /susp/i.test(status) ? 'warn' : /run|trigger/i.test(status) ? 'acc' : 'mute';
  const route = wf ? 'wf/' + encodeURIComponent(wf) + '/r/' + encodeURIComponent(n) : 'workflows';
  const rows = [
    [tr('工作流'), wf ? chipGo(wf, 'wf/' + encodeURIComponent(wf), 'mute', true, tr('打开工作流')) : chip(tr('未声明'), 'mute')],
    [tr('相位'), esc(phase)],
    [tr('状态'), chip(status || tr('未知'), cls)],
    [tr('涉及'), esc(String(r.involved || '—'))],
    [tr('开始'), esc(relAge(r.startedAt) || '—')],
  ];
  return '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('审批 run #') + n) + '</span>' +
    '<span class="h-right">' + chipGo(tr('去运行详情'), route, 'acc', true, tr('打开该 run 的节点与轨迹')) + '</span></div>' +
    '<div class="card-b"><div class="small faint">' +
    esc(tr('该审批已不在待批清单——可能已批准/驳回，或 run 已终态；下面是这条 run 的现势。')) +
    '</div>' + kv(rows) + '</div></div>';
}

/** 按 run 号回读持久投影（只拉 id 附近的 3 条，不整表拉 1.1 万条）。 */
async function runById(ctx, id) {
  if (!/^\d+$/.test(String(id || ''))) return null;
  const n = Number(id);
  try {
    const r = await ctx.api.request('v1/workflows/runs?source=store&since=' + Math.max(0, n - 1) + '&limit=3');
    if (!r || !r.ok) return null;
    const rows = Array.isArray(r.data && r.data.runs) ? r.data.runs : [];
    return rows.find((x) => String(x && x.run) === String(id)) || null;
  } catch { return null; }
}

export function render(el, ctx) {
  const id = String((ctx && ctx.params && ctx.params.id) || '');
  const it = findApprovalItem(ctx, id);
  if (!it) {
    // 兜底：pendingItems 命中不了就去收件箱反查同一行（别把「口径不同」显示成「不在册」）。
    // 无 api（离线/单测）时保持**同步**诚实空态，不引入异步时序（#160 ④ 判据）。
    if (!(ctx && ctx.api && typeof ctx.api.request === 'function')) {
      el.innerHTML = '<div class="view-inner approval-detail">' +
        screenHead(tr('审批详情'), tr('深链定位')) +
        emptyBox(tr('待批项不在册（可能已处理或尚未提交）'),
          tr('地址：') + '#/approval/' + esc(id),
          chipGo(tr('回 Agent 辅助'), 'approvals', 'acc', true) + ' ' + chipGo(tr('回总览'), 'welcome', 'mute', true)) +
        '</div>';
      el.querySelectorAll('[data-go]').forEach((x) => x.addEventListener('click', () => ctx.go(x.dataset.go)));
      return;
    }
    el.innerHTML = '<div class="view-inner approval-detail">' +
      screenHead(tr('审批详情'), tr('深链定位')) +
      '<div class="small faint" data-ap-inbox-loading>' + esc(tr('现读收件箱…')) + '</div></div>';
    inboxItemFor(ctx, id).then(async (row) => {
      if (!el.isConnected) return;
      if (row) {
        el.innerHTML = '<div class="view-inner approval-detail">' +
          screenHead(tr('审批详情'), String(row.kind || '') + ' · ' + String(row.name || ''),
            chipGo(tr('回 Agent 辅助'), 'approvals', 'mute', true) + ' ' + chipGo(tr('回总览'), 'welcome', 'mute', true)) +
          inboxDetailHtml(row) + '</div>';
        el.querySelectorAll('[data-go]').forEach((x) => x.addEventListener('click', () => ctx.go(x.dataset.go)));
        return;
      }
      // 收件箱也没有=审批已收口：按 run 号回读持久投影，给出「这条审批现在怎样」，
      // 而不是把落点丢成一片空白（2026-12-04 用户令）。
      const run = await runById(ctx, id);
      if (!el.isConnected) return;
      el.innerHTML = '<div class="view-inner approval-detail">' +
        screenHead(tr('审批详情'), run ? (tr('run #') + String(id) + ' · ' + String(run.workflow || '')) : tr('深链定位'),
          chipGo(tr('回 Agent 辅助'), 'approvals', 'mute', true) + ' ' + chipGo(tr('回总览'), 'welcome', 'mute', true)) +
        (run ? runFallbackHtml(run, id)
             : emptyBox(tr('待批项不在册（可能已处理或尚未提交）'),
                 tr('地址：') + '#/approval/' + esc(id),
                 chipGo(tr('回 Agent 辅助'), 'approvals', 'acc', true) + ' ' + chipGo(tr('回总览'), 'welcome', 'mute', true))) +
        '</div>';
      el.querySelectorAll('[data-go]').forEach((x) => x.addEventListener('click', () => ctx.go(x.dataset.go)));
    }).catch(() => { if (el.isConnected) el.innerHTML = ''; });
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
  // 提案卡正文回填（2026-12-04 用户令 §三）：列表投影缺 summary/验收/影响面时现读 Proposal
  // 正文补全；回读完成后原地重绘本页（缓存去重，不重复打正文面）。
  if (it.kind === 'proposal' || it.kind === 'event') {
    // 事件行若带 Proposal 锚也走同一正文回填（approvals.js 内按锚过滤，非 Proposal 事件零动作）。
    hydrateProposalDetails(ctx, el, () => render(el, ctx));
  }
  // 判据注水：草稿 diff/判决文档、run 判决文档与审批中心同一实现；死稿/探针稿只出注记，
  // 不把双栏清单误画进详情屏（apRerender 在 route='approval' 下改走回审批中心）。
  hydrateApprovalDetail(ctx, it, el, () => {
    const note = el.querySelector('[data-ap-detail-note]');
    if (note) note.textContent = tr('待批项已失效（草稿不存在或来源核验未过）——返回 Agent 辅助查看最新清单。');
  });
}
