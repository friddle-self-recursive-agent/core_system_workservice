/* run-status.js —— #326 P0 状态一致 + P0 人工介入控制重构 + P1 节点横向时间线
 * （纯函数零 DOM——node --test 直测）：
 *   1. autoReleaseOf：grant-memory 等自动放行检测——run 仍 suspended 但闸史末行是
 *      「授权记忆放行」（grant-remembered，事件账不发）时，界面翻「已自动放行（谁/rv 一致）
 *      继续执行中」，不得残留 suspended 人工介入观感（run 28368 实证）。
 *   2. waitSummaryOf：「此刻发生了什么 + 你需不需要动手」一行说明（常规等待态用）。
 *   3. isRunStuck / runRescueActionsOf：急救刀（手动继续/重派 session）只在卡死/超时态展开。
 *   4. runNodeTimelineHtml：节点横向时间线（到达亮 / 未达灰 / 失败红 / 挂起黄），点击展开详情。
 */
import { esc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

/* ---------- 1. 自动放行检测（grant-memory / approval-timeout 等机器放行） ---------- */

/** 闸史末行的机器放行判定：grant-remembered（授权记忆）/ approval-timeout（超时放行）
 * 属于「自动放行」——人不点批准，run 也已续行。返回 null=无自动放行。
 * 排除审批闸（isApprovalGate 由调用方判——闸在等人时不算已放行）。 */
export function autoReleaseOf(run) {
  const r = run || {};
  const hist = Array.isArray(r.history) ? r.history.filter(Boolean) : [];
  for (let i = hist.length - 1; i >= 0; i--) {
    const h = hist[i];
    const on = String((h && h.on) || '');
    if (on === 'grant-remembered') {
      const actor = String((h && h.actor) || 'grant-memory');
      return {
        kind: 'grant-remembered',
        actor,
        at: String((h && h.at) || ''),
        note: String((h && h.note) || ''),
        headline: tr('已自动放行') + '（' + (actor.indexOf('grant-memory') >= 0
          ? tr('授权记忆——与首次批准的版本一致，记忆未失效')
          : actor) + tr('），流程继续执行中'),
        needAction: false,
      };
    }
    if (on === 'approval-timeout') {
      return {
        kind: 'approval-timeout',
        actor: String((h && h.actor) || 'system:timeout'),
        at: String((h && h.at) || ''),
        note: String((h && h.note) || ''),
        headline: tr('审批超时已自动放行，流程继续执行中'),
        needAction: false,
      };
    }
    // 闸史末行是人工判定（批准/驳回）或重挂等审批——不算自动放行，停扫。
    if (['ApprovalGranted', 'ApprovalRejected', 'ApprovalNeeded', 'self-approved'].includes(on)) return null;
  }
  return null;
}

/* ---------- 2. 等待态一行说明（此刻发生了什么 + 你需不需要动手） ---------- */

const WAIT_COPY = {
  approval: { text: '审批闸在这条流程上等你批准或驳回', needAction: true },
  service: { text: '等待 service 会话回执（自动重试已触发）', needAction: false },
  fanout: { text: '等待子链跑完回执（自动续行）', needAction: false },
  connectops: { text: '等待连接器操作回执（自动续行）', needAction: false },
  'inner-agent': { text: '等待内部 agent 回执（自动续行）', needAction: false },
  nodeExecute: { text: '等待节点执行回执（自动续行）', needAction: false },
  unknown: { text: '这条流程停住了，原因还没有标注', needAction: true },
};

/** 挂起细分归一（与 run-identity.suspendKindOf 同口径的本地轻拷贝——避免循环依赖）。 */
function kindOf(run) {
  const why = String((run && run.suspendWhy) || '').trim().toLowerCase();
  if (why === '' || why === 'approval' || why === 'self-approve' || why === 'awaitingapproval') return 'approval';
  if (why === 'service') return 'service';
  if (why === 'fanout') return 'fanout';
  if (why === 'connectops') return 'connectops';
  if (why === 'inner-agent' || why === 'inneragent') return 'inner-agent';
  if (why === 'nodeexecute' || why === 'node-execute') return 'nodeExecute';
  return 'unknown';
}

/** 等待态一行说明：{ text, needAction, html }。html 带 data-run-wait-summary 锚。 */
export function waitSummaryOf(run, tr0) {
  const t = tr0 || tr;
  const r = run || {};
  const k = kindOf(r);
  const copy = WAIT_COPY[k] || WAIT_COPY.unknown;
  const tail = copy.needAction ? t('——需要你动手') : t('——无需操作');
  const auto = autoReleaseOf(r);
  const text = auto ? auto.headline : t(copy.text) + tail;
  return {
    text,
    needAction: auto ? false : copy.needAction,
    autoReleased: !!auto,
    html: '<div class="small" data-run-wait-summary data-wait-need-action="' + (copy.needAction ? '1' : '0') + '">' +
      esc(text) + '</div>',
  };
}

/* ---------- 3. 急救分级：卡死/超时才展开手动继续/重派 ---------- */

/** 卡死/超时判定（后端投影为准，前端不造时长）：
 * ① suspendedFor 达 60m 及以上；② attentionReasons 有「悬挂」关注；③ 会话已死/已销毁。 */
export function isRunStuck(run) {
  const r = run || {};
  if (r.sessionDead === true || r.sessionState === 'disposed' || r.sessionState === 'dead') return true;
  const reasons = Array.isArray(r.attentionReasons) ? r.attentionReasons : [];
  if (reasons.some((x) => String(x).indexOf('悬挂') >= 0)) return true;
  const m = /(\d+(?:\.\d+)?)\s*(h|m|s)/.exec(String(r.suspendedFor || ''));
  if (m) {
    const v = Number(m[1]);
    if (m[2] === 'h') return v >= 1;
    if (m[2] === 'm') return v >= 60;
    return false;
  }
  return false;
}

/** 急救动作集：常规等待态=空集（折叠急救刀，只出等待说明行）；
 * 卡死/超时态=skip（+respawn，fanout 有子链除外）。 */
export function runRescueActionsOf(run) {
  const r = run || {};
  if (!r || String(r.status || '') !== 'suspended') return [];
  if (String(r.phase || '') === 'AwaitingApproval') return []; // 审批闸——批准/驳回通路承接
  const why = String(r.suspendWhy || '');
  if (!['service', 'inner-agent', 'connectops', 'nodeExecute', 'plan-session', 'fanout', 'escalate-pause'].includes(why)) return [];
  if (autoReleaseOf(r)) return []; // 已自动放行——不出急救刀（防重复触发）
  if (!isRunStuck(r)) return []; // 常规等待态：不亮急救刀
  const acts = ['skip'];
  if (why !== 'fanout' || !(Array.isArray(r.subRuns) && r.subRuns.length)) acts.push('respawn');
  return acts;
}

/* ---------- 4. 节点横向时间线（到达亮 / 未达灰 / 失败红 / 挂起黄） ---------- */

/** 节点时间线状态判定：suspended / failed / reached / unreached（纯函数）。 */
export function runNodeTimelineStateOf(run, node, visitedPhases) {
  const r = run || {};
  const cur = String(r.phase || '');
  const ph = String(node.phase || '');
  const visited = visitedPhases instanceof Set ? visitedPhases : new Set();
  const failed = Array.isArray(r.history) && r.history.some((h) => h &&
    (String(h.to || '') === ph) && /error|timeout|fatal|reject/i.test(String(h.on || '')));
  if (failed) return 'failed';
  if (ph === cur && String(r.status || '') === 'suspended') return 'suspended';
  if (ph === cur || visited.has(ph)) return 'reached';
  return 'unreached';
}

/** 横向时间线 HTML（点击节点=既有 data-rn-node 展开通路复用，本函数只画不绑）。 */
export function runNodeTimelineHtml(run, nodes, tr0) {
  const t = tr0 || tr;
  const list = Array.isArray(nodes) ? nodes : [];
  if (!list.length) return '';
  const visited = new Set((Array.isArray(run && run.history) ? run.history : [])
    .map((h) => String((h && h.to) || '')).filter(Boolean));
  const hist = Array.isArray(run && run.history) ? run.history.filter((h) => h && h.at) : [];
  const atOfPhase = new Map();
  for (const h of hist) {
    const to = String((h && h.to) || '');
    if (to && !atOfPhase.has(to)) atOfPhase.set(to, String(h.at || ''));
  }
  const STATE_CLS = { reached: 'ok', unreached: 'mute', failed: 'danger', suspended: 'warn' };
  const STATE_WORD = { reached: t('已到达'), unreached: t('未到达'), failed: t('失败'), suspended: t('挂起') };
  const items = list.map((n, i) => {
    const st = runNodeTimelineStateOf(run, n, visited);
    const at = atOfPhase.get(String(n.phase || '')) || '';
    return '<div class="rnt-node rnt-' + st + '" data-rnt-state="' + st + '" data-rn-node="' + esc(String(n.key || n.name || '')) + '"' +
      ' role="button" title="' + esc((n.title || n.name || '') + ' · ' + STATE_WORD[st] + (at ? ' · ' + at : '')) + '"' +
      ' style="display:flex;flex-direction:column;align-items:center;gap:3px;min-width:88px;cursor:pointer;flex:none">' +
      '<span class="rnt-dot" style="width:12px;height:12px;border-radius:50%;border:2px solid var(--rnt-' + STATE_CLS[st] + ',currentColor);background:' +
      (st === 'unreached' ? 'transparent' : 'var(--rnt-' + STATE_CLS[st] + ',currentColor)') + '"></span>' +
      '<span class="rnt-name mono" style="font-size:11px;max-width:110px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">' +
      esc(String(n.name || n.key || '')) + '</span>' +
      '<span class="rnt-word" style="font-size:10px">' + esc(STATE_WORD[st]) + (i === 0 ? '' : '') + '</span>' +
      '</div>';
  });
  const joiners = list.slice(1).map(() =>
    '<div class="rnt-link" aria-hidden="true" style="flex:none;align-self:center;width:18px;height:2px;background:var(--rnt-line,rgba(0,0,0,.2));margin:0 2px"></div>');
  const zipped = [];
  for (let i = 0; i < items.length; i++) {
    zipped.push(items[i]);
    if (joiners[i]) zipped.push(joiners[i]);
  }
  return '<div class="rnt" data-run-node-timeline style="display:flex;align-items:flex-start;overflow-x:auto;padding:8px 2px">' +
    zipped.join('') + '</div>';
}

/** 时间线+徽标打包（run 详情首屏节点行替代长表用）：timeline + 未达汇总一行。 */
export function runNodeOverviewHtml(run, nodes, tr0) {
  const t = tr0 || tr;
  const list = Array.isArray(nodes) ? nodes : [];
  const timeline = runNodeTimelineHtml(run, list, t);
  if (!timeline) return '';
  const visited = new Set((Array.isArray(run && run.history) ? run.history : [])
    .map((h) => String((h && h.to) || '')).filter(Boolean));
  const un = list.filter((n) => runNodeTimelineStateOf(run, n, visited) === 'unreached');
  const summary = un.length
    ? '<div class="small faint" data-run-unreached-summary style="margin-top:4px">' +
      esc(t('') + un.length + t(' 个未到达的节点') + '（' + un.map((n) => String(n.name || n.key || '')).slice(0, 6).join('、') +
        (un.length > 6 ? t(' 等') : '') + '）' + t('——按声明顺序等待，未开始执行不产出')) + '</div>'
    : '';
  return '<div data-run-node-overview>' + timeline + summary + '</div>';
}

/** 挂起徽标词（卡片/详情共用）：自动放行=翻面词；其余=原状态词。 */
export function runBadgeWordOf(run, tr0) {
  const t = tr0 || tr;
  const r = run || {};
  const st = String(r.status || '');
  if (st === 'suspended') {
    const auto = autoReleaseOf(r);
    if (auto && String(r.suspendWhy || '').toLowerCase() !== 'approval') return t('已自动放行 · 续行中');
    return t('已挂起');
  }
  return st || t('未知');
}

/** 挂起 run 的状态 chip（自动放行翻面=绿色 ok；否则黄色 warn）。 */
export function runStatusChipHtml(run, tr0) {
  const t = tr0 || tr;
  const r = run || {};
  const st = String(r.status || '');
  if (st === 'suspended') {
    const auto = autoReleaseOf(r);
    if (auto && String(r.suspendWhy || '').toLowerCase() !== 'approval') {
      return chip(t('已自动放行 · 续行中'), 'ok', true, 'title="' + esc(auto.headline) + '"');
    }
    return chip(t('已挂起'), 'warn');
  }
  return chip(st || t('未知'), 'mute');
}
