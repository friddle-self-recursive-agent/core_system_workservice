/* workflow-manage.js —— #114 workflow 生效态/可删性/Apply 词面（纯函数零 DOM）。
 * R-ENG-7 行数红线拆分件：从 workflow-parts.js 原样搬移（零语义变化）；单向依赖
 * parts → 本模块 → spec（经 workflow-config 门面），workflows.js 详情页消费。
 * 口径锚：spec.enabled 缺席=启用（enabled.go `(=true)` 同源）；undeletable=内置保护；
 * Apply=rawYaml 原文 + face rv 乐观锁（页上 Apply 同闸门零旁路）。 */

import { t as tr } from '../core/i18n.js';

/* ── #114 workflow 生效态/可删性/Apply 词面（纯函数——node 直测口径） ── */

/** spec.enabled 生效值（声明缺席=缺省启用——enabled.go `(=true)` 同口径）。
 * 读行投影键优先（wf.effective.enabled），缺席回退 spec.enabled；两者皆缺席=true。 */
export function wfEnabledOf(wf) {
  const eff = wf && wf.effective;
  if (eff && typeof eff === 'object' && typeof eff.enabled === 'boolean') return eff.enabled;
  const spec = wf && wf.spec && typeof wf.spec === 'object' ? wf.spec : {};
  if (typeof spec.enabled === 'boolean') return spec.enabled;
  return true;
}

/** 可删性词面（声明驱动零硬编码）：undeletable=true → {deletable:false, reason}；
 * 其余 {deletable:true, reason:''}。 */
export function wfDeleteGuardOf(wf) {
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
