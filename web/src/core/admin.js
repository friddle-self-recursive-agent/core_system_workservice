import { explicitSubjectJson, defaultSubjectJson, isSSOConfigured } from './api.js';

/* ---------- admin 角色判定（复用既有主体形态——与 api.js 请求头同源零双源） ---------- */

/** isAdminRoles 纯函数：roles 数组含 global/admin（带 role/ 前缀形态同认）。 */
export function isAdminRoles(roles) {
  return (Array.isArray(roles) ? roles : []).some((r) => String(r).replace(/^role\//, '') === 'global/admin');
}

/** isAdminSubjectJson 纯函数：主体 JSON（显式注入/登录记忆/操作员缺省同形态）→ admin 判定。
 *  解析失败=非 admin（fail-closed 不猜）。 */
export function isAdminSubjectJson(jsonStr) {
  try {
    const s = JSON.parse(String(jsonStr || ''));
    return isAdminRoles(s && s.roles);
  } catch {
    return false;
  }
}

/** currentIsAdmin 当前主体 admin 判定（渲染期入口可见性用）。 */
export function currentIsAdmin() {
  const explicit = typeof explicitSubjectJson === 'function' ? explicitSubjectJson() : '';
  if (explicit) return isAdminSubjectJson(explicit);
  if (isSSOConfigured()) return false;
  return isAdminSubjectJson(typeof defaultSubjectJson === 'function' ? defaultSubjectJson() : '');
}
