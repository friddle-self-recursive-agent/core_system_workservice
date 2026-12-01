/* run-canvas.js —— #147 run 详情单画布工作台（节点 + 产物文件 + 状态一画布）。
 *
 * 设计纪律（对齐 #80 / #108 / #146 / #142 / #143）：
 *  ① 一张画布装下整个 run：节点=紧凑卡（相位名 + 状态灯 + 在册产物文件 chip），
 *     边沿用 #108 wfgEdgeKind 分型（advance/judge/loop/fanout），状态色随 run 现势。
 *  ② 滚轮以指针为中心缩放、空白处拖拽平移、双击/按钮 fit 一屏、右上角缩放比例、
 *     触控板（wheel/ctrlKey pinch）兼容——全部只改 transform，不重排 DOM。
 *  ③ 点节点=三层报告抽屉（runScreen 复用 wfNodeDrawerHtml）；节点文件 chip 点击直达
 *     doc/<kind>/<scope>/<name>， chip 只挂真实在册产物（wfNodeDocAnchorsInRegistry）。
 *  ④ 性能与降级：视口外节点简化（隐藏产物 chip）；prefers-reduced-motion 禁动画；
 *     「列表视图」逐节点可达（aria 可达，无鼠标环境兜底）；画布默认、列表可切。
 *
 * 纯函数（model/html）与 DOM 接线（bind）分离，便于 node:test 机械直测。 */

import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { wfNodesByPhase, wfNodeDocAnchorsInRegistry, wfAttention, isTerminalRun } from './workflow-parts.js';
import { wfgEdgeKind } from './wf-edge-kind.js';

export const RC_NODE_W = 172;
export const RC_NODE_H = 68;
export const RC_PAD_X = 40;
export const RC_PAD_Y = 40;
export const RC_COL_GAP = 92;
export const RC_ROW_GAP = 14;
// 纵向相位步距（TB 主向：相位间留出箭头与标签空间；2026-12-01 用户令改竖排）。
export const RC_STEP_GAP = 58;
export const RC_MIN_SCALE = 0.2;
export const RC_MAX_SCALE = 2.5;

/** #108 五型收敛到验收要求的四型：entry≈advance、join≈fanout（视觉同源，不回写声明）。 */
export function rcEdgeKind(on, fromLevel, toLevel) {
  const k = wfgEdgeKind({ on }, fromLevel, toLevel, 'node');
  if (k.kind === 'entry') return 'advance';
  if (k.kind === 'join') return 'fanout';
  return ['advance', 'judge', 'loop', 'fanout'].includes(k.kind) ? k.kind : 'advance';
}

/** 节点现势：done=已走过 / active=在跑 / pending=挂起待走 / terminal=终态。
 *  终态 run 无「正在发生」；attention 命中=warn 警示色（不伪造新状态）。 */
export function rcNodeStatus(run, node, links, idx, total) {
  if (isTerminalRun(run && run.status) && String(node.phase || '') === String((run && run.phase) || '')) return 'terminal';
  if (String(node.phase || '') === String((run && run.phase) || '') && !isTerminalRun(run && run.status)) return 'active';
  if (links && links.hit instanceof Set && links.hit.has(node.key)) return 'done';
  if (idx === total - 1 && isTerminalRun(run && run.status)) return 'terminal';
  return 'pending';
}

/** 画布模型（纯函数）：相位分组→列、组内节点→行，确定性布局；边取相邻声明节点，
 *  on 词形由 transitions（wf 声明优先、run 随行兜底）同相位对命中，缺席=advance（诚实降级）。 */
