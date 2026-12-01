/* wf-artifacts.js —— 节点产物锚推导（按 op/executor 语义；2026-12-01 用户令「点击任何节点可以
 * 看到产物」）。全部锚在 wfNodeDocAnchors 里经在册校验后上屏——推导缺席=不显示，不编造。
 *
 * 词形与引擎同源（engineWorkflowPlanName/planDocName/engineInnerDocName/verdictDocBaseName
 * 均在 workflow-parts.js 定义，本模块从那里 import——单向依赖，不反向）。
 */
import {
  engineWorkflowPlanName, engineInnerDocName, acceptanceDocName, verdictDocBaseName,
} from './workflow-parts.js';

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
