/* scope-state.js —— #161 作用域筛选的跨屏同源视图态（#156 objlist / #109 docs / #161 tree 共用）。
 * 单一真相：'' = 全部作用域；undefined = 尚未播种（首渲染按 scheme/core 投影取默认值）。
 * 纯内存视图态，零持久化/零网络；不做业务状态，也不猜不在册的 scope。 */

export const SCOPE_ALL = '';

/** 共享态：undefined 未播种；'' 全部；其余为在册 scope 词形。 */
export const sharedScopeState = { value: undefined };

/** 读取共享 scope（未播种返回 undefined，交由调用方按投影播种）。 */
export function sharedScopeOf() { return sharedScopeState.value; }

/** 写入共享 scope（undefined=显式清空播种；其余一律字符串化）。 */
export function setSharedScope(value) {
  sharedScopeState.value = value === undefined ? undefined : String(value);
  return sharedScopeState.value;
}

/** 首渲染播种：仅当尚未播种且有投影默认值时写入；返回最终有效值。 */
export function seedSharedScope(defaultScope) {
  if (sharedScopeState.value === undefined && defaultScope) sharedScopeState.value = String(defaultScope);
  return sharedScopeState.value;
}