export function runCanvasModel(run, nodes, links, objects, opts = {}) {
  const rows = Array.isArray(nodes) ? nodes : [];
  const groups = wfNodesByPhase(rows);
  const trans = Array.isArray(opts.transitions) ? opts.transitions
    : (Array.isArray(run && run.transitions) ? run.transitions : []);
  const placed = [];
  groups.forEach((g, gi) => {
    g.nodes.forEach((n, ni) => {
      const status = rcNodeStatus(run, n, links, placed.length, rows.length);
      const docs = wfNodeDocAnchorsInRegistry(run, n, objects);
      // 2026-12-01 用户令「流程图从横改成竖」：相位=行（y 轴主向，自上而下读），
      // 同相位多节点横向并排（一般单节点）——长相位名不再被横向挤断。
      placed.push({
        key: n.key, name: n.name, phase: n.phase, title: n.title, unit: n.unit,
        x: RC_PAD_X + ni * (RC_NODE_W + RC_COL_GAP),
        y: RC_PAD_Y + gi * (RC_NODE_H + RC_STEP_GAP),
        status, warn: Boolean(wfAttention(run) && (status === 'active' || status === 'done')),
        docs: docs.map((d) => ({
          kind: d.kind, scope: d.scope, name: d.name, from: d.from,
          go: 'doc/' + encodeURIComponent(d.kind) + '/' + encodeURIComponent(d.scope) + '/' + encodeURIComponent(d.name),
        })),
      });
    });
  });
  const edges = [];
  for (let i = 0; i < placed.length - 1; i++) {
    const a = placed[i]; const b = placed[i + 1];
    const t = trans.find((x) => x && String(x.from) === String(a.phase) && String(x.to) === String(b.phase));
    const on = t ? String(t.on || 'advance') : 'advance';
    const kind = rcEdgeKind(on, i, i + 1);
    const sameGroup = a.phase === b.phase;
    // 纵向主向：组间连接从 a 底中 → b 顶中；组内（同相位并排）横向细线。
    const x1 = sameGroup ? a.x + RC_NODE_W : a.x + RC_NODE_W / 2;
    const y1 = sameGroup ? a.y + RC_NODE_H / 2 : a.y + RC_NODE_H;
    const x2 = sameGroup ? b.x : b.x + RC_NODE_W / 2;
    const y2 = sameGroup ? b.y + RC_NODE_H / 2 : b.y;
    edges.push({ from: a.key, to: b.key, on, kind, x1, y1, x2, y2, sameGroup,
      taken: (a.status === 'done' || a.status === 'terminal') && (b.status !== 'pending') });
  }
  const maxCols = groups.reduce((m, g) => Math.max(m, g.nodes.length), 0) || 1;
  const bounds = {
    w: RC_PAD_X * 2 + maxCols * RC_NODE_W + Math.max(0, maxCols - 1) * RC_COL_GAP,
    h: RC_PAD_Y * 2 + Math.max(1, groups.length) * RC_NODE_H + Math.max(0, groups.length - 1) * RC_STEP_GAP,
  };
  return { nodes: placed, edges, bounds, groups: groups.map((g) => g.phase) };
}

/** 边 path（SVG）——loop 走底部独立通道，其余走 S 曲线；同组节点走竖直细线。 */
export function rcEdgePath(e) {
  if (e.sameGroup) return 'M ' + e.x1 + ' ' + e.y1 + ' L ' + e.x2 + ' ' + e.y2;
  if (e.kind === 'loop') {
    // 回退边走左侧独立通道（纵向布局下避免与主流向重叠）。
    const dip = Math.min(e.x1, e.x2) - 56;
    return 'M ' + e.x1 + ' ' + e.y1 + ' C ' + dip + ' ' + e.y1 + ', ' + dip + ' ' + e.y2 + ', ' + e.x2 + ' ' + e.y2;
  }
  // 主流向：竖直 S 曲线（自上而下）。
  const dy = Math.max(26, (e.y2 - e.y1) / 2);
  return 'M ' + e.x1 + ' ' + e.y1 + ' C ' + e.x1 + ' ' + (e.y1 + dy) + ', ' + e.x2 + ' ' + (e.y2 - dy) + ', ' + e.x2 + ' ' + e.y2;
}

const RC_STATUS_WORD = { done: '已走过', active: '进行中', pending: '待运行', terminal: '终态' };
const RC_EDGE_WORD = { advance: '推进', judge: '判断', loop: '回退', fanout: '扇出' };
const RC_EDGE_MARK = { advance: '', judge: '⚖ ', loop: '↻ ', fanout: '≫ ' };

