/* audit.js —— 代码审核结果屏（V-18，2026-11-26 概念可见性批；#122 重做 2026-11-29）：#/audit。
 * 实测依据：POST /v1/connectops/connectops-code-audit/findings 受 G-03 fail-closed 权限门
 * 拦截（匿名/只读代理恒 403 且代理只放 GET）→ 后端新增只读投影 GET /v1/code-audit/findings
 * （+ snapshot.codeAudit 摘要），数据直取 connectops-code-audit 进程内 LRU（含 Verify gate），
 * 零写面、零假发现、零冒充通过。纯函数 renderAuditPayload 零 DOM——node 单测直测。
 *
 * #122 重做（用户裁决 banner+行式；R-UX-3/11）：
 * - 每行身份=审核对象（人话名+kind 徽标+可点深链），内部 auditId 降次级——任一行可答「审的是什么」；
 * - 同因系统级问题（检查脚本没接上）全页收成顶部一条中性 banner+计数，成员收进行式列表（R-UX-11 §3）；
 * - 权重=信息价值：红色只给「必须修>0」的真人工行动项，系统问题一律中性；
 * - 每行「去修复」深链到对应规则/设计文档对话入口（R-UX-1 主通路）。 */

import { esc, trunc, relAge } from '../core/format.js';
import { chip, chipGo, emptyBox, screenHead, kindBadge, repoUrl } from '../render/chips.js';
import { priorityNoteHtml } from '../core/ux11.js';
import { t as tr } from '../core/i18n.js';

/* ruleId 前缀 → 规则设计文档（core_design/rule/*）。未命中落 rule_type.md（规则总目录，
 * 不作臆造深链）。文档屏自带对话改文档入口（R-UX-1 主通路）。 */
const RULE_DOC_OF = { PUB: 'rule_pub', DOC: 'rule_doc', UX: 'rule_ux', ENG: 'rule_eng', TYPE: 'rule_type', CTX: 'rule_ctx' };

/** ruleId → 规则设计文档深链（去修复入口）。 */
function ruleDocGo(rule) {
  const m = /^R-([A-Z]+)/.exec(String(rule || ''));
  const doc = (m && RULE_DOC_OF[m[1]]) || 'rule_type';
  return 'designdoc/' + encodeURIComponent('core_design') + '/' + encodeURIComponent('rule/' + doc + '.md');
}

/** 审核对象人话投影：target 绝对路径末段=人话名（仓/服务名）；缺席=诚实空态不拿 auditId 冒充对象。 */
function objectNameOf(a) {
  const target = String((a && a.target) || '').replace(/\/+$/, '');
  if (!target) return '';
  const seg = target.split('/').pop() || target;
  return seg.replace(/_/g, ' ').trim() || target;
}

/** 行标题：kind 徽标 + 可点审核对象名（仓库深链，命中已知仓名才给链接）+ 次级 auditId。 */
function objectTitleHtml(a) {
  const name = objectNameOf(a);
  const auditId = String((a && a.auditId) || '');
  const shown = name || tr('审核对象未标注');
  const url = name ? repoUrl(name.replace(/ /g, '_')) : '';
  const title = url
    ? '<a class="lk" href="' + esc(url) + '" target="_blank" rel="noopener noreferrer" title="' + esc(url) + '">' + esc(shown) + '</a>'
    : esc(shown);
  return kindBadge(tr('代码')) + ' ' + title +
    (auditId ? ' <span class="mono faint small" style="font-weight:400">' + esc(auditId) + '</span>' : '');
}

/** 顶部系统级问题 banner（同因聚合 R-UX-11 §3）：全页一条 + 计数 + 成员行式列表；中性不红。 */
function systemBannerHtml(members) {
  if (!members.length) return '';
  const n = members.length;
  return '<section class="card" data-audit-unbound="' + n + '" style="margin-bottom:12px;border-left:3px solid #b8860b">' +
    '<div class="card-h"><span class="h-title">' +
    chip(tr('系统级问题 ') + n, 'mute') + ' ' + esc(tr('检查脚本没接上（不是代码问题，无需你改代码）')) +
    '</span></div><div class="card-b">' +
    '<div class="small faint">' + esc(tr('同一问题全页只显示这一条；检查器接通后自动消失。')) + '</div>' +
    '<details class="ex-block" style="margin-top:8px"><summary class="ex-sum"><span class="ex-chev">▸</span>' +
    esc(tr('查看 ') + n + tr(' 条成员')) + '</summary><div class="ex-body">' +
    members.map((m) => '<div class="mini-row"><div class="mr-main"><div>' +
      chip(tr('检查脚本没接上'), 'mute') + ' <b class="mono">' + esc(String((m.u && m.u.rule) || '*')) + '</b> ' +
      (m.u && m.u.checkRef ? chip(String(m.u.checkRef), 'mute') : '') + ' ' +
      chipGo(tr('去修复'), ruleDocGo(m.u && m.u.rule), 'acc') +
      '</div><div class="mr-sub small">' + esc(String((m.u && m.u.reason) || '—')) + '</div>' +
      (m.name ? '<div class="mr-sub small faint">' + esc(m.name) + '</div>' : '') +
      '</div></div>').join('') +
    '</div></details></div></section>';
}

