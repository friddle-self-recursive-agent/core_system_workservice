/* surface-route.js —— 远程界面（Surface）独立页深链解析（?surface=srf_xxx）。 */

const SURFACE_ID = /^srf_[A-Za-z0-9_-]{6,80}$/;

/** surfaceHref：控制台内指向独立界面页的链接（同页 query，与 ?agent-terminal= 同形态）。 */
export function surfaceHref(id) {
  const v = String(id == null ? '' : id).trim();
  return SURFACE_ID.test(v) ? '?surface=' + encodeURIComponent(v) : '';
}

/** parseSurfaceLocation：解析 location.search；非法/缺失=null（不猜 id）。 */
export function parseSurfaceLocation(search) {
  const value = new URLSearchParams(search || '').get('surface');
  if (!value || !SURFACE_ID.test(value)) return null;
  return { id: value, href: surfaceHref(value), path: 'v1/surfaces/' + value };
}
