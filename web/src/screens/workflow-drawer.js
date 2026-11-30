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

/** #148 service 拉起锚现读（执行期投影）：按 run+node 从 /v1/workflows/service-spawns
 * 投影取会话锚 + 宿主日志路径 + 拉起状态。多条取 Seq 最大（最新受理）；缺席皆空。
 * 纯函数——node test 机械直测口径；spawns 可为 API 响应体或记录数组。 */
export function wfServiceSpawnAnchor(spawns, runNo, nodeKey) {
  const out = { sid: '', logPath: '', status: '' };
  const recs = (spawns && spawns.ok && spawns.data && Array.isArray(spawns.data.records))
    ? spawns.data.records
    : (Array.isArray(spawns) ? spawns : []);
  const run = Number(runNo) || 0;
  const key = String(nodeKey || '');
  let latest = null;
  for (const r of recs) {
    if (!r || Number(r.Run) !== run || String(r.Node) !== key) continue;
    if (!latest || Number(r.Seq) > Number(latest.Seq)) latest = r;
  }
  if (!latest) return out;
  out.sid = String(latest.Session || '');
  out.logPath = String(latest.LogPath || '');
  out.status = String(latest.Status || '');
  return out;
}
