/* workflow-node-verdicts.js —— #353 产物面可复盘拆分件（workflow-parts 行数守护 R-ENG-7
 * 的拆分件，零 DOM 依赖——node 单测机械直测口径）：
 *   - wfNodeVerdictsHtml：run.nodeVerdicts 按节点过滤出「节点判定结论」卡（word 徽标+原因
 *     mono 全文——判据「每节点判定内容、为什么」直接在节点卡可读，不再 history/日志考古）；
 *   - wfNodeBriefingRef：briefing 输入面侧车锚（run<N>-<node>-briefing 形态）——派发会话
 *     当时的 briefing/contextPack/job 全文留档入口；
 *   - wfNodeRawSessionRefClean：会话实录锚。 */

import { esc, trunc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

/** #353 判别词 → 徽标色（danger=失败终态族 / warn=卡与挂起族 / acc=回退动作 / mute=上报只读）。 */
const VERDICT_KIND = {
  'verify-blocked': 'warn', 'verify-budget': 'danger', 'retry-develop': 'acc',
  'escalate-pause': 'warn', 'escalate-continue': 'mute', 'escalate-pending': 'warn',
  'service-timeout': 'danger', 'agentcli-timeout': 'danger', 'connectops-timeout': 'danger',
  'service-failed': 'danger', 'agentcli-error': 'danger', 'system-agent-exited': 'danger',
};

/** #353 节点终态判定结论行（run.nodeVerdicts 按 node.key/name 双形态匹配，与 llmSnapshots
 * 同款匹配口径）：缺席=空串。 */
export function wfNodeVerdictsHtml(run, node) {
  const list = Array.isArray(run && run.nodeVerdicts) ? run.nodeVerdicts : [];
  if (!list.length) return '';
  const key = String((node && node.key) || '');
  const name = String((node && node.name) || '');
  const rows = list.filter((v) => v && ((key && String(v.node || '') === key) || (name && String(v.node || '') === name)))
    .map(v => run.failureEdge === 'queue-rejected' && v.phase === run.phase && ['queue-rejected','agentcli-timeout'].includes(v.word)
      ? {...v, word:tr('队列拒绝'), note:run.failureReason} : v);
  if (!rows.length) return '';
  const body = rows.map((v) => '<div  class="kx-border-1px-dashed-rgba-0-0-0-15 kx-border-radius-8px kx-padding-6px-8px kx-margin-bottom-6px">' +
    '<div class="d-flex gap-2 align-items-center flex-wrap">' +
    (run.status === 'failed' && ['verify-blocked','agentcli-error','system-agent-exited'].includes(v.word)
      ? chip(tr('节点失败'), 'danger') : chip(String(v.word || ''), VERDICT_KIND[String(v.word || '')] || 'mute')) +
    (v.at ? '<span class="small mono faint">' + esc(fmtVerdictTime(v.at)) + '</span>' : '') +
    (v.session ? '<span class="small mono faint" title="' + esc(tr('判定时会话锚')) + '">' + esc(trunc(String(v.session), 24)) + '</span>' : '') +
    '</div>' +
    (v.note ? '<pre class="mono small kx-white-space-pre-wrap kx-word-break-break-word kx-margin-4px-0-0 kx-background-rgba-0-0-0-03 kx-border-radius-6px kx-padding-6px">' + esc(String(v.note)) + '</pre>' : '') +
    '</div>').join('');
  return '<div class="mt-15" data-rn-verdicts="' + esc(key || name) + '"><div class="panel-h">' +
    esc(tr('节点判定结论（终态判定与原因）')) + '</div>' + body + '</div>';
}

/** #353 briefing 输入面侧车锚（run.rawSessions[] 中 run<N>-<node>-briefing 形态）：
 * 派发会话当时看到什么（briefing/contextPack/job 全文）——节点抽屉「输入面」层展开入口。
 * 匹配同 #331 会话锚口径（node.key 优先、name 兜底）；缺席=null。 */
export function wfNodeBriefingRef(run, node) {
  const list = Array.isArray(run && run.rawSessions) ? run.rawSessions : [];
  if (!list.length) return null;
  const key = String((node && node.key) || '');
  const name = String((node && node.name) || '');
  return list.find((rs) => rs && /-briefing$/.test(String(rs.docName || '')) &&
    ((key && String(rs.node || '') === key) || (name && String(rs.node || '') === name))) || null;
}

/** #331 会话实录锚（剔除 #353 briefing 形态——briefing 是输入面留痕不是会话实录，
 * 两形态互）。 */
export function wfNodeRawSessionRefClean(run, node) {
  const list = (Array.isArray(run && run.rawSessions) ? run.rawSessions : [])
    .filter((rs) => rs && !/-briefing$/.test(String(rs.docName || '')));
  if (!list.length) return null;
  const key = String((node && node.key) || '');
  const name = String((node && node.name) || '');
  return list.find((rs) => rs && ((key && String(rs.node || '') === key) || (name && String(rs.node || '') === name))) || null;
}

/** #353 字节形态（briefing 侧车大小标注）。 */
export function fmtVerdictBytes(n) {
  const v = Number(n) || 0;
  if (v >= 1048576) return (v / 1048576).toFixed(1) + 'MB';
  if (v >= 1024) return (v / 1024).toFixed(1) + 'KB';
  return v + 'B';
}

/** #353 时刻形态（判定结论行——RFC3339Nano 前 19 位人读）。 */
export function fmtVerdictTime(at) {
  return String(at || '').slice(0, 19).replace('T', ' ');
}
