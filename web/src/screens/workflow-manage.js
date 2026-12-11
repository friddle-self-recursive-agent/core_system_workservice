/* workflow-manage.js —— #114 workflow 生效态/可删性/Apply 词面（纯函数零 DOM）。
 * R-ENG-7 行数红线拆分件：从 workflow-parts.js 原样搬移（零语义变化）；单向依赖
 * parts → 本模块 → spec（经 workflow-config 门面），workflows.js 详情页消费。
 * 口径锚：spec.enabled 缺席=启用（enabled.go `(=true)` 同源）；undeletable=内置保护；
 * Apply=rawYaml 原文 + face rv 乐观锁（页上 Apply 同闸门零旁路）。 */

import { t as tr } from '../core/i18n.js';

/* ── #114 workflow 生效态/可删性/Apply 词面（纯函数——node 直测口径） ── */

/** spec.enabled 生效值（声明缺席=缺省启用——enabled.go `(=true)` 同口径）。
 * #473 同源劈叉收口：读行投影键优先（wf.effective.enabled=系统层 override），缺席回退
 * objects[] 里 global 本体行的 enabled 声明（聚合面 effective 仅系统 override 非空——
 * global-only 文档的 enabled=false 此前从未被读到，chip 显示成「启用」），再回退
 * spec.enabled；显式声明缺席=true。 */
export function wfEnabledOf(wf) {
  const eff = wf && wf.effective;
  if (eff && typeof eff === 'object' && typeof eff.enabled === 'boolean') return eff.enabled;
  const objs = Array.isArray(wf && wf.objects) ? wf.objects : [];
  const declared = objs.filter((o) => o && typeof o === 'object' && typeof o.enabled === 'boolean');
  const sys = declared
    .filter((o) => { const s = String(o.scope || ''); return s !== '' && s !== 'global'; })
    .sort((a, b) => String(a.scope).localeCompare(String(b.scope)))[0];
  if (sys) return sys.enabled; // 系统层显式 override（字典序首个——enabled.go EnabledOf 同 precedence）
  const glob = declared.find((o) => String(o.scope || '') === 'global');
  if (glob) return glob.enabled;
  const spec = wf && wf.spec && typeof wf.spec === 'object' ? wf.spec : {};
  if (typeof spec.enabled === 'boolean') return spec.enabled;
  return true;
}

/** 可删性词面（声明驱动零硬编码）：undeletable=true → {deletable:false, reason}；
 * 其余 {deletable:true, reason:''}。 */
/** 历史名（2026-12-02 实证）：/v1/workflows 会并进「只出现在 run/service 历史里的名字」
 * （specSource 空、无 object）——它们不是对象，删除必然 404「对象不存在」。
 * 判据：无 specSource 且无 objects = historyOnly（只读历史，不提供删除/编辑/停用）。 */
export function wfHistoryOnlyOf(wf) {
  /* 缺键不臆断：/v1/workflows 行恒带 specSource 键（builtin/object/空串三态），
   * 而合成 fixture / 极简载荷可以整键缺席——那时按「未知来源」处理，不判历史名
   * （否则 null/裸 name 会被误判成不可删，wfDeleteGuardOf 的缺省可删语义被反转）。 */
  if (!wf || typeof wf !== 'object') return false;
  if (!Object.prototype.hasOwnProperty.call(wf, 'specSource')) return false;
  const src = String(wf.specSource || '');
  const objs = wf.objects || [];
  return src === '' && (!Array.isArray(objs) || objs.length === 0);
}

export function wfDeleteGuardOf(wf) {
  if (wfHistoryOnlyOf(wf)) {
    return { deletable: false, reason: tr('历史名称（只出现在运行记录里，没有对象定义，不可删除——只能清运行记录）') };
  }
  const undeletable = !!(wf && (wf.undeletable === true ||
    (wf.spec && wf.spec.undeletable === true) ||
    (wf.config && wf.config.undeletable === true)));
  if (undeletable) return { deletable: false, reason: tr('内置核心工作流不可删除（undeletable 声明）') };
  return { deletable: true, reason: '' };
}

/** 在途 run 告警词（suspended/running 现值——零编造，终态不计）。 */
export function wfActiveRunsOf(runs) {
  return (Array.isArray(runs) ? runs : []).filter((r) => {
    const st = String((r && (r.status || r.state)) || '').toLowerCase();
    return st === 'suspended' || st === 'running';
  });
}

/** workflow Apply 载荷（rawYaml 原文 + face rv 乐观锁——与页上 Apply 同闸门零旁路）。 */
export function wfApplyPayloadOf(wf, usedName, yamlText) {
  const scope = String((wf && (wf.primaryScope || wf.scope)) || 'global');
  const rv = Number(wf && (wf.primaryRv != null ? wf.primaryRv : (wf.resourceVersion || 0))) || 0;
  return {
    kind: 'Workflow', scope, name: String(usedName || ''),
    resourceVersion: rv, content: String(yamlText == null ? '' : yamlText),
    fieldManager: 'console:workflow-page', reasonRef: 'workflow-page-yaml:' + String(usedName || ''),
  };
}
