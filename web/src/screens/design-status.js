/* design-status.js —— 设计文档统一状态/版本徽标（后端状态驱动，不在前端猜测）。
 *
 * 后端状态模型（internal/docstatus）：status 取 active | draft | reference | disabled，
 * effectiveStatus 是当前生效状态，draft 标记唯一待生效草稿。显示优先级由后端计算：
 * disabled > draft > reference > active。徽标复用控制台共享 chip 组件（无裸色值）。
 */
import { chip } from '../render/chips.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

const STATUSES = ['active', 'draft', 'reference', 'disabled'];

/** 文档状态（优先后端 status；兼容旧响应按 disabled/referenceOnly/draft 推导）。 */
export function docStatusOf(doc) {
  const s = String(doc?.status || '').toLowerCase();
  if (STATUSES.includes(s)) return s;
  if (doc?.disabled) return 'disabled';
  if (doc?.draft) return 'draft';
  if (doc?.referenceOnly) return 'reference';
  return 'active';
}

export function docBaseStatusOf(doc) {
  const s = String(doc?.baseStatus || '').toLowerCase();
  if (s === 'reference' || s === 'active') return s;
  return docEffectiveStatusOf(doc) === 'reference' ? 'reference' : doc?.referenceOnly ? 'reference' : 'active';
}

export function docEffectiveStatusOf(doc) {
  const s = String(doc?.effectiveStatus || '').toLowerCase();
  if (['active', 'reference', 'disabled'].includes(s)) return s;
  if (doc?.disabled) return 'disabled';
  if (doc?.referenceOnly) return 'reference';
  return 'active';
}

export function docStatusLabel(status) {
  switch (status) {
    case 'draft': return tr('草稿');
    case 'reference': return tr('参考 · 不触发同步');
    case 'disabled': return tr('已停用');
    default: return tr('生效');
  }
}

export function docStatusClass(status) {
  switch (status) {
    case 'active': return 'ok';
    case 'draft': return 'warn';
    case 'reference': return 'acc';
    default: return 'mute';
  }
}

/** 状态徽标（可见文字 + 语义色，均为共享 chip 组件）。 */
export function docStatusBadge(doc) {
  const status = docStatusOf(doc);
  const label = docStatusLabel(status);
  const cls = docStatusClass(status);
  return chip(label, cls, true, 'data-dd-status="' + esc(status) + '" title="' + esc(label) + '"');
}

/** 版本徽标（HEAD blob / 生效版本；无版本时诚实缺席）。 */
export function docVersionBadge(doc) {
  const version = String(doc?.version || doc?.sha || '').trim();
  if (!version) return '';
  const short = version.slice(0, 8);
  return '<span class="chip tiny mute mono" data-dd-version title="' + esc(tr('生效版本') + ' ' + version) + '">v' +
    esc(short) + '</span>';
}

/** 草稿版本徽标（唯一待生效草稿，显示其修订时间/基线）。 */
export function draftVersionBadge(doc) {
  if (!doc?.draft && docStatusOf(doc) !== 'draft') return '';
  const at = String(doc?.draftUpdatedAt || '').trim();
  const tip = at ? tr('待生效草稿') + ' · ' + at : tr('待生效草稿');
  return '<span class="chip tiny warn" data-dd-draft-version title="' + esc(tip) + '">' + esc(tr('草稿版本')) + '</span>';
}

/** 环境关联徽标（environment/environments 元数据）。 */
export function docEnvironmentBadges(doc) {
  const list = Array.isArray(doc?.environments) ? doc.environments : [];
  if (!list.length) return '';
  return '<span data-dd-environments>' + list.map(env =>
    '<span class="chip tiny mute" title="' + esc(tr('环境') + ' ' + env) + '">' + esc(tr('环境') + ' ' + env) + '</span>').join(' ') + '</span>';
}

/** 文档范围元数据（独立于状态/版本；例如 devops 参考资料范围）。 */
export function docScopeBadge(doc) {
  const scope = String(doc?.docScope || '').trim();
  if (!scope) return '';
  return '<span class="chip tiny mute" data-dd-docscope title="' + esc(tr('文档范围') + ' ' + scope) + '">' +
    esc(tr('范围') + ' ' + scope) + '</span>';
}

/** 一行组合徽标（列表/详情/编辑器共用）。 */
export function docStatusChips(doc) {
  return docStatusBadge(doc) + (docStatusOf(doc) === 'draft' ? draftVersionBadge(doc) : '') +
    docVersionBadge(doc) + (doc.docScope ? docScopeBadge(doc) : '') + (doc.environments?.length ? ' ' + docEnvironmentBadges(doc) : '');
}
