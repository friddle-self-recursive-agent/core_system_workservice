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
    case 'reference': return tr('参考');
    case 'disabled': return tr('已停用');
    default: return tr('生效');
  }
}

export function docStatusTitle(status) {
  switch (status) {
    case 'draft': return tr('草稿：存在待生效的唯一候选版本');
    case 'reference': return tr('参考：仅作参考，不触发系统同步');
    case 'disabled': return tr('已停用：不进入搜索与目录，直链仍可读');
    default: return tr('生效：参与系统同步与验收依据');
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
  return chip(label, cls, true, 'data-dd-status="' + esc(status) + '" title="' + esc(docStatusTitle(status)) + '"');
}

const DOC_TYPE_LABELS = {
  Goal: '系统目标', Desc: '功能文档', Rule: '规则', WorkflowDesign: '工作流设计',
  Metrics: '指标设计', DataDesign: '数据设计', DataMetrics: '数据指标', Auth: '授权设计',
  DeployDesign: '部署规范', CodeDesign: '架构设计', ImplDoc: '实现文档', VerifyDoc: '验证文档',
  InternalAcceptance: '功能验收（内）', ExternalAcceptance: '功能验收（外）', UIAcceptance: '界面验收',
  ReferenceDoc: '参考资料', SkillDoc: '技巧文档', EnvironmentDoc: '环境文档', NotesDoc: '注意事项',
  DevDetailsDoc: '开发细节', Runbook: '运维手册', Requirements: '需求归档', Memory: '记忆条目',
  StateModel: '状态模型', Finance: '财务设计', DesignDoc: '设计文档', OpsProtocol: '接口协议',
  AttentionReport: '关注报告', DriftReport: '偏差报告', DocumentDiff: '文档差异', WorkflowPlan: '工作计划',
  PlanDoc: '计划文档', SessionLog: '会话日志', BugDoc: '缺陷文档', BugReport: '缺陷报告',
  CodeDiffReport: '代码差异报告', VerifyReport: '验证报告', AcceptanceDoc: '验收报告',
};

const REFERENCE_DOC_TYPES = new Set(['ReferenceDoc', 'SkillDoc', 'EnvironmentDoc', 'Runbook']);
const AUXILIARY_DOC_TYPES = new Set([
  'NotesDoc', 'DevDetailsDoc', 'Memory', 'AttentionReport', 'DriftReport', 'DocumentDiff', 'WorkflowPlan',
  'PlanDoc', 'SessionLog', 'BugDoc', 'BugReport', 'CodeDiffReport', 'VerifyReport', 'AcceptanceDoc',
]);

export function docTypeLabel(type) {
  const key = String(type || '').trim();
  if (!key) return '';
  return DOC_TYPE_LABELS[key] || key;
}

/** 文档类型徽标：人话名称 + 原始类型名（未知类型回退原名，不编造）。 */
export function docTypeBadge(doc) {
  const type = String(typeof doc === 'string' ? doc : doc?.docType || '').trim();
  if (!type) return '';
  const label = docTypeLabel(type);
  const attrs = 'data-dd-doctype="' + esc(type) + '" title="' + esc(tr('文档类型') + ' ' + type) + '"';
  if (label === type) return chip(type, 'mute', true, attrs);
  return chip(label, 'mute', true, attrs) +
    '<span class="chip mute tiny mono doc-type-id" data-dd-doctype-id="' + esc(type) + '" title="' + esc(type) + '">' + esc(type) + '</span>';
}

export function docRoleOf(doc) {
  const explicit = String(doc?.docRole || doc?.role || '').toLowerCase();
  if (['rule', 'reference', 'auxiliary'].includes(explicit)) return explicit;
  const type = String(doc?.docType || '');
  if (!type) return '';
  if (REFERENCE_DOC_TYPES.has(type)) return 'reference';
  if (AUXILIARY_DOC_TYPES.has(type)) return 'auxiliary';
  return 'rule';
}

export function docRoleLabel(role) {
  switch (role) {
    case 'rule': return tr('规则必须');
    case 'auxiliary': return tr('辅助');
    case 'reference': return tr('参考');
    default: return '';
  }
}

/** 类型约束徽标：规则必须 / 参考 / 辅助。参考状态已由状态徽标表达时不再重复。 */
export function docRoleBadge(doc) {
  const role = docRoleOf(doc);
  if (!role) return '';
  if (role === 'reference' && docStatusOf(doc) === 'reference') return '';
  const label = docRoleLabel(role);
  const cls = role === 'rule' ? 'ok' : 'mute';
  return chip(label, cls, true, 'data-dd-role="' + esc(role) + '" title="' + esc(tr('文档类型约束') + ' ' + label) + '"');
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
  const chips = [
    docStatusBadge(doc),
    docTypeBadge(doc),
    docRoleBadge(doc),
    docStatusOf(doc) === 'draft' ? draftVersionBadge(doc) : '',
    docVersionBadge(doc),
    doc.docScope ? docScopeBadge(doc) : '',
    doc.environments?.length ? docEnvironmentBadges(doc) : '',
  ].filter(Boolean);
  return chips.join(' ');
}
