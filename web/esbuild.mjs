/* esbuild.mjs —— 构建脚本：node esbuild.mjs → dist/ 分块产物 + version.json manifest。
 *
 * #260（2026-12-02 用户令「dist 也要分文件、能触发缓存」）：
 *   - 入口 console.<hash8>.js = 核心壳（router/store/api/i18n），format=esm + splitting；
 *   - screens/* 走 dynamic import()，每屏独立 chunk-<name>.<hash8>.js（路由命中才拉）；
 *   - 内容哈希命名 + dist/version.json manifest（entry/boot/css/chunks）；改一屏只变该 chunk；
 *   - dist 走 minify + 外置 sourcemap（排障保留）；首屏 entry ≤300KB（gzip ≤120KB）；
 *   - boot.<hash8>.js = 壳页启动器（从容器 data-cc-* 读 bases，再 import 指纹入口）；
 *   - console.js/console.css 兼容别名＝boot/样式副本（老壳页/老插件仍可加载，不白屏）。
 *
 * CSS 经 JS 入口 import 七件样式，esbuild 自动抽取为同名 .css 产物；所有产物平铺 dist/。
 */
import { build } from 'esbuild';
import { execFileSync } from 'node:child_process';
import { copyFileSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createHash } from 'node:crypto';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.dirname(fileURLToPath(import.meta.url));
const dist = path.join(root, 'dist');
rmSync(dist, { recursive: true, force: true });
mkdirSync(dist, { recursive: true });

/* #158：编译期版本注入（「Fio 版本未注入」缺口收口）。真值三源：
 *   version  = web/package.json 的 version（不另造版本号）；
 *   commit   = git HEAD 短 sha；describe = git describe --tags --always --dirty（构建可追溯）；
 *   buildTime= 构建时刻 RFC3339（CC_BUILD_TIME 可覆写——可复现构建/哈希隔离回归用）。
 * 经 esbuild define 写入 bundle（浏览器常量），并同步生成 dist/version.json 静态读面。
 * git 缺席/非仓库（源码包构建）时 commit 为空——前端诚实显示「dev 未注入」，不编造。 */
