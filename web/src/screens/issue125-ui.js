/* issue125-ui.js —— #125 UI 小修包的纯展示逻辑（零 DOM、机械直测）：
 * 耗时秒级收敛 / 运行倒序与组合过滤 / 工作流标题元信息一行 + 复制入口。
 * 独立成模块守住 R-ENG-7 的 800 行上限（workflow-parts/workflows 只消费不重复实现）。 */

import { esc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

/** Go duration（含纳秒精度）折成「xx 分 xx 秒」；非时长词形（相对时间/—）原样返回。 */
export function humanDurationOf(v) {
  const s = String(v == null ? '' : v).trim();
  if (!s) return '';
  const h = Number((/(\d+(?:\.\d+)?)h/.exec(s) || [])[1] || 0);
  const m = Number((/(\d+(?:\.\d+)?)m(?!s)/.exec(s) || [])[1] || 0);
  const sec = Number((/(\d+(?:\.\d+)?)s/.exec(s) || [])[1] || 0);
  const ms = Number((/(\d+(?:\.\d+)?)ms/.exec(s) || [])[1] || 0);
  const ns = Number((/(\d+(?:\.\d+)?)ns/.exec(s) || [])[1] || 0);
  if (!h && !m && !sec && !ms && !ns) return s;
  const total = Math.floor(h * 3600 + m * 60 + sec + ms / 1000 + ns / 1e9);
  const hh = Math.floor(total / 3600);
  const mm = Math.floor((total % 3600) / 60);
  return (hh ? hh + tr(' 小时 ') : '') + mm + tr(' 分 ') + (total % 60) + tr(' 秒');
}

/** 运行记录倒序：开始时刻降序，缺时刻用 run 号降序兜底（不改源数组）。 */
export function sortRunsDesc(rows) {
  return (Array.isArray(rows) ? rows : []).slice().sort((a, b) => {
    const ta = String((a && (a.startedAt || a.at || a.ts)) || '');
    const tb = String((b && (b.startedAt || b.at || b.ts)) || '');
    if (ta !== tb) return tb.localeCompare(ta);
    return (Number(b && (b.run != null ? b.run : b.no)) || 0) - (Number(a && (a.run != null ? a.run : a.no)) || 0);
  });
}

/** 精确 workflow 筛选 + 关键词（工作流名/涉及对象/相位/状态）组合过滤。 */
export function filterRunsOf(rows, filter = '', q = '') {
  const f = String(filter || '').trim();
  const key = String(q || '').trim().toLowerCase();
  return (Array.isArray(rows) ? rows : []).filter((r) => {
    if (f && String((r && (r.workflow || r.name)) || '') !== f) return false;
    if (!key) return true;
    /* #393 搜索止血：hay 补 run 号（r.run/r.no 双词形 + '#N' 词形）与 title（服务端 q 下推
     * 同词形）——「搜 #142」「搜 workflow 名」「搜 title」都能命中所见行，不再只匹配 involved/phase。 */
    const runNo = r && (r.run != null ? r.run : (r.no != null ? r.no : ''));
    const hay = [r && (r.workflow || r.name), r && r.involved, r && r.phase, r && (r.status || r.state),
      r && r.title, runNo, runNo != null && runNo !== '' ? '#' + String(runNo) : '']
      .map((x) => String(x == null ? '' : x)).join(' ').toLowerCase();
    return hay.includes(key);
  });
}

/** 工作流标题下五层元信息收敛为一行 + 复制链接按钮（只产生 DOM 串，不写业务状态）。 */
export function wfTitleMetaHtml(wf, usedName, execState, aliasNote, runs) {
  const latest = (wf && wf.latest) || null;
  const parts = [
    aliasNote || '',
    chip(tr('来源') + ' ' + String((wf && wf.specSource) || '—'), 'mute'),
    chip(tr('执行面') + ' ' + String((execState && execState.state) || '—'),
      (execState && execState.state) === 'bound' ? 'ok' : 'warn'),
    chip(tr('运行 ') + (Array.isArray(runs) ? runs.length : 0), 'mute'),
    latest ? chip(tr('最近 ') + '#' + String(latest.run != null ? latest.run : '—'), 'mute') : '',
    '<button type="button" class="btn btn-ghost sm" data-wf-copy-link="' + esc(usedName) + '">' +
      esc(tr('复制链接')) + '</button>',
  ].filter(Boolean);
  return '<div class="rh-meta-line" data-wf-title-meta>' + parts.join('') + '</div>';
}

/** 秒数→人话时长（16 分钟 / 25 秒 / 1 小时 5 分钟）；0 或负数→空串。 */
function humanSecs(sec) {
  const s = Math.max(0, Math.round(Number(sec) || 0));
  if (!s) return '';
  if (s < 60) return s + tr(' 秒');
  const m = Math.floor(s / 60);
  if (m < 60) return m + tr(' 分钟');
  const h = Math.floor(m / 60);
  const r = m % 60;
  return h + tr(' 小时') + (r ? ' ' + r + tr(' 分钟') : '');
}

/** Go duration 词形（15m0s / 1h2m / 90s）→ 秒。 */
function gateSecs(txt) {
  const s = String(txt || '');
  let total = 0, hit = false;
  const re = /(\d+(?:\.\d+)?)(h|m|s)/g;
  let m;
  while ((m = re.exec(s))) {
    hit = true;
    const n = Number(m[1]) || 0;
    total += m[2] === 'h' ? n * 3600 : m[2] === 'm' ? n * 60 : n;
  }
  if (hit) return total;
  const n = Number(s);
  return Number.isFinite(n) ? n : 0;
}

/** 关注原因人话化（后端词形「相位 Executing 停留 16m14.027989356s（阈值 15m0s）」→
 * 「Executing 停了 16 分钟（提醒线 15 分钟）」）。非该词形原样返回——零编造。 */
export function attnHumanOf(reason) {
  const s = String(reason == null ? '' : reason).trim();
  const m = /^相位\s+(\S+)\s+停留\s+([0-9hms.]+)\s*（阈值\s*([^）]+)）$/.exec(s);
  if (!m) return s;
  const phase = m[1];
  const dwell = humanSecs(gateSecs(m[2]));
  const gate = humanSecs(gateSecs(m[3]));
  if (!dwell) return s;
  return phase + tr(' 停了 ') + dwell + (gate ? tr('（提醒线 ') + gate + '）' : '');
}
