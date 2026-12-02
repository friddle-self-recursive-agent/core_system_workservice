/* esbuild.mjs —— 构建脚本：node esbuild.mjs → dist/console.js + dist/console.css。
 * bundle 形态=IIFE + globalName=CoreConsoleWeb（dsh plugin 打包器消费——零模块加载器假设，
 * 不产 importmap/ESM chunk）。CSS 经 JS 入口 import 三件样式，esbuild 自动抽取为同名
 * .css 产物（与 console.js 同基名）。minify 关闭——首版产物可读、便于外科手术式排查。 */
import { build } from 'esbuild';
import { execFileSync } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { createHash } from 'node:crypto';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.dirname(fileURLToPath(import.meta.url));
mkdirSync(path.join(root, 'dist'), { recursive: true });

/* #158：编译期版本注入（「Fio 版本未注入」缺口收口）。真值三源：
 *   version  = web/package.json 的 version（不另造版本号）；
 *   commit   = git HEAD 短 sha；describe = git describe --tags --always --dirty（构建可追溯）；
 *   buildTime= 构建时刻 RFC3339。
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
const buildTime = new Date().toISOString();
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
  entryPoints: [path.join(root, 'src/main.js')],
  outfile: path.join(root, 'dist/console.js'),
  bundle: true,
  format: 'iife',
  globalName: 'CoreConsoleWeb',
  platform: 'browser',
  target: ['es2020'],
  sourcemap: false,
  minify: false,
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
/* #260（2026-12-02 用户令「能触发缓存」）：产物带内容指纹——`console.<hash8>.js|css`。
 * 命名带指纹 = 可长缓存（immutable）；改一行只有指纹变，浏览器按 URL 命中/失效，
 * 不再靠 `?v=mtime` 那种不可靠的破缓存（131 上曾长期是 1970 的 mtime）。
 * 同时保留无语义名 console.js/console.css 作为兼容别名（老壳页/老插件仍能加载）。 */
const hash8 = (buf) => createHash('sha256').update(buf).digest('hex').slice(0, 8);
const assetPairs = [];
for (const ext of ['js', 'css']) {
  const plain = path.join(root, 'dist', `console.${ext}`);
  let buf;
  try { buf = readFileSync(plain); } catch { continue; } // css 可缺席
  const name = `console.${hash8(buf)}.${ext}`;
  writeFileSync(path.join(root, 'dist', name), buf);
  assetPairs.push([ext, name]);
}
const assets = Object.fromEntries(assetPairs);
versionPayload.assets = assets;
writeFileSync(path.join(root, 'dist/version.json'), JSON.stringify(versionPayload, null, 2) + '\n');
console.log('[esbuild] 产物就绪：' + Object.values(assets).join(' + ') + ' + version.json（含兼容别名 console.js/css）');
