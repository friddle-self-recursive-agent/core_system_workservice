/* i18n.js —— 控制台双语层（默认中文源词形，可切英文；字符串键=中文源词形，缺译回退键本身——
 * 诚实降级不冒充翻译）。locale 持久化 localStorage('cc.locale')；切换经 subscribers 通知
 * （main.js 重绘侧栏壳+当前屏；屏内串经 t() 在渲染期解析——重绘即换语言，零热更新 hack）。
 * EN 词典本体在 ./locales/en.json（#36 JSON 迁移——词典是数据不是逻辑；i18n-en.js=装载器）。
 *
 * #260 首屏瘦身：EN 词典（en.json 116KB）改为按需 dynamic import——zh 首屏零下载，
 * 只有 locale=en（启动记忆或用户点 English）才拉 `chunk-i18n-en.<hash>.js`。
 * `ensureLocale()` 供启动期 await（en 先装词典再挂载，避免首帧中文闪一下）；
 * `setLocale()` 仍是同步切换 zh、en 时返回 Promise（装完词典再通知订阅者重绘）。 */

const KEY = 'cc.locale';
let locale = 'zh';
try {
  locale = (typeof localStorage !== 'undefined' && localStorage.getItem(KEY)) || 'zh';
} catch { /* 隐私模式/无 localStorage=内存态 */ }
if (locale !== 'zh' && locale !== 'en') locale = 'zh';

/* EN 词典：键=中文源词形，值=英文词形（本体在 ./locales/en.json，经 i18n-en.js 装载）。 */
const en = new Map();
let enLoaded = false;
let enLoading = null;

const DICTS = { en };
const subs = new Set();

/** 装载 EN 词典（幂等；并发调用共享同一 Promise）。缺席/坏载荷=空词典（回退中文键）。 */
export function loadEnDict() {
  if (enLoaded) return Promise.resolve();
  if (enLoading) return enLoading;
  enLoading = import('./i18n-en.js').then((m) => {
    en.clear();
    for (const [k, v] of m.enEntries) en.set(k, v);
    enLoaded = true;
  }).catch(() => { /* 词典加载失败=缺译回退，不阻断控制台 */ }).finally(() => { enLoading = null; });
  return enLoading;
}

/** 启动期确保当前 locale 的词典就绪（zh=no-op；en=先下载词典再挂载）。 */
export async function ensureLocale(l = locale) {
  if (l === 'en') await loadEnDict();
}

/** 当前词形解析：locale=zh（源语言）恒返回原文；en 查词典，缺译回退键本身。 */
export function t(s) {
  if (locale === 'zh') return String(s);
  const d = DICTS[locale];
  return (d && d.get(String(s))) || String(s);
}

export function getLocale() { return locale; }

function notify() {
  subs.forEach((f) => { try { f(locale); } catch { /* 订阅者自兜底 */ } });
}

/** 切换语言：zh 立即生效；en 首次需要下载词典，返回 Promise（装完再通知重绘）。
 * 未注册词形=忽略（不炸运行态）。 */
export function setLocale(l) {
  if (l !== 'zh' && l !== 'en') return Promise.resolve();
  locale = l;
  try { if (typeof localStorage !== 'undefined') localStorage.setItem(KEY, l); } catch { /* ignore */ }
  if (l === 'en' && !enLoaded) {
    return loadEnDict().then(() => { notify(); });
  }
  notify();
  return Promise.resolve();
}

export function onLocaleChange(f) {
  subs.add(f);
  return () => subs.delete(f);
}

/** 屏内 t() 键清单（测试对照 EN 词典覆盖度用——缺译计数=诚实账）。 */
export function dictOf(l) { return DICTS[l] || new Map(); }

/** #36 覆盖率账：给定屏内键集合，返回 EN 词典缺译键列表（诚实报告不掩盖——缺多少报多少，
 *  运行态语义=这些键回退中文键本身）。zh 恒等语言无词典概念，恒返回空账。 */
export function missingKeys(locale, keys) {
  if (locale === 'zh') return [];
  const d = DICTS[locale];
  if (!d) return [...keys];
  return [...keys].filter((k) => !d.has(String(k)));
}
