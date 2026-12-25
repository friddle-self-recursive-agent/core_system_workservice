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
import { compile, compileString } from 'sass';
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
 *   commit   = CI 注入的提交或 git HEAD 短 sha；describe = git describe --tags --always --dirty；
 *   buildTime= 构建时刻 RFC3339（CC_BUILD_TIME 可覆写——可复现构建/哈希隔离回归用）。
 * 经 esbuild define 写入 bundle（浏览器常量），并同步生成 dist/version.json 静态读面。
 * CI 可用 CC_BUILD_COMMIT 在无 .git 的 Docker 构建阶段保留提交信息。 */
function gitText(args) {
  try {
    return execFileSync('git', args, { cwd: root, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
  } catch { return ''; }
}
const pkg = JSON.parse(readFileSync(path.join(root, 'package.json'), 'utf8'));
const buildVersion = String(pkg.version || '').trim();
const ciCommit = String(process.env.CC_BUILD_COMMIT || '').trim();
const buildCommit = /^[0-9a-f]{40}$/i.test(ciCommit)
  ? ciCommit.slice(0, 7).toLowerCase()
  : gitText(['rev-parse', '--short=7', 'HEAD']);
const buildDescribe = gitText(['describe', '--tags', '--always', '--dirty']);
const buildBranch = gitText(['rev-parse', '--abbrev-ref', 'HEAD']);
const buildRepo = process.env.GITHUB_REPOSITORY || gitText(['config', '--get', 'remote.origin.url']);
const buildDirty = gitText(['status', '--porcelain']).length > 0;
/* CC_BUILD_TIME 可覆写构建时刻（#260 可复现断言/哈希隔离回归用）；未注入=当前时刻。 */
const buildTime = String(process.env.CC_BUILD_TIME || '').trim() || new Date().toISOString();
const buildInjected = !!(buildVersion || buildCommit);
/* #258：产物自证版本。`pin` = 本次构建所用的源码 commit（部署时插件子仓 pin 应与它
 * 同一提交）；`builtAt` 是 buildTime 的稳定别名，供 /core-console/version 直接读。
 * 同时把 `__BUILD__ = {commit, time}` 写进 console.js 头部——不加载任何模块也能从
 * 浏览器控制台/curl 一眼看出线上是哪版，不再依赖 1970 的 mtime 查询参数。 */
const buildInfo = {
  commit: buildCommit,
  time: buildTime,
  version: buildVersion,
  describe: buildDescribe,
  pin: buildCommit,
  branch: buildBranch,
  dirty: buildDirty,
};
/* #258：所有 JS 产物（入口/分块/boot 启动器）头部都带 __BUILD__——`curl console.js`
 * 就能读到 commit/time，不依赖 1970 的 mtime，也不要求先加载 ESM 入口。 */
const buildBanner = 'var __BUILD__ = ' + JSON.stringify(buildInfo) + ';\n';
const versionPayload = {
  version: buildVersion,
  commit: buildCommit,
  shortCommit: buildCommit,
  describe: buildDescribe,
  buildTime,
  builtAt: buildTime,
  pin: buildCommit,
  repo: buildRepo,
  branch: buildBranch,
  dirty: buildDirty,
  injected: buildInjected,
  note: buildInjected ? '' : '版本未注入',
};
console.log('[esbuild] 版本注入：' + (buildInjected ? `v${buildVersion} (${buildCommit || 'no-sha'})` : 'dev 未注入'));

const lazyStyles = new Set();
const res = await build({
  entryPoints: { console: path.join(root, 'src/main.js') },
  outdir: dist,
  bundle: true,
  plugins: [{
    name: 'bootstrap-theme',
    setup(builder) {
      builder.onLoad({ filter: /[\\/]library[\\/]bootstrap\.scss$/ }, ({ path: filename }) => ({
        contents: compile(filename, {
          loadPaths: [path.join(root, 'node_modules')],
          silenceDeprecations: ['import', 'global-builtin', 'color-functions', 'if-function'],
          quietDeps: true,
        }).css,
        loader: 'css',
      }));
      // A screen loader imports URL values. Keep those imports separate from
      // the side-effect styles bundled into the main entry, even for the same file.
      builder.onResolve({ filter: /\.css$/ }, ({ importer, resolveDir, path: specifier }) => {
        if (!importer.endsWith('-styles.js') || !specifier.startsWith('.')) return;
        const filename = path.resolve(resolveDir, specifier);
        lazyStyles.add(filename);
        return { path: filename, namespace: 'screen-css' };
      });
      // Scope the upstream theme (including its [data-theme] selectors) to the reader.
      builder.onLoad({ namespace: 'screen-css', filter: /[\\/]styles[\\/]design-reader\.css$/ }, ({ path: filename }) => ({
        contents: compileString(
          '@use "sass:meta"; :where(.cc-app .design-doc-reader) { @include meta.load-css("github-markdown-css/github-markdown.css"); }',
          { loadPaths: [path.join(root, 'node_modules')], style: 'compressed' },
        ).css + '\n' + readFileSync(filename, 'utf8'),
        loader: 'file',
      }));
      builder.onLoad({ namespace: 'screen-css', filter: /[.]css$/ }, ({ path: filename }) => ({
        contents: readFileSync(filename),
        loader: 'file',
      }));
    },
  }],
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
  /* #258：`__BUILD__ = {commit, time}` 写在 IIFE 之前（全局可读）——产物自带版本，
   * 不再靠 mtime（1970）猜线上是哪一版。 */
  banner: {
    js: buildBanner,
    css: '/*\n' + readFileSync(path.join(root, 'node_modules/bootstrap/LICENSE'), 'utf8') + '*/',
  },
  define: {
    __FIO_TICKET_LOOP__: JSON.stringify(process.env.CC_TICKET_LOOP_URL || ''),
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
const bootBody = buildBanner + `(function () {
  var el = document.querySelector('[data-core-console]') || document.getElementById('app');
  var d = (el && el.dataset) || {};
  var bases = window.__CORE_CONSOLE_BASES__ || {};
  if (d.ccApi) bases.api = d.ccApi;
  if (d.ccWs) bases.ws = d.ccWs;
  if (d.ccApply) bases.apply = d.ccApply;
  if (d.ccDrafts) bases.drafts = d.ccDrafts;
  window.__CORE_CONSOLE_BASES__ = bases;
  function fail(err) {
    // #356：boot 的 import 指纹入口 404（部署换 dist 后持旧壳/旧 chunk 的已开会话）=
    // 自动强刷一次取新 index（sessionStorage 哨兵防循环——刷新后再 404 就停，落错误盒）。
    var msg = (err && err.message) || err || 'unknown';
    try {
      var k = '__ccBootHardReload';
      if (!sessionStorage.getItem(k)) {
        sessionStorage.setItem(k, String(Date.now()));
        location.reload();
        return;
      }
      sessionStorage.removeItem(k);
    } catch (e) { /* 隐私模式 sessionStorage 拒访=跳过强刷，落错误盒 */ }
    var box = document.createElement('div');
    box.setAttribute('data-cc-boot-error', '');
    box.style.cssText = 'margin:24px auto;max-width:720px;padding:16px;border:1px solid #c33;border-radius:8px;font:14px/1.5 sans-serif;color:#c33;white-space:pre-wrap';
    box.textContent = '控制台前端资源加载失败：' + msg;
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

// Use the active reader assets for server-side PDF printing. Older hashed
// files may coexist in dist while previously opened tabs are still in use.
const readerStyles = ['console', 'screens', 'console-workspace', 'design-reader'].map(style => {
  const file = Object.keys(outputs).map(fileOf).find(name => name.startsWith(style + '.') && /[.][A-Za-z0-9]{8}[.]css$/.test(name));
  if (!file) throw new Error('Missing document stylesheet ' + style);
  return file;
});
versionPayload.assets = {
  /* js=启动器（经典脚本兼容面）；entry=ESM 入口；boot 与 js 同文件。 */
  js: bootName,
  entry: entryFile,
  boot: bootName,
  css: cssFile,
  readerStyles,
  chunks,
};
writeFileSync(path.join(dist, 'version.json'), JSON.stringify(versionPayload, null, 2) + '\n');
console.log('[esbuild] 产物就绪：entry=' + entryFile + ' boot=' + bootName +
  (cssFile ? ' css=' + cssFile : '') + ' chunks=' + Object.keys(chunks).length +
  ' + version.json（含兼容别名 console.js/css）');

// Verify this build's output, not stale files left in dist by an earlier build.
for (const filename of lazyStyles) {
  const key = 'screen-css:' + filename;
  if (!Object.entries(outputs).some(([out, meta]) => out.endsWith('.css') && Object.hasOwn(meta.inputs, key))) {
    throw new Error('Missing lazy stylesheet ' + path.relative(root, filename));
  }
}
