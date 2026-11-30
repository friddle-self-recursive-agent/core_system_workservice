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
    const hay = [r && (r.workflow || r.name), r && r.involved, r && r.phase, r && (r.status || r.state)]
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
