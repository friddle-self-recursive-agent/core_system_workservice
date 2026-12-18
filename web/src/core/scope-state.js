/* scope-state.js —— #161 作用域筛选的跨屏同源视图态（#156 objlist / #109 docs / #161 tree 共用）。
 * 单一真相：'' = 全部作用域；undefined = 尚未播种（首渲染按 scheme/core 投影取默认值）。
 * 纯内存视图态，零持久化/零网络；不做业务状态，也不猜不在册的 scope。 */

export const SCOPE_ALL = '';

/** 共享态：undefined 未播种；'' 全部；其余为在册 scope 形态。 */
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

// The storage key is still used for opening an object and for old deep links.
// The scope picker and the result set both use the workbench projection.
export function workbenchScopes(facets) {
  return (facets?.scopes || []).map((s) => s.name).filter(Boolean);
}

export function matchesScope(ref, selected, facets, owner) {
  const storage = String(ref?.scope || 'global');
  if (!selected) return true;
  const scopes = workbenchScopes(facets);
  const projected = ref?.scopes || ref?.raw?.scopes;
  if (!scopes.includes(selected)) return selected === storage || (!scopes.length && !!projected?.includes(selected));
  if (Array.isArray(projected)) return projected.includes(selected);
  const system = storage.replace(/^systems\//, '').split('/')[0];
  const systems = facets.systems || {};
  const service = ref?.kind === 'ServiceDesc' ? ref.name : ref?.service || ref?.raw?.service || owner;
  const domains = systems[service]?.scopes || systems[system]?.scopes;
  if (domains) return domains.includes(selected);
  if (storage === 'global' && ['User', 'Group', 'Role', 'UserBinding', 'UserPreference'].includes(ref?.kind)) {
    return selected === 'user';
  }
  const alias = { develop: 'dev', developer: 'dev', deploy: 'devops' }[storage] || storage;
  return selected === (scopes.includes(alias) ? alias : 'core');
}
