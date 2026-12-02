/* workflow-flow-vertical.js —— 「流程步骤」竖排（2026-12-02 用户令「#/wf/<name> 也要改成竖着的」）。
 *
 * 背景：详情页原先用的是横排 SVG 图（wfGraphHtml）——窄栏里要左右拖动才看得全，和 R-UX-11
 * 的 TB（自上而下）主轴也不一致；运行页早就是竖的，两个页面读法不统一。
 *
 * 做法：同一份声明（spec.phases + spec.transitions）画成自上而下的竖列，节点行之间插出边行：
 *   ↓ advance            前进到下一相位
 *   ↳ on=<条件> → <目标>   条件出口（分支）
 *   ↺ on=<条件> → <目标>   回边（目标在当前位置之前）
 *   ⤵ → <目标>（终态）     出链到终态词（不生成节点，只在边行标注）
 * 纯函数、零 DOM、零几何计算——不依赖原 SVG 的层化/避让逻辑，窄栏/移动端都能读。
 * 声明缺 phases/transitions 时退回线性相位链（诚实降级，不编造分叉）。
 */
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { loadYaml } from '../render/md.js';

/** 终态词（不占链上节点位——与 workflow-spec 的 WF_TERMINAL_STATUS 同口径）。 */
const TERMINAL = new Set(['failed', 'done', 'converged', 'canceled', 'cancelled']);

/** 声明解析：phases/transitions 双读（rawYaml 不可解析=空）。 */
function declOf(wf) {
  const raw = String((wf && wf.rawYaml) || '');
  if (!raw) return { phases: [], transitions: [] };
  try {
    const doc = loadYaml(raw) || {};
    const spec = (doc && doc.spec) || {};
    return {
      phases: Array.isArray(spec.phases) ? spec.phases : [],
      transitions: Array.isArray(spec.transitions) ? spec.transitions : [],
    };
  } catch {
    return { phases: [], transitions: [] };
  }
}

/** 节点归一：字符串相位=名与相位同名；对象取 name/phase/unit/entryEvents。 */
function nodesOf(phases, wfPhases) {
  const out = [];
  const seen = new Set();
  const push = (name, phase, unit, entry, title) => {
    const ph = String(phase || name || '');
    if (!ph || TERMINAL.has(ph.toLowerCase())) return;
    let key = String(name || ph);
    while (seen.has(key)) key = key + '·';
    seen.add(key);
    out.push({ key, name: String(name || ph), phase: ph, unit: String(unit || 'connectops'), entry: !!entry, title: String(title || '') });
  };
  if (Array.isArray(phases) && phases.length) {
    phases.forEach((n) => {
      if (typeof n === 'string') push(n, n, 'connectops', false, '');
      else if (n && (n.phase || n.name)) {
        push(n.name || n.phase, n.phase || n.name, n.unit, Array.isArray(n.entryEvents) && n.entryEvents.length > 0, n.title);
      }
    });
    return out;
  }
  // 降级：只有 phases 名（无对象声明）时按名字线性排
  (Array.isArray(wfPhases) ? wfPhases : []).forEach((p) => push(p, p, 'connectops', false, ''));
  return out;
}

/** 竖排 HTML（wf=workflow 行：rawYaml/phases/runs）。 */
export function wfFlowVerticalHtml(wf) {
  const { phases, transitions } = declOf(wf);
  const nodes = nodesOf(phases, (wf && wf.phases) || []);
  if (!nodes.length) {
    return '<div class="small faint">' + esc(tr('该 workflow 未声明相位链（spec.phases 缺席）——流程步骤无从展示。')) + '</div>';
  }
  const idxOf = new Map(nodes.map((n, i) => [n.phase, i]));
  const esc2 = (v) => esc(String(v == null ? '' : v));
  const unitLabel = (u) => (u === 'gate' ? tr('控制节点') : u === 'agent' ? tr('agent 节点') : u === 'side' ? tr('侧轨') : u);

  let entryNo = 0;
  const rows = [];
  nodes.forEach((n, i) => {
    if (n.entry) entryNo += 1;
    rows.push(
      '<div class="wfv-node" data-wf-node="' + esc2(n.name) + '" data-graph-node="' + esc2(n.name) + '"' +
      (n.title ? ' title="' + esc2(n.title) + '"' : '') + '>' +
      '<span class="wfv-seq">' + (i + 1) + '.</span>' +
      '<span class="wfv-dot"></span>' +
      '<span class="wfv-name mono">' + esc2(n.name) + '</span>' +
      '<span class="chip tiny ' + (n.unit === 'gate' ? 'warn' : n.unit === 'agent' ? 'acc' : 'mute') + '">' + esc2(unitLabel(n.unit)) + '</span>' +
      (n.entry ? '<span class="chip acc tiny">' + esc2(tr('入口') + entryNo) + '</span>' : '') +
      (n.phase !== n.name ? '<span class="wfv-phase faint small">' + esc2(n.phase) + '</span>' : '') +
      '</div>');

    /* 出边只挂在「该相位的最后一个节点」下：同相位多节点（如 entry 节点+batch-judge 同处
     * 一条相位线）不重复画同一组箭头。目标优先显示节点名（verticals 读的是节点，不是相位词）。 */
    const lastOfPhase = nodes.map((x) => x.phase).lastIndexOf(n.phase) === i;
    const outs = lastOfPhase
      ? (Array.isArray(transitions) ? transitions : []).filter((t) => t && String(t.from) === n.phase)
      : [];
    outs.forEach((t) => {
      const on = String(t.on || 'advance');
      const to = String(t.to || '');
      if (!to) return;
      const terminal = TERMINAL.has(to.toLowerCase());
      const toIdx = idxOf.has(to) ? idxOf.get(to) : -1;
      const back = toIdx >= 0 && toIdx <= i;
      const arrow = terminal ? '⤵' : back ? '↺' : on === 'advance' ? '↓' : '↳';
      const kind = terminal ? tr('终态出口') : back ? tr('回边') : on === 'advance' ? tr('下一步') : tr('条件出口');
      const targetNode = toIdx >= 0 ? nodes[toIdx] : null;
      const target = targetNode
        ? esc2(targetNode.name) + (targetNode.phase !== targetNode.name ? ' <span class="faint">(' + esc2(targetNode.phase) + ')</span>' : '')
        : esc2(to);
      rows.push(
        '<div class="wfv-edge' + (back ? ' back' : '') + (terminal ? ' term' : '') + '">' +
        '<span class="wfv-arrow">' + arrow + '</span>' +
        '<span class="wfv-on mono">' + esc2(on) + '</span>' +
        '<span class="wfv-to">→ ' + target + '</span>' +
        '<span class="wfv-kind faint small">' + esc2(kind) + '</span>' +
        '</div>');
    });
  });

  return '<div class="wfv">' + rows.join('') + '</div>' +
    '<div class="small faint" style="margin-top:6px">' +
    esc(tr('自上而下读：每节点下方的箭头=该相位的出边（↓ 顺序前进 / ↳ 条件分支 / ↺ 回边 / ⤵ 终态出口）。')) +
    '</div>';
}