/** 单条审核行（审核对象身份 + 权重对齐 +  findings 表 + 人审规则折叠）。 */
function auditRowHtml(a) {
  const findings = Array.isArray(a && a.findings) ? a.findings : [];
  const skipped = Array.isArray(a && a.skipped) ? a.skipped : [];
  const errN = findings.filter((f) => f && f.severity === 'error').length;
  const warnN = findings.length - errN;
  const tool = a && a.tool && a.tool.name ? (String(a.tool.name) + (a.tool.version ? '@' + String(a.tool.version) : '')) : 'connectops-code-audit';
  const ranAt = String((a && a.ranAt) || '');

  const findHtml = findings.length
    ? '<div style="overflow-x:auto;margin-top:8px"><table class="tbl"><thead><tr>' +
      '<th>' + esc(tr('规则')) + '</th><th>' + esc(tr('严重程度')) + '</th><th>' + esc(tr('位置')) + '</th><th>' + esc(tr('说明')) + '</th><th>' + esc(tr('检查脚本')) + '</th><th>' + esc(tr('去修复')) + '</th>' +
      '</tr></thead><tbody>' +
      findings.slice(0, 100).map((f) => {
        const sev = String((f && f.severity) || 'error');
        const loc = String((f && f.file) || '—') + (f && Number(f.line) > 0 ? ':' + String(f.line) : '');
        return '<tr>' +
          '<td class="mono small">' + esc(String((f && f.rule) || '—')) + '</td>' +
          '<td>' + chip(sev, sev === 'error' ? 'esc' : 'warn') + '</td>' +
          '<td class="mono small">' + esc(trunc(loc, 56)) + '</td>' +
          '<td class="small">' + esc(trunc(String((f && f.message) || '—'), 120)) + '</td>' +
          '<td class="mono small faint">' + esc(String((f && f.checkRef) || '—')) + '</td>' +
          '<td>' + chipGo(tr('去修复'), ruleDocGo(f && f.rule), 'acc') + '</td>' +
          '</tr>';
      }).join('') + '</tbody></table></div>'
    : '<div class="small faint" style="margin-top:6px">' + esc(tr('这次检查没有报出代码问题（不等于代码一定没问题）。')) + '</div>';

  const skippedHtml = skipped.length
    ? '<details class="ex-block" style="margin-top:8px"><summary class="ex-sum"><span class="ex-chev">▸</span>' +
      esc(tr('不由机器审的规则（交人或智能体处理 · ')) + skipped.length + tr(' 条）') + '</summary><div class="ex-body">' +
      skipped.map((s) => '<div class="small mono">' + chip(String(s.mode || 'manual'), 'mute') + ' ' +
        esc(String((s && s.rule) || '—')) + ' — <span class="faint">' + esc(String((s && s.reason) || '')) + '</span></div>').join('') +
      '</div></details>'
    : '';

  /* 权重=信息价值：红色语义只给「必须修>0」的真人工行动项；无 error 时中性提示，
   * 系统问题（检查脚本没接上）已上移 banner，不再以红徽标倒挂。 */
  const statusHtml = errN > 0
    ? chip(tr('阻断 · 必须修 ') + errN, 'esc')
    : chip(tr('无必须修项'), 'mute');

  return '<section class="card" style="margin-bottom:12px"><div class="card-h">' +
    '<span class="h-title">' + objectTitleHtml(a) + '</span>' +
    '<span class="h-right">' + statusHtml + ' ' +
    chip(tr('仅供参考 ') + warnN, 'mute') + ' ' +
    chipGo(tr('去修复规则设计'), ruleDocGo(findings.length ? findings[0].rule : ''), 'acc') +
    '</span></div><div class="card-b">' +
    '<div class="small faint">' + esc(tool) +
    (ranAt ? ' · ' + esc(ranAt.replace('T', ' ').slice(0, 19)) + (relAge(ranAt) ? '（' + esc(relAge(ranAt)) + '）' : '') : '') + '</div>' +
    findHtml + skippedHtml +
    '</div></section>';
}

/** 同因键=规则名+文案（跨轮次重复的系统级 error 发现）。 */
export function sysFindingKeyOf(f) {
  return String((f && f.rule) || '') + '|' + String((f && f.message) || '');
}

/** 跨轮次系统级错误发现聚合（纯函数）：error 级且同因 ≥2 轮 → 出聚合行集。 */
export function aggregateSysFindings(audits) {
  const list = (Array.isArray(audits) ? audits : []).flatMap((a) =>
    (Array.isArray(a && a.findings) ? a.findings : [])
      .filter((f) => f && f.severity === 'error')
      .map((f) => ({ f, auditId: String((a && a.auditId) || '') })));
  const byKey = new Map();
  for (const row of list) {
    const k = sysFindingKeyOf(row.f);
    if (!byKey.has(k)) byKey.set(k, []);
    byKey.get(k).push(row);
  }
  return Array.from(byKey.values()).filter((rows) => rows.length >= 2)
    .map((rows) => ({ key: sysFindingKeyOf(rows[0].f), rows, count: rows.length,
      rule: String(rows[0].f.rule || '—'), message: String(rows[0].f.message || '') }));
}