/** 节点卡（紧凑：相位名 + 状态灯 + 在册产物 chip）——画布与列表共用 data-rn-node 点击锚。 */
function rcNodeHtml(n, listMode) {
  const docs = n.docs.map((d) => '<a class="rc-doc-chip" data-rc-doc="1" data-go="' + esc(d.go) +
    '" title="' + esc(d.kind + '/' + d.scope + '/' + d.name + (d.from === tr('推导') ? tr('（按相位推导）') : '')) + '"' +
    ' draggable="false">' + esc(trunc(d.kind + '/' + d.name, 24)) + '</a>').join('');
  const cls = 'rc-node rc-st-' + n.status + (n.warn ? ' rc-warn' : '') + (n.status === 'active' ? ' rc-selected' : '');
  const attrs = ' data-rn-node="' + esc(n.key) + '" data-rc-key="' + esc(n.key) + '" role="button" tabindex="0"' +
    ' aria-label="' + esc(n.name + ' · ' + n.phase + ' · ' + tr(RC_STATUS_WORD[n.status] || n.status)) + '"';
  const body = '<div class="rc-node-top"><span class="rc-dot"></span><span class="rc-name mono">' + esc(trunc(n.name, 20)) + '</span>' +
    '<span class="rc-status">' + esc(tr(RC_STATUS_WORD[n.status] || n.status)) + '</span></div>' +
    '<div class="rc-node-phase">' + esc(n.phase) + (n.unit ? ' <span class="rc-unit">' + esc(n.unit) + '</span>' : '') + '</div>' +
    (docs ? '<div class="rc-node-docs">' + docs + '</div>' : '');
  if (listMode) return '<div class="' + cls + ' rc-list-node"' + attrs + '>' + body + '</div>';
  return '<div class="' + cls + '"' + attrs + ' style="left:' + n.x + 'px;top:' + n.y + 'px">' + body + '</div>';
}

/** 画布 HTML（工具栏 + 视口 + world(transform) + 列表兜底）；抽屉由 runScreen 追加在同层。 */
export function runCanvasHtml(model, opts = {}) {
  const m = model || { nodes: [], edges: [], bounds: { w: 1, h: 1 } };
  const edges = m.edges.map((e) => {
    const mark = RC_EDGE_MARK[e.kind] || '';
    const label = e.kind === 'advance' ? '' : esc(mark + trunc(e.on, 12));
    const midX = (e.x1 + e.x2) / 2;
    const midY = e.kind === 'loop' ? Math.max(e.y1, e.y2) + 52 : (e.y1 + e.y2) / 2;
    return '<path class="rc-edge rc-edge-' + e.kind + (e.taken ? ' rc-edge-taken' : '') + '" d="' + rcEdgePath(e) + '"' +
      ' data-rc-edge="' + esc(e.from + '→' + e.to) + '" />' +
      (label ? '<text class="rc-edge-label" x="' + midX + '" y="' + midY + '" text-anchor="middle">' + label + '</text>' : '');
  }).join('');
  const nodes = m.nodes.map((n) => rcNodeHtml(n, false)).join('');
  const list = m.nodes.map((n) => rcNodeHtml(n, true)).join('') ||
    '<div class="small faint">' + esc(tr('该运行未声明节点链——只有当前状态。')) + '</div>';
  return '<div class="rc-workbench" data-rc-root>' +
    '<div class="rc-toolbar">' +
    '<span class="rc-title">' + esc(tr('运行画布')) + '</span>' +
    '<span class="rc-legend">' + Object.keys(RC_EDGE_WORD).map((k) =>
      '<span class="rc-legend-item rc-edge-' + k + '">' + esc(tr(RC_EDGE_WORD[k])) + '</span>').join('') + '</span>' +
    '<span class="rc-actions">' +
    '<button type="button" class="btn btn-ghost sm" data-rc-zoom="in" aria-label="' + esc(tr('放大')) + '">＋</button>' +
    '<button type="button" class="btn btn-ghost sm" data-rc-zoom="out" aria-label="' + esc(tr('缩小')) + '">－</button>' +
    '<button type="button" class="btn btn-ghost sm" data-rc-fit aria-label="' + esc(tr('适应一屏')) + '">' + esc(tr('适应')) + '</button>' +
    '<span class="rc-zoom-label" data-rc-zoom-label aria-live="polite">100%</span>' +
    '<button type="button" class="btn btn-secondary sm" data-rc-view="canvas" aria-pressed="true">' + esc(tr('画布')) + '</button>' +
    '<button type="button" class="btn btn-ghost sm" data-rc-view="list" aria-pressed="false">' + esc(tr('列表')) + '</button>' +
    '</span></div>' +
    '<div class="rc-stage" data-rc-stage tabindex="0" role="application" aria-label="' + esc(tr('运行节点画布：滚轮缩放、拖拽平移、点节点看报告')) + '">' +
    '<div class="rc-world" data-rc-world style="width:' + m.bounds.w + 'px;height:' + m.bounds.h + 'px;transform:translate(0px,0px) scale(1)">' +
    '<svg class="rc-edges" width="' + m.bounds.w + '" height="' + m.bounds.h + '" viewBox="0 0 ' + m.bounds.w + ' ' + m.bounds.h + '" aria-hidden="true">' + edges + '</svg>' +
    nodes + '</div>' +
    '<div class="rc-hint">' + esc(tr('滚轮缩放 · 空白处拖拽平移 · 双击/「适应」回到一屏 · 点节点看报告')) + '</div>' +
    '</div>' +
    '<div class="rc-list" data-rc-list hidden>' + list + '</div>' +
    '</div>';
}

