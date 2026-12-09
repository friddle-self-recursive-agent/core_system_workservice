/* wf-artifacts.js —— 节点产物锚推导（按 op/executor 语义；2026-12-01 用户令「点击任何节点可以
 * 看到产物」）。全部锚在 wfNodeDocAnchors 里经在册校验后上屏——推导缺席=不显示，不编造。
 *
 * 词形与引擎同源（engineWorkflowPlanName/planDocName/engineInnerDocName/verdictDocBaseName
 * 均在 workflow-parts.js 定义，本模块从那里 import——单向依赖，不反向）。
 */
import {
  engineWorkflowPlanName, engineInnerDocName, innerAgentAnchorDocName, acceptanceDocName, verdictDocBaseName,
} from './workflow-parts.js';
import { chip } from '../render/chips.js';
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

/** #352 inneragent-* 运行时临时产物词形（runtime-artifact-cleanup 30d 范围）——
 * 与正式文档外观一致会误导为永久稿，故上屏时统一挂生命周期 chip。 */
export function isRuntimeArtifact(name) { return /^inneragent-/i.test(String(name || '')); }

/** #352 运行时临时产物生命周期 chip：inneragent-* 给「运行时临时（30d 清理）」；
 * tombstone（已清理）= registry 已无该对象但节点产物引用仍在——给「已过期清理，留痕见 SessionLog」。
 * 正式文档返回空串（不挂标）。tr 缺省=原词（node --test 直测口径）。 */
export function runtimeArtifactChip(name, cleaned = false, tr0) {
  const t = tr0 || tr;
  if (!isRuntimeArtifact(name)) return '';
  return cleaned
    ? chip(t('已过期清理，留痕见 SessionLog'), 'mute')
    : chip(t('运行时临时（30d 清理）'), 'warn');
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
  // #352：此前在此把 wfRunScopedArtifacts(run, objects) 的全量 run 级产物并入**每个**节点，
  // 导致九个节点各挂同一张 inneragent-approval-run<N>（run 级产物机械复制、零信息量）。
  // run 级产物改由 wfRunStepsArtifactsHtml 以「run 级产物」区块**一次**呈现（去重不复读），
  // 节点行只保留该节点自身推导/声明的在册产物。
  return out;
}

/** #374 issue 外链锚单点解析（仓名不再猜）：gh-issue-trigger 父 run 的 involved 词形末段
 * 是 workflow 名（Repository/global/gh-issue-trigger#326 词形）——拿它当仓名拼 GitHub 外链
 * 必 404。解析序（与后端 #367 handlingIssueRepo / traceRepoTrust 单点同思路）：
 * ① 自身 involved Repository 锚——末段 ≠ 本 run workflow 名（去路径基名）才可信（子 run
 *    引擎直派真仓名词形）；
 * ② 末段=workflow 名（timer/触发父 run 词形）=不可信 → 关联账（relations.issues）里任一行
 *    内 involved 锚或服务端已校可信 repo 兜底；
 * ③ 全缺席=返回 null——调用方不渲染外链 chip（显式缺席，不猜仓，零编造）。
 * 纯函数零 DOM，node --test 直测。 */
export function runIssueAnchorOf(run, trace) {
  const r = (trace && trace.run) || run || {};
  const wf = String(r.workflow || r.name || '');
  const base = wf.includes('/') ? wf.slice(wf.lastIndexOf('/') + 1) : wf;
  const RE = /^Repository\/[^/]+\/([^#\s]+)#(\d+)/;
  const trust = (repo) => String(repo || '') !== '' && String(repo) !== base;
  const m = RE.exec(String(r.involved || '').trim());
  if (m && trust(m[1])) return { repo: m[1], number: Number(m[2]), source: 'self' };
  const rel = (trace && trace.relations) || r.relations || {};
  for (const it of (Array.isArray(rel.issues) ? rel.issues : [])) {
    if (!it) continue;
    const m2 = RE.exec(String(it.involved || '').trim());
    if (m2 && trust(m2[1])) return { repo: m2[1], number: Number(m2[2]), source: 'relations' };
    if (trust(it.repo)) return { repo: String(it.repo), number: Number(it.number || it.key) || (m ? Number(m[2]) : 0), source: 'relations' };
  }
  return null;
}

/** 节点**外部产物**（2026-12-01 用户令「点任何节点看产物」）：issue 回评节点的产物在 GitHub
 * 上——仓名经 #374 runIssueAnchorOf 单点解析（子链锚优先，禁 involved 末段当仓名）；
 * 无可靠锚=空（不编造外链——timer 父 run 词形末段是 workflow 名，拼了必 404）。 */
export function wfNodeExternalArtifacts(run, node) {
  const op = String((node && node.op) || '').toLowerCase();
  const name = String((node && node.name) || '').toLowerCase();
  if (!/feedback|comment|issue/.test(op) && !/feedback|comment|issue/.test(name)) return [];
  const anchor = runIssueAnchorOf(run);
  if (!anchor) return [];
  return [{ kind: 'GitHub', label: 'issue #' + anchor.number + ' 回评（外链）',
    url: 'https://github.com/friddle-self-recursive-agent/' + anchor.repo + '/issues/' + anchor.number }];
}