/** 系统级聚合成员行（所属轮次+位置可回查）。 */
function sysRowHtml(row) {
  const f = row.f || {};
  const loc = String(f.file || '—') + (Number(f.line) > 0 ? ':' + String(f.line) : '');
  return '<div class="mini-row"><div class="mr-main"><div><b class="mono">' + esc(String(f.rule || '—')) + '</b> ' +
    chip('error', 'esc') + '</div><div class="mr-sub small">' + esc(trunc(String(f.message || ''), 110)) + '</div>' +
    '<div class="mr-sub small faint mono">' + esc(trunc(loc, 56)) + ' · ' + esc(String(row.auditId || '—')) + '</div></div></div>';
}

/** 审核结果载荷渲染（纯函数——node 单测机械直测）。 */
export function renderAuditPayload(data) {
  if (!data || typeof data !== 'object') {
    return '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('代码审核')) + '</span></div><div class="card-b">' +
      emptyBox(tr('代码审核尚未装配（当前版本没有代码审核）'), tr('没有结果不代表检查通过。')) +
      '</div></div>';
  }
  const audits = Array.isArray(data.audits) ? data.audits : [];
  if (!audits.length) {
    return '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('代码审核')) + '</span></div><div class="card-b">' +
      emptyBox(tr('暂无代码审核记录'), tr('还没有审核记录；检查执行后会显示在这里。')) +
      '</div></div>';
  }
  /* R-UX-11 §3：跨轮次同因系统级问题聚合（同因≥2 轮才出 banner）；#122 未接线错误单独中性 banner。 */
  const sys = aggregateSysFindings(audits);
  const banner = sys.length
    ? '<div class="audit-banner" data-audit-sys-banner><details class="ux11-agg"><summary class="ux11-agg-sum">' +
      '<span class="ux11-agg-head">' + esc(tr('系统级问题（每轮审核都报）')) + '</span>' +
      '<span class="ux11-agg-count mono">×' + sys.length + '</span>' +
      '<span class="small faint">点开看 ' + sys.length + ' 条明细</span></summary>' +
      '<div class="ux11-agg-items">' + sys.map(sysRowHtml).join('') + '</div></details></div>'
    : '';
  const members = [];
  audits.forEach((a) => {
    const unbound = Array.isArray(a && a.unbound) ? a.unbound : [];
    unbound.forEach((u) => members.push({ u: u, name: objectNameOf(a) }));
  });

  return priorityNoteHtml('audit') + banner +
    '<div class="small faint" style="margin-bottom:8px">' +
    esc(tr('审核来源：')) + esc(String(data.source || 'connectops-code-audit')) +
    esc(tr(' · 最近 ')) + audits.length + esc(tr(' 次审核；只检查不改代码，也不替代人工审批。')) +
    '</div>' + systemBannerHtml(members) + audits.map(auditRowHtml).join('');
}

/** 代码审核结果屏（#/audit）。 */
export function render(el, ctx) {
  const snap = ctx.store && ctx.store.codeAudit ? ctx.store.codeAudit() : null;
  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('代码审核'), tr('机器审出来的问题：哪些必须修、哪些仅供参考'),
      chipGo(tr('工作流'), 'workflows', 'mute', false) + ' ' +
      chipGo(tr('规则设计'), 'designdoc/' + encodeURIComponent('core_design') + '/' + encodeURIComponent('rule/rule_type.md'), 'mute', false)) +
    '<div data-audit-body>' +
    (snap ? renderAuditPayload(snap) : '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('代码审核')) + '</span></div><div class="card-b"><div class="small faint">' + esc(tr('正在读取审核结果…')) + '</div></div></div>') +
    '</div></div>';

  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const fetchFn = ctx.api && typeof ctx.api.codeAuditFindings === 'function'
    ? ctx.api.codeAuditFindings()
    : Promise.resolve({ ok: false, status: 404, error: '接口缺席' });

  fetchFn.then((r) => {
    if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    const box = el.querySelector('[data-audit-body]');
    if (!box) return;
    if (!r.ok) {
      box.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('代码审核')) + '</span></div><div class="card-b">' +
        emptyBox(tr('代码审核结果暂时读不到（HTTP ') + String(r.status || '?') + '）',
          String(r.error || tr('当前没有代码审核（没结果不代表没问题）。'))) +
        '</div></div>';
      return;
    }
    box.innerHTML = renderAuditPayload(r.data);
  }).catch(() => {
    const box = el.querySelector('[data-audit-body]');
    if (box && !snap) box.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('代码审核')) + '</span></div><div class="card-b"><div class="small faint">' + esc(tr('代码审核结果读取异常（不代表通过）。')) + '</div></div></div>';
  });
}
