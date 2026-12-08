/* workflow-node-verdicts.js —— #353 产物面可复盘拆分件（workflow-parts 行数守护 R-ENG-7
 * 的拆分件，零 DOM 依赖——node 单测机械直测口径）：
 *   - wfNodeVerdictsHtml：run.nodeVerdicts 按节点过滤出「节点判词」卡（word 徽标+因由
 *     mono 全文——判据「每节点判了什么、为什么」直接在节点卡可读，不再 history/日志考古）；
 *   - wfNodeBriefingRef：briefing 输入面侧车锚（run<N>-<node>-briefing 词形）——派发会话
 *     当时的 briefing/contextPack/job 全文留档入口；
 *   - wfNodeRawSessionRefClean：会话实录锚（剔除 briefing 词形——两不冒充）。 */

import { esc, trunc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

/** #353 判别词 → 徽标色（danger=失败终态族 / warn=卡与挂起族 / acc=回退动作 / mute=上报只读）。 */
const VERDICT_KIND = {
  'verify-blocked': 'warn', 'verify-budget': 'danger', 'retry-develop': 'acc',
  'escalate-pause': 'warn', 'escalate-continue': 'mute', 'escalate-pending': 'warn',
  'service-timeout': 'danger', 'agentcli-timeout': 'danger', 'connectops-timeout': 'danger',
  'service-failed': 'danger',
};

/** #353 节点终态判词行（run.nodeVerdicts 按 node.key/name 双词形匹配，与 llmSnapshots
 * 同款匹配口径）：缺席=空串（不装卡不冒充「已判」）。 */
export function wfNodeVerdictsHtml(run, node) {
  const list = Array.isArray(run && run.nodeVerdicts) ? run.nodeVerdicts : [];
  if (!list.length) return '';
  const key = String((node && node.key) || '');
  const name = String((node && node.name) || '');
  const rows = list.filter((v) => v && ((key && String(v.node || '') === key) || (name && String(v.node || '') === name)));
  if (!rows.length) return '';
  const body = rows.map((v) => '<div style="border:1px dashed rgba(0,0,0,.15);border-radius:8px;padding:6px 8px;margin-bottom:6px">' +
    '<div style="display:flex;gap:6px;align-items:center;flex-wrap:wrap">' +
    chip(String(v.word || ''), VERDICT_KIND[String(v.word || '')] || 'mute') +
    (v.at ? '<span class="small mono faint">' + esc(fmtVerdictTime(v.at)) + '</span>' : '') +
    (v.session ? '<span class="small mono faint" title="' + esc(tr('判定时会话锚')) + '">' + esc(trunc(String(v.session), 24)) + '</span>' : '') +
    '</div>' +
    (v.note ? '<pre class="mono small" style="white-space:pre-wrap;word-break:break-word;margin:4px 0 0;background:rgba(0,0,0,.03);border-radius:6px;padding:6px">' + esc(String(v.note)) + '</pre>' : '') +
    '</div>').join('');
  return '<div data-rn-verdicts="' + esc(key || name) + '" style="margin:6px 0 0"><div class="panel-h">' +
    esc(tr('节点判词（终态判定与因由）')) + '</div>' + body + '</div>';
}

/** #353 briefing 输入面侧车锚（run.rawSessions[] 中 run<N>-<node>-briefing 词形）：
 * 派发会话当时看到什么（briefing/contextPack/job 全文）——节点抽屉「输入面」层展开入口。
 * 匹配同 #331 会话锚口径（node.key 优先、name 兜底）；缺席=null（显式空态不冒充）。 */
export function wfNodeBriefingRef(run, node) {
  const list = Array.isArray(run && run.rawSessions) ? run.rawSessions : [];
  if (!list.length) return null;
  const key = String((node && node.key) || '');
  const name = String((node && node.name) || '');
  return list.find((rs) => rs && /-briefing$/.test(String(rs.docName || '')) &&
    ((key && String(rs.node || '') === key) || (name && String(rs.node || '') === name))) || null;
}

/** #331 会话实录锚（剔除 #353 briefing 词形——briefing 是输入面留痕不是会话实录，
 * 两词形互不冒充）。 */
export function wfNodeRawSessionRefClean(run, node) {
  const list = (Array.isArray(run && run.rawSessions) ? run.rawSessions : [])
    .filter((rs) => rs && !/-briefing$/.test(String(rs.docName || '')));
  if (!list.length) return null;
  const key = String((node && node.key) || '');
  const name = String((node && node.name) || '');
  return list.find((rs) => rs && ((key && String(rs.node || '') === key) || (name && String(rs.node || '') === name))) || null;
}

/** #353 字节词形（briefing 侧车大小标注）。 */
export function fmtVerdictBytes(n) {
  const v = Number(n) || 0;
  if (v >= 1048576) return (v / 1048576).toFixed(1) + 'MB';
  if (v >= 1024) return (v / 1024).toFixed(1) + 'KB';
  return v + 'B';
}

/** #353 时刻词形（判词行——RFC3339Nano 前 19 位人读）。 */
export function fmtVerdictTime(at) {
  return String(at || '').slice(0, 19).replace('T', ' ');
}