function gitText(args) {
  try {
    return execFileSync('git', args, { cwd: root, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
  } catch { return ''; }
}
const pkg = JSON.parse(readFileSync(path.join(root, 'package.json'), 'utf8'));
const buildVersion = String(pkg.version || '').trim();
const buildCommit = gitText(['rev-parse', '--short=7', 'HEAD']);
const buildDescribe = gitText(['describe', '--tags', '--always', '--dirty']);
const buildTime = String(process.env.CC_BUILD_TIME || '').trim() || new Date().toISOString();
const buildInjected = !!(buildVersion || buildCommit);
const versionPayload = {
  version: buildVersion,
  commit: buildCommit,
  shortCommit: buildCommit,
  describe: buildDescribe,
  buildTime,
  injected: buildInjected,
  note: buildInjected ? '' : '版本未注入',
};
console.log('[esbuild] 版本注入：' + (buildInjected ? `v${buildVersion} (${buildCommit || 'no-sha'})` : 'dev 未注入'));

const res = await build({
  entryPoints: { console: path.join(root, 'src/main.js') },
  outdir: dist,
  bundle: true,
  format: 'esm',
  splitting: true,
  entryNames: '[name].[hash]',
  chunkNames: 'chunk-[name].[hash]',
  assetNames: '[name].[hash]',
  platform: 'browser',
  target: ['es2020'],
  sourcemap: true,
  minify: true,
  metafile: true,
  logLevel: 'info',
  define: {
    __FIO_VERSION__: JSON.stringify(buildVersion),
    __FIO_COMMIT__: JSON.stringify(buildCommit),
    __FIO_DESCRIBE__: JSON.stringify(buildDescribe),
    __FIO_BUILD__: JSON.stringify(buildTime),
  },
  legalComments: 'none',
});

if (res.errors && res.errors.length) {
  console.error('[esbuild] 构建失败');
  process.exit(1);
}

/* 从 metafile 取产物：入口 JS/CSS、按屏动态 chunk。esbuild 的 [hash] 已是内容哈希前 8 位。 */
const outputs = res.metafile.outputs || {};
const fileOf = (k) => path.basename(k);
let entryFile = '';
let cssFile = '';
const chunks = {};
for (const [k, out] of Object.entries(outputs)) {
  const name = fileOf(k);
  const ep = String(out.entryPoint || '');
  if (ep.endsWith('src/main.js')) {
    if (name.endsWith('.js') && !entryFile) entryFile = name;
    if (name.endsWith('.css')) cssFile = name;
    if (out.cssBundle) cssFile = path.basename(String(out.cssBundle));
    continue;
  }
  if (!name.endsWith('.js')) continue;
  if (ep.startsWith('src/screens/')) {
    chunks[path.basename(ep, '.js')] = name;
  } else if (!ep) {
    /* 共享 chunk（无 entryPoint）也列入清单，便于排障/缓存核对。 */
    const h = (/\.([0-9A-Za-z]{8})\.js$/.exec(name) || [])[1] || name;
    chunks['_shared.' + h] = name;
  }
}
/* esbuild 对「无 entryPoint 的共享 chunk」给 [name]=chunk，会产 chunk-chunk.<hash>.js；
 * 统一改名为 chunk-shared.<hash>.js（文件名/映射引用一起替换，manifest 同步）。 */
const rename = new Map();
for (const [k, out] of Object.entries(outputs)) {
  const name = fileOf(k);
  if (out.entryPoint || !/^chunk-chunk\.[0-9A-Za-z]{8}\.js$/.test(name)) continue;
  rename.set(name, name.replace(/^chunk-chunk\./, 'chunk-shared.'));
}
if (rename.size) {
  for (const f of readdirSync(dist)) {
    if (!/\.(js|map)$/.test(f)) continue;
    const fp = path.join(dist, f);
    let buf = readFileSync(fp, 'utf8');
    let changed = false;
    for (const [from, to] of rename) {
      if (buf.includes(from)) { buf = buf.split(from).join(to); changed = true; }
    }
    if (changed) writeFileSync(fp, buf);
  }
  for (const [from, to] of rename) {
    copyFileSync(path.join(dist, from), path.join(dist, to));
    rmSync(path.join(dist, from), { force: true });
    const mapFrom = path.join(dist, from + '.map');
    try { copyFileSync(mapFrom, path.join(dist, to + '.map')); rmSync(mapFrom, { force: true }); } catch { /* map 可缺席 */ }
  }
  for (const [name, file] of Object.entries(chunks)) if (rename.has(file)) chunks[name] = rename.get(file);
}
if (!entryFile) {
  console.error('[esbuild] 未找到入口产物 console.<hash>.js');
  process.exit(1);
}

/* boot.<hash8>.js：壳页启动器。经典脚本即可（内部 dynamic import 指纹入口），
 * bases 从容器 data-cc-api/data-cc-ws/... 读——壳页只留结构，按部署注入不同代理词位。
 * 保留壳页预先设置的 window.__CORE_CONSOLE_BASES__（老插件 inline 注入路径）。 */
const bootBody = `(function () {
  var el = document.querySelector('[data-core-console]') || document.getElementById('app');
  var d = (el && el.dataset) || {};
  var bases = window.__CORE_CONSOLE_BASES__ || {};
  if (d.ccApi) bases.api = d.ccApi;
  if (d.ccWs) bases.ws = d.ccWs;
  if (d.ccApply) bases.apply = d.ccApply;
  if (d.ccDrafts) bases.drafts = d.ccDrafts;
  window.__CORE_CONSOLE_BASES__ = bases;
  function fail(err) {
    var box = document.createElement('div');
    box.setAttribute('data-cc-boot-error', '');
    box.style.cssText = 'margin:24px auto;max-width:720px;padding:16px;border:1px solid #c33;border-radius:8px;font:14px/1.5 sans-serif;color:#c33;white-space:pre-wrap';
    box.textContent = '控制台前端资源加载失败：' + ((err && err.message) || err || 'unknown');
    (document.getElementById('app') || document.body).appendChild(box);
  }
  import(${JSON.stringify('./' + entryFile)}).catch(fail);
})();
`;
const hash8 = (buf) => createHash('sha256').update(buf).digest('hex').slice(0, 8);
const bootName = `boot.${hash8(Buffer.from(bootBody))}.js`;
writeFileSync(path.join(dist, bootName), bootBody);
/* 兼容别名：老壳页仍 <script src=console.js>（经典脚本）——内容=启动器，不白屏。 */
writeFileSync(path.join(dist, 'console.js'), bootBody);
if (cssFile) copyFileSync(path.join(dist, cssFile), path.join(dist, 'console.css'));

versionPayload.assets = {
  /* js=启动器（经典脚本兼容面）；entry=ESM 入口；boot 与 js 同文件。 */
  js: bootName,
  entry: entryFile,
  boot: bootName,
  css: cssFile,
  chunks,
};
writeFileSync(path.join(dist, 'version.json'), JSON.stringify(versionPayload, null, 2) + '\n');
console.log('[esbuild] 产物就绪：entry=' + entryFile + ' boot=' + bootName +
  (cssFile ? ' css=' + cssFile : '') + ' chunks=' + Object.keys(chunks).length +
  ' + version.json（含兼容别名 console.js/css）');
