/* wf-artifacts.js —— 节点产物锚推导（按 op/executor 语义；2026-12-01 用户令「点击任何节点可以
 * 看到产物」）。全部锚在 wfNodeDocAnchors 里经在册校验后上屏——推导缺席=不显示，不编造。
 *
 * 词形与引擎同源（engineWorkflowPlanName/planDocName/engineInnerDocName/verdictDocBaseName
 * 均在 workflow-parts.js 定义，本模块从那里 import——单向依赖，不反向）。
 */
import {
  engineWorkflowPlanName, engineInnerDocName, innerAgentAnchorDocName, acceptanceDocName, verdictDocBaseName,
} from './workflow-parts.js';
import { t as tr } from '../core/i18n.js';

/** 单节点产物锚（返回 [kind, name] 对；未知语义=空数组）。 */
export function wfArtifactsByOp(run, node) {
  const out = [];
  const runNo = Number(run && (run.run != null ? run.run : (run.no != null ? run.no : 0))) || 0;
  const wfName = String((run && (run.workflow || run.name)) || '');
  const phase = String((node && node.phase) || '');
  const nodeName = String((node && node.name) || '').trim();
  const op = String((node && node.op) || '').toLowerCase();
  const unit = String((node && node.unit) || (node && node.executor) || '').toLowerCase();
  const lowName = nodeName.toLowerCase();

  if (/judge|merge/.test(op) || /fanout/.test(op) || /fanout/.test(unit)) {
    out.push(['WorkflowPlan', engineWorkflowPlanName(runNo)]);
  }
  if (/apply/.test(op)) {
    out.push(['DocumentDiff', engineInnerDocName(nodeName, runNo)]);
    const inv = String((run && run.involved) || '').trim();
    if (inv) out.push(['DocumentDiff', innerAgentAnchorDocName(nodeName, inv)]); // #273 落稿真值词形
    if (/approval|verdict/.test(op)) out.push(['DocumentDiff', 'inneragent-approval-run' + runNo]);
  }
  if (/verify|accept/.test(op) || /verify|accept/.test(lowName)) {
    out.push(['AcceptanceDoc', acceptanceDocName(wfName, runNo)]);
  }
  if (/feedback|comment/.test(op) || /feedback/.test(lowName) || /^feedback$/i.test(phase)) {
    out.push(['DocumentDiff', verdictDocBaseName(wfName) + '-run' + runNo]);
  }
  return out;
}

/** run 作用域产物扫描（2026-12-01 用户令「点节点看产物」兜底，数据驱动不猜命名）：
 * 从在册对象里挑出**名字带本 run 序号**的条目（-run<N> / -r<N> 两种引擎词形），
 * 挂到当前相位节点上。空=该 run 无存档产物（诚实空态，不编造）。 */
export function wfRunScopedArtifacts(run, objects) {
  const runNo = Number(run && (run.run != null ? run.run : (run.no != null ? run.no : 0))) || 0;
  if (!runNo || !Array.isArray(objects)) return [];
  const re = new RegExp('(?:-run|-r)' + runNo + '(?:$|[^0-9])');
  return objects
    .filter((o) => o && re.test(String(o.name || '')))
    .map((o) => [String(o.kind), String(o.scope || 'global'), String(o.name)]);
}

/** 在册校验 + 本 run 产物兜底（2026-12-01 用户令「点节点看产物」）：推导锚先经在册过滤，
 * 再并入「名字带本 run 序号」的在册对象——两路都只上真产物，缺席不显示。
 * #273 前缀锚匹配：推导锚（inneragent-* 词形）精确 miss 时，接受「锚名 + '-' + 后缀」的在册
 * 对象——覆盖 doc-apply 计划项稿 inneragent-<node>-<anchorSlug>-<slugKey(item.Key)>（itemKey
 * 前端不可推导）；仍只上真在册对象，不编造。 */
export function artifactsInRegistry(anchors, run, objects) {
  const list = Array.isArray(anchors) ? anchors.slice() : [];
  if (!Array.isArray(objects)) return list;
  const exact = (d) => objects.some((r) => r && String(r.kind) === String(d.kind) &&
    String(r.scope || 'global') === String(d.scope || 'global') && String(r.name) === String(d.name));
  // 前缀兜底仅对「推导」锚 + inneragent- 词形开放（声明 refs 不外扩，防误挂）；
  // 命中=上**真在册对象**（锚名+'-'+后缀），推导词形本身不在册不上屏。
  const prefixHits = (d) => (d.from === tr('推导') && /^inneragent-/.test(String(d.name)))
    ? objects.filter((r) => r && String(r.kind) === String(d.kind) &&
      String(r.scope || 'global') === String(d.scope || 'global') &&
      String(r.name).startsWith(String(d.name) + '-'))
    : [];
  const out = [];
  for (const d of list) {
    if (exact(d)) { out.push(d); continue; }
    for (const r of prefixHits(d)) {
      const hit = { kind: String(r.kind), scope: String(r.scope || 'global'), name: String(r.name), from: d.from };
      if (!out.some((x) => x.kind === hit.kind && x.name === hit.name)) out.push(hit);
    }
  }
  for (const [kind, scope, name] of wfRunScopedArtifacts(run, objects)) {
    if (!out.some((a) => a.kind === kind && a.name === name)) out.push({ kind, scope, name, from: '本 run 产物' });
  }
  return out;
}

/** 节点**外部产物**（2026-12-01 用户令「点任何节点看产物」）：issue 回评节点的产物在 GitHub
 * 上——按 run.involved 的 Repository/global/<repo>#<n> 拼公开链接；无 issue 锚=空（不编造）。 */
export function wfNodeExternalArtifacts(run, node) {
  const op = String((node && node.op) || '').toLowerCase();
  const name = String((node && node.name) || '').toLowerCase();
  if (!/feedback|comment|issue/.test(op) && !/feedback|comment|issue/.test(name)) return [];
  const inv = String((run && run.involved) || '');
  const m = /Repository\/global\/([^#\s]+)#(\d+)/.exec(inv);
  if (!m) return [];
  const repo = m[1], no = m[2];
  return [{ kind: 'GitHub', label: 'issue #' + no + ' 回评（外链）',
    url: 'https://github.com/friddle-self-recursive-agent/' + repo + '/issues/' + no }];
}
