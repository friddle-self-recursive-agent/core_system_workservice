/* ux11.js —— R-UX-11 全局收纳让位机制（#118）：词典已入 core/human-words.js；
 * 本模块=①各屏高优声明（屏声明自己的高优信息并获得最大版面）；②同因聚合
 * 通用组件（标题+计数，点开看成员）；③chip+抽屉收纳范式样板。全部纯函数，
 * node 单测机械直测；HTML 一切动态文本经 esc——零原文直插。 */

import { esc } from './format.js';

/* ---------- 高优声明（§2） ---------- */

/** 全屏高优声明表（每屏一行——人话主句+最大版面锚的 class 名）。
 * 锚=该屏 DOM 里承载高优信息的容器 class（CSS 侧 .prio-zone 优先版面）。 */
const PRIORITY = {
  events: { word: '最要紧的事在最上面：异常事件置顶', anchor: '.ev-group[data-level="error"], .mini-row [data-level="error"]' },
  approvals: { word: 'Agent 问你的、Workflow 等你批的：询问与待审卡是主版面', anchor: '.ap-tab-panel:not([hidden]) .ap-item, .ap-tab-panel:not([hidden]) .aq-card' },
  tasks: { word: '在跑与卡住的活最先出现', anchor: '.card' },
  audit: { word: '必须修的问题永远在最前面', anchor: '.audit-banner' },
  chat: { word: '对话正文占据首屏，工具与引用收进抽屉', anchor: '[data-cc-tr]' },
  report: { word: '按轻重排序的关注项是唯一主角', anchor: '.att-list' },
};

/** 屏 → 声明（未登记屏=空串——不冒充已声明）。 */
export function priorityOf(screen) {
  const p = PRIORITY[String(screen || '')];
  return p ? p : null;
}

/** 屏头声明条（R-UX-11 §2 可见声明——screenHead 下第一行，浅色小字）。
 * 未登记屏返回空串。 */
export function priorityNoteHtml(screen) {
  const p = priorityOf(screen);
  return p ? '<div class="prio-note" data-prio-note="' + esc(String(screen)) + '">' + esc(p.word) + '</div>' : '';
}

/** 高优容器 class（屏在声明表中即返回——CSS 给该容器让位版面；未登记=空串）。 */
export function priorityZoneCls(screen) {
  const p = priorityOf(screen);
  return p ? ' prio-zone' : '';
}

/* ---------- 同因聚合（§3）——通用「标题+计数，点开看成员」组件 ---------- */

/** 按键聚合（纯函数）：keyOf 决定同因键；rows 内成员序保留。
 * 返回 [{key, items, count}]，按 count 降序（同数按首现序稳定）。 */
export function aggregateBy(rows, keyOf) {
  const list = Array.isArray(rows) ? rows : [];
  const groups = [];
  const index = new Map();
  for (const it of list) {
    const key = String(keyOf(it) || '');
    let g = index.get(key);
    if (!g) { g = { key, items: [], count: 0 }; index.set(key, g); groups.push(g); }
    g.items.push(it);
    g.count += 1;
  }
  groups.sort((a, b) => (b.count - a.count));
  return groups;
}

/** 聚合组 → 折叠条 HTML（同因 ≥2 才聚合为「标题+计数」；单条照旧平铺）。
 * rowHtml(item)=成员行渲染（调用方注入）；headHtml(group)=组头主词。 */
export function aggregateGroupHtml(group, headHtml, rowHtml) {
  if (!group || !group.items || !group.items.length) return '';
  if (group.count <= 1) return group.items.map((it) => rowHtml(it)).join('');
  return '<details class="ux11-agg" data-agg="' + esc(String(group.key)) + '">' +
    '<summary class="ux11-agg-sum"><span class="ux11-agg-head">' + headHtml(group) + '</span>' +
    '<span class="ux11-agg-count mono">×' + Number(group.count) + '</span>' +
    '<span class="small faint">点开看 ' + Number(group.count) + ' 条明细</span></summary>' +
    '<div class="ux11-agg-items">' + group.items.map((it) => rowHtml(it)).join('') + '</div></details>';
}

/* ---------- chip+抽屉收纳（§1）——玻璃抽屉样板 ---------- */

/** 收纳 chip（计数摘要——点击开抽屉）：0 计数=不渲染（0 计数项不作默认选中，§5）。 */
export function drawerChipHtml(label, count, drawerId, cls = 'acc') {
  const n = Number(count) || 0;
  if (n <= 0) return '';
  return '<button type="button" class="chip ' + esc(cls) + ' tiny click ux11-chip" data-ux11-drawer="' + esc(String(drawerId)) + '"' +
    ' aria-haspopup="true" aria-expanded="false">' + esc(String(label)) + ' <span class="mono">' + n + '</span></button>';
}

/** 玻璃抽屉壳（默认收起；open=true 时展开——style.md §3.3 玻璃面允许位=悬浮抽屉）。 */
export function drawerHtml(id, title, bodyHtml, open = false) {
  return '<div class="ux11-drawer' + (open ? ' open' : '') + '" data-ux11-drawer-panel="' + esc(String(id)) + '"' +
    (open ? '' : ' hidden') + '>' +
    '<div class="ux11-drawer-h"><b>' + esc(String(title || '')) + '</b>' +
    '<button type="button" class="chip mute tiny click" data-ux11-drawer-close="' + esc(String(id)) + '">收起 ×</button></div>' +
    '<div class="ux11-drawer-b">' + (bodyHtml || '') + '</div></div>';
}
