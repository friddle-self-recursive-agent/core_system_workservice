/* approval-parties.js —— #454 审批/授权两闸的申请方与裁决方标注（permission.md 规则 9）。
 *
 * 用户裁定（2026-12-10）：「现在页面没有标注申请方和授权方。就让我审批。批什么授权啥？好像都没写。」
 * 规则 9：审批页/授权弹窗必须标注——申请方（subject/agent + source 来源）、授权键
 * （permissionScope/action 或审批对象 target）、justification 理由原文、裁决方（谁在批）。
 * 规则 7：授权（Grant=权限放行）与审批（Approval=内容审计）分面渲染、不得混用同一视图。
 *
 * 本模块只做三件事（纯函数零 DOM——node 机械直测）：
 * ① applicantOf：从待批项/apply_log 行回捞申请方（subject + 来源 + 理由）——不按缺席编造；
 * ② adjudicatorHtml：裁决方信息条（当前登录主体 + 岗位提示）；
 * ③ grantConfirmHtml/grantMemoryNote：独立授权弹窗分面（不复用审批视图——规则 7），
 *   批准成功后按 (workflow, permissionScope/action) 键 POST /v1/authorizations/grant 记忆。
 *
 * 数据可得性：subject 来源=apply_log 行（denial 行必带 subject，opslog §2 契约）——
 * GET /v1/history/{kind}/{name} 现捞；理由=reasonRef/summary/digest 原文直投；裁决方=
 * localStorage.cc.subject（api.js X-Core-Subject 同源——登录回执写入，缺席=单操作员缺省）。 */

import { esc, relAge, trunc } from '../core/format.js';
import { t as tr, getLocale } from '../core/i18n.js';

/* ── 裁决方（谁在批）── */

/** 当前登录主体（X-Core-Subject 写面头同源——cc.subject 由 login.js rememberSubject 写入）。
 * 缺席=单操作员缺省词形（与后端 controlActor 的 console-operator 缺省对齐，不编造人名）。 */
export function currentSubject() {
  let s = null;
  try { s = JSON.parse(localStorage.getItem('cc.subject') || 'null'); } catch { s = null; }
  const user = String((s && s.user) || '');
  if (user) return user;
  const roles = (s && Array.isArray(s.roles)) ? s.roles.map(String).filter(Boolean) : [];
  if (roles.length) return roles.join(',');
  return 'console-operator';
}

/** 裁决方信息条：申请方 → 裁决方（规则 9 头部信息条——谁申请、谁在批一眼分立）。 */
export function adjudicatorHtml(applicantText) {
  return '<div data-ap-parties style="display:flex;gap:6px;flex-wrap:wrap;align-items:center;' +
    'margin-top:8px;border:1px dashed var(--border);padding:6px 8px">' +
    '<span class="small"><span class="faint">' + esc(tr('申请方')) + '</span> <b class="mono">' +
    esc(applicantText || tr('未见账（来源缺席）')) + '</b></span>' +
    '<span class="faint">→</span>' +
    '<span class="small"><span class="faint">' + esc(tr('裁决方')) + '</span> <b class="mono">' +
    esc(currentSubject()) + '</b> <span class="faint small">' + esc(tr('（当前登录主体——批的是这份内容，授权键见上）')) + '</span></span>' +
    '</div>';
}

/* ── 申请方回捞（纯函数）── */

/** 申请方主体词形（apply_log subject 列：user 优先，断言次之，匿名=anonymous）。 */
export function applicantSubjectOf(row) {
  const r = row && typeof row === 'object' ? row : {};
  const s = String(r.subject || '').trim();
  if (!s || s === 'anonymous') return '';
  return s;
}

/** 申请方来源词形：draft.fieldManager（agent:editor / console:… / judge:…）→
 * 事件 source 字段 → apply_log.fieldManager——permission/core/human/proposal:auto 族词形直投。 */
export function applicantSourceOf(row) {
  const r = row && typeof row === 'object' ? row : {};
  const cands = [r.fieldManager, r.source, r.writer].map((v) => String(v == null ? '' : v).trim());
  const hit = cands.find((v) => v && v !== '-');
  return hit || '';
}

/** 申请方理由原文：justification/reasonRef/summary/digest 直投（不编造——缺席=空）。 */
export function applicantJustificationOf(row) {
  const r = row && typeof row === 'object' ? row : {};
  for (const f of ['justification', 'reason', 'reasonRef', 'summary', 'digest']) {
    const v = String(r[f] == null ? '' : r[f]).trim();
    if (v) return v;
  }
  return '';
}

/** 一行申请方描述（主体 + 来源拼接；两者皆缺=空串——调用方出「未见账」诚实词形）。 */
export function applicantTextOf(row) {
  const parts = [];
  const sub = applicantSubjectOf(row);
  if (sub) parts.push(sub);
  const src = applicantSourceOf(row);
  if (src) parts.push('(' + src + ')');
  return parts.join(' ').trim();
}