/** DOM 接线：缩放/平移/fit/视图切换/chip 深链/视口外简化。所有监听挂在 root 内，重绘即自然回收。 */
export function bindRunCanvas(root, ctx) {
  if (!root) return () => {};
  const stage = root.querySelector('[data-rc-stage]');
  const world = root.querySelector('[data-rc-world]');
  const label = root.querySelector('[data-rc-zoom-label]');
  const list = root.querySelector('[data-rc-list]');
  if (!stage || !world) return () => {};
  let scale = 1; let tx = 0; let ty = 0;
  let dragging = false; let moved = false; let sx = 0; let sy = 0; let ox = 0; let oy = 0;
  let suppressClick = false;

  const clamp = (v) => Math.min(RC_MAX_SCALE, Math.max(RC_MIN_SCALE, v));
  const apply = () => {
    world.style.transform = 'translate(' + tx + 'px,' + ty + 'px) scale(' + scale + ')';
    if (label) label.textContent = Math.round(scale * 100) + '%';
    // 视口外节点简化（隐藏产物 chip，不卸载 DOM 以保 aria/列表一致）。
    const sw = stage.clientWidth || 1200; const sh = stage.clientHeight || 460;
    const x0 = -tx / scale; const y0 = -ty / scale; const x1 = x0 + sw / scale; const y1 = y0 + sh / scale;
    world.querySelectorAll('.rc-node:not(.rc-list-node)').forEach((n) => {
      const nx = parseFloat(n.style.left) || 0; const ny = parseFloat(n.style.top) || 0;
      const far = (nx + RC_NODE_W < x0 - 60) || (nx > x1 + 60) || (ny + RC_NODE_H < y0 - 60) || (ny > y1 + 60);
      n.classList.toggle('rc-node-far', far);
    });
  };
  const fit = () => {
    const sw = stage.clientWidth || 1200; const sh = stage.clientHeight || 460;
    const bw = parseFloat(world.style.width) || 1; const bh = parseFloat(world.style.height) || 1;
    scale = clamp(Math.min(1, (sw - 48) / bw, (sh - 48) / bh));
    tx = (sw - bw * scale) / 2; ty = (sh - bh * scale) / 2;
    apply();
  };
  const zoomAt = (factor, px, py) => {
    const next = clamp(scale * factor);
    if (next === scale) return;
    tx = px - (px - tx) * (next / scale);
    ty = py - (py - ty) * (next / scale);
    scale = next; apply();
  };

  stage.addEventListener('wheel', (e) => {
    e.preventDefault();
    const rect = stage.getBoundingClientRect();
    const unit = e.deltaMode === 1 ? 16 : (e.deltaMode === 2 ? rect.height : 1);
    const dy = e.deltaY * unit;
    // 触控板 pinch 走 ctrlKey 的 wheel（deltaY 很小）：同一指数映射，手势平滑。
    zoomAt(Math.exp(-dy * (e.ctrlKey ? 0.008 : 0.0018)), e.clientX - rect.left, e.clientY - rect.top);
  }, { passive: false });

  stage.addEventListener('pointerdown', (e) => {
    if (e.button !== 0) return;
    if (e.target.closest('[data-rn-node]') || e.target.closest('[data-rc-doc]') || e.target.closest('button')) return;
    dragging = true; moved = false; sx = e.clientX; sy = e.clientY; ox = tx; oy = ty;
    stage.classList.add('rc-dragging');
    try { stage.setPointerCapture(e.pointerId); } catch { /* 老环境无 capture=退化为 move/up */ }
  });
  stage.addEventListener('pointermove', (e) => {
    if (!dragging) return;
    const dx = e.clientX - sx; const dy = e.clientY - sy;
    if (Math.abs(dx) + Math.abs(dy) > 4) moved = true;
    tx = ox + dx; ty = oy + dy; apply();
  });
  const endDrag = () => {
    if (!dragging) return;
    dragging = false; stage.classList.remove('rc-dragging');
    if (moved) suppressClick = true;
  };
  stage.addEventListener('pointerup', endDrag);
  stage.addEventListener('pointercancel', endDrag);
  // 捕获阶段吃掉拖拽后的误触点击（不阻挡 data-go 正常导航）。
  stage.addEventListener('click', (e) => {
    if (suppressClick) { e.stopPropagation(); e.preventDefault(); suppressClick = false; }
  }, true);
  stage.addEventListener('dblclick', (e) => {
    if (e.target.closest('[data-rn-node]') || e.target.closest('button')) return;
    fit();
  });

  root.querySelectorAll('[data-rc-zoom]').forEach((b) => b.addEventListener('click', () => {
    const rect = stage.getBoundingClientRect();
    zoomAt(b.getAttribute('data-rc-zoom') === 'in' ? 1.2 : 1 / 1.2, rect.width / 2, rect.height / 2);
  }));
  const fitBtn = root.querySelector('[data-rc-fit]');
  if (fitBtn) fitBtn.addEventListener('click', fit);
  root.querySelectorAll('[data-rc-view]').forEach((b) => b.addEventListener('click', () => {
    const isList = b.getAttribute('data-rc-view') === 'list';
    stage.hidden = isList;
    if (list) list.hidden = !isList;
    root.querySelectorAll('[data-rc-view]').forEach((x) => x.setAttribute('aria-pressed', String((x.getAttribute('data-rc-view') === 'list') === isList)));
    if (!isList) fit();
  }));
  // 文件 chip 直达原文：停冒泡避免同时触发节点抽屉，显式走全局 ctx.go。
  root.querySelectorAll('[data-rc-doc]').forEach((a) => a.addEventListener('click', (e) => {
    e.preventDefault(); e.stopPropagation();
    if (ctx && typeof ctx.go === 'function') ctx.go(a.getAttribute('data-go'));
  }));
  // 键盘可达：Enter/Space 激活节点（等价 click，runScreen 的 click 接线统一处理抽屉）。
  root.querySelectorAll('[data-rn-node]').forEach((n) => n.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); n.click(); }
  }));

  fit();
  return () => { /* 监听全挂在 root 子树，重绘后随 DOM 回收；保留接口便于将来挂 window 监听 */ };
}
