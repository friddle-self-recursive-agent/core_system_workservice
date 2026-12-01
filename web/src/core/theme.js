/* theme.js —— 顶栏主题层（#159）：浅色 / 深色 / 跟随系统三态。
 * 状态与持久化同形 i18n.js：localStorage('cc.theme') 记忆，订阅者通知；CSS 真源在
 * theme-dsh.css 的暗色 token 覆盖块，本模块只负责解析当前生效态并写到容器与文档根
 * （容器 .cc-app[data-theme] 供内部样式，html[data-cc-theme] 供整页底色/滚动条，
 *  避免暗色下宿主页面露出白边）。无 DOM 环境（Node 测试）恒安全降级为内存态。 */

const KEY = 'cc.theme';
export const THEMES = ['light', 'dark', 'system'];

let theme = 'light';
try {
  const saved = (typeof localStorage !== 'undefined' && localStorage.getItem(KEY)) || 'light';
  theme = THEMES.includes(saved) ? saved : 'light';
} catch { /* 隐私模式/无 localStorage=内存态 */ }

const subs = new Set();

/** 当前用户选择（light | dark | system）。 */
export function getTheme() { return theme; }

/** 选择 + system 偏好 → 实际生效态（仅 light / dark 两值）。 */
export function resolveTheme(choice, systemDark) {
  return choice === 'dark' || (choice === 'system' && !!systemDark) ? 'dark' : 'light';
}

/** 读系统浅/深偏好；无 matchMedia（Node/老浏览器）=浅色。 */
export function systemPrefersDark(scope) {
  const w = scope || (typeof window !== 'undefined' ? window : null);
  if (!w || typeof w.matchMedia !== 'function') return false;
  try { return !!w.matchMedia('(prefers-color-scheme: dark)').matches; } catch { return false; }
}

/** 生效态写 DOM：容器供 token 覆盖，文档根供整页底色 + color-scheme。返回写入值。 */
export function applyTheme(root, resolved, scope) {
  const mode = resolved === 'dark' ? 'dark' : 'light';
  try { if (root && root.dataset) root.dataset.theme = mode; } catch { /* 无 DOM 根 */ }
  try {
    const doc = (root && root.ownerDocument) || (typeof document !== 'undefined' ? document : null);
    if (doc && doc.documentElement) {
      doc.documentElement.dataset.ccTheme = mode;
      doc.documentElement.style.colorScheme = mode;
    }
  } catch { /* 无 document 环境 */ }
  return mode;
}

/** 系统偏好变化订阅（prefers-color-scheme）；返回取消订阅函数。 */
export function watchSystemTheme(cb, scope) {
  const w = scope || (typeof window !== 'undefined' ? window : null);
  if (!w || typeof w.matchMedia !== 'function') return () => {};
  let mq;
  try { mq = w.matchMedia('(prefers-color-scheme: dark)'); } catch { return () => {}; }
  const handler = () => { try { cb(!!mq.matches); } catch { /* 订阅者自兜底 */ } };
  if (typeof mq.addEventListener === 'function') mq.addEventListener('change', handler);
  else if (typeof mq.addListener === 'function') mq.addListener(handler);
  else return () => {};
  return () => {
    if (typeof mq.removeEventListener === 'function') mq.removeEventListener('change', handler);
    else if (typeof mq.removeListener === 'function') mq.removeListener(handler);
  };
}

export function onThemeChange(f) {
  subs.add(f);
  return () => subs.delete(f);
}

export function setTheme(v) {
  if (!THEMES.includes(v)) return; // 未注册值=忽略（不炸运行态）
  theme = v;
  try { if (typeof localStorage !== 'undefined') localStorage.setItem(KEY, v); } catch { /* ignore */ }
  subs.forEach((f) => { try { f(v); } catch { /* 订阅者自兜底 */ } });
}