/** 待批项 → 申请方候选行（纯投影，零网络）：
 * - draft：fieldManager=来源，summary=理由；
 * - run：involved=触发锚（谁派的单），suspendWhy=挂起原因；
 * - proposal：writer/fieldManager=来源，summary=理由；
 * - event：involved + summary（ApprovalNeeded 归档行）；
 * - bind：reason=裁决请求原文。
 * 深捞（apply_log denial 行回捞）=异步 hydrateApplicant 单独走——这里只投在册字段。 */
export function applicantRowOf(it) {
  if (!it || !it.kind) return null;
  if (it.kind === 'draft') {
    const d = it.draft || {};
    return { subject: '', fieldManager: d.fieldManager || d.writer || '', source: '', summary: d.summary || '', reasonRef: d.reasonRef || '' };
  }
  if (it.kind === 'run') {
    const r = it.run || {};
    return { subject: '', fieldManager: '', source: '', involved: r.involved || r.route || '', summary: r.suspendWhy || '' };
  }
  if (it.kind === 'proposal') {
    const p = it.proposal || {};
    return { subject: '', fieldManager: p.fieldManager || p.writer || '', source: '', summary: p.summary || '' };
  }
  if (it.kind === 'event') {
    const e = it.ev || {};
    return { subject: '', fieldManager: '', source: e.source || '', involved: e.involved || '', summary: e.summary || e.digest || '' };
  }
  if (it.kind === 'bind') {
    const b = it.bind || {};
    return { subject: '', fieldManager: 'judge:bind', source: '', summary: b.reason || '' };
  }
  return null;
}

/** 申请方一行 HTML（在册字段投影——主体/来源全缺=「未见账」不编造）。 */
export function applicantLineHtml(row) {
  const text = applicantTextOf(row);
  if (!text) {
    return '<div class="small" data-ap-applicant style="margin-top:4px"><span class="faint">' +
      esc(tr('申请方')) + '</span> <span class="faint">' + esc(tr('未见账（对象键与来源缺席——从对象应用史回捞中）')) + '</span></div>';
  }
  return '<div class="small" data-ap-applicant style="margin-top:4px"><span class="faint">' +
    esc(tr('申请方')) + '</span> <b class="mono">' + esc(text) + '</b></div>';
}

/** 理由原文一行（justification/reasonRef/summary——缺席=零行，不占版面）。 */
export function justificationLineHtml(row) {
  const v = applicantJustificationOf(row);
  if (!v) return '';
  return '<div class="small" data-ap-justification style="margin-top:4px"><span class="faint">' +
    esc(tr('申请理由')) + '</span><div style="white-space:pre-line;line-height:1.55;margin-top:2px">' +
    esc(trunc(v, 400)) + '</div></div>';
}

/** 对象应用史回捞申请方（#454 口径：subject 列回捞——GET /v1/history/{kind}/{name} 现读；
 * 首个带 subject 的行=最近一次判定主体）。网络/缺席=空串（调用方保留「未见账」词形）。 */
export async function fetchApplicantFromHistory(api, kind, scope, name) {
  if (!api || typeof api.request !== 'function') return null;
  try {
    const r = await api.request('v1/history/' + encodeURIComponent(String(kind || '')) + '/' +
      encodeURIComponent(String(name || '')) + '?scope=' + encodeURIComponent(String(scope || 'global')) + '&limit=5');
    if (!r || !r.ok) return null;
    const rows = (r.data && Array.isArray(r.data.entries)) ? r.data.entries : [];
    for (const row of rows) {
      const sub = applicantSubjectOf(row);
      if (sub) return { subject: sub, fieldManager: applicantSourceOf(row), source: '', summary: '', reasonRef: String(row.reasonRef || '') };
    }
    return null;
  } catch { return null; }
}

/* ── 授权分面（规则 7：授权弹窗独立——批的是能力不是内容）── */

/** 授权键 permissionScope/action 拆词（键形 scope/action——如 systems/develop/* / write）。 */
export function grantKeyParts(action) {
  const raw = String(action || '').trim();
  if (!raw) return { scope: '', action: '' };
  const i = raw.lastIndexOf('/');
  if (i <= 0) return { scope: '', action: raw };
  return { scope: raw.slice(0, i), action: raw.slice(i + 1) };
}

/** 授权确认弹窗正文（独立分面——不复用审批 confirmModal 文案）：
 * 展示 申请方 / permissionScope / action / justification / 记忆键(workflow, action) / rv。
 * 数据缺席就写「未声明」，不编造授权键。 */
