/* workflow-drawer.js —— #113 run 节点抽屉选中状态（纯函数、零 DOM 依赖；R-ENG-7 行数闸从
 * workflow-parts 拆出）。浏览器 click→抽屉 key 变更的状态等价：默认跟随当前相位、点选 pinned
 * 固定、paintLine 重绘/refreshFace 现读刷新不再覆盖；刷新后节点消失才诚实回退。 */
export function wfDrawerPick(sel, nodes, run) {
  const rows = Array.isArray(nodes) ? nodes : [];
  const key = sel && sel.key;
  if (sel && sel.pinned && rows.some((n) => n.key === key)) return { key, pinned: true };
  const cur = rows.find((n) => n.phase === String((run && run.phase) || ''));
  return { key: cur ? cur.key : (rows.length ? rows[0].key : ''), pinned: false };
}
export function wfDrawerClick(sel, key) {
  return { key: String(key || ''), pinned: true };
}