export function grantConfirmHtml(g) {
  const x = g && typeof g === 'object' ? g : {};
  const key = grantKeyParts(x.action);
  const line = (k, v, mono) => '<div class="small" style="margin-top:4px"><span class="faint">' + esc(k) +
    '</span> ' + (mono ? '<span class="mono">' : '') + esc(String(v == null ? '' : v)) + (mono ? '</span>' : '') + '</div>';
  return '<div data-ap-grant-facet>' +
    '<div class="small faint">' + esc(tr('这是授权（能力放行），不是内容审批——批的是权限升级，不是某份文档改动。')) + '</div>' +
    line(tr('申请方'), x.applicant || tr('未声明'), true) +
    line(tr('授权键 permissionScope'), key.scope || tr('未声明'), true) +
    line(tr('授权键 action'), key.action || tr('未声明'), true) +
    (x.workflow ? line(tr('记忆键 workflow'), x.workflow, true) : '') +
    (x.rv ? line(tr('Workflow rv'), x.rv, true) : '') +
    (x.justification
      ? '<div class="small" style="margin-top:4px"><span class="faint">' + esc(tr('justification')) + '</span>' +
        '<div style="white-space:pre-line;line-height:1.55;margin-top:2px">' + esc(trunc(String(x.justification), 400)) + '</div></div>'
      : line(tr('justification'), tr('未声明——无理由的越权声明不该批'))) +
    '<div class="small faint" style="margin-top:6px;border-top:1px dashed var(--border);padding-top:6px">' +
    esc(tr('批准=记录 (workflow, permissionScope/action) 授权记忆：同 workflow 同键后续升级请求免弹窗直接放行；rv 变更或人工吊销即失效。')) +
    '</div></div>';
}

/** 授权记忆落账（批准成功后调用）：POST /v1/authorizations/grant——失败只注记返回 false，
 * 不翻转已发生的判定（记忆账非权威，重批即重建）。 */
export async function grantMemoryRecord(api, g) {
  const x = g && typeof g === 'object' ? g : {};
  if (!api || typeof api.authGrant !== 'function' || !x.workflow || !x.action) return false;
  try {
    const r = await api.authGrant({
      workflow: String(x.workflow), action: String(x.action),
      workflowRv: Number(x.rv) || 0, grantedBy: currentSubject(),
    });
    return !!(r && r.ok);
  } catch { return false; }
}

/** 授权记忆一行注记（run 卡批准后提示——同键下次免弹窗；缺席=零行）。 */
export function grantMemoryNote(recorded, keyText) {
  if (!keyText) return '';
  return '<div class="small faint" data-ap-grant-memory style="margin-top:6px">' +
    esc(recorded
      ? tr('已记授权记忆（') + esc(keyText) + tr('）——同 workflow 同键后续升级请求免弹窗。')
      : tr('授权记忆未落账（') + esc(keyText) + tr('）——下次同键升级请求将再次弹窗。')) +
    '</div>';
}

/** 相对时间（relAge 直投——授权账行显示用；缺席=空）。 */
export function grantedAgeOf(row) {
  const at = String((row && row.grantedAt) || '');
  return at ? (relAge(at) || '') : '';
}

/** 授权有效期词形（permission.md 规则 6/7，#457 三态落地）：
 * -1=永久（仅人工吊销/rv 变更失效）；0=一批一效（不记忆）；>0=时长窗——按 expiresAt 出
 * 「还剩 Xh/Xm」或「已过期」。授权行字段缺席=空串（不编造有效期）。 */
export function grantExpiryText(row, nowMs) {
  const r = row && typeof row === 'object' ? row : {};
  const ttl = Number(r.grantTtl);
  if (!Number.isFinite(ttl) || !('grantTtl' in r)) return '';
  if (ttl < 0) return tr('永久（仅人工吊销或对象改版失效）');
  if (ttl === 0) return tr('一批一效（每次都审批，不记忆）');
  const expiresAt = String(r.expiresAt || '');
  if (!expiresAt) return tr('有效期 ') + Math.round(ttl) + tr(' 秒');
  const ms = Date.parse(expiresAt);
  if (!Number.isFinite(ms)) return tr('有效期 ') + Math.round(ttl) + tr(' 秒');
  const leftSec = Math.max(0, Math.round((ms - (nowMs || Date.now())) / 1000));
  if (leftSec <= 0) return tr('已过期（需重新审批）');
  const en = getLocale() === 'en';
  if (leftSec < 60) return tr('还剩 ') + leftSec + (en ? 's' : ' 秒');
  if (leftSec < 3600) return tr('还剩 ') + Math.round(leftSec / 60) + (en ? 'm' : ' 分钟');
  if (leftSec < 86400) return tr('还剩 ') + Math.round(leftSec / 3600) + (en ? 'h' : ' 小时');
  return tr('还剩 ') + Math.round(leftSec / 86400) + (en ? 'd' : ' 天');
}

/** 授权有效期一行（授权账面展示——空词形=零行，不占版面）。 */
export function grantExpiryHtml(row, nowMs) {
  const text = grantExpiryText(row, nowMs);
  if (!text) return '';
  return '<div class="small faint" data-ap-grant-expiry style="margin-top:4px">' +
    '<span class="faint">' + esc(tr('有效期')) + '</span> <b>' + esc(text) + '</b></div>';
}
