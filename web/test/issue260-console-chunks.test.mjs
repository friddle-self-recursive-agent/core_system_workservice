/* issue260-console-chunks.test.mjs —— #260 前端产物分块 + 内容哈希 + 长缓存机械验收：
 * ① esbuild 构型：ESM + splitting + minify + 外置 sourcemap + 指纹命名；
 * ② dist/version.json manifest：entry/boot/css/chunks 全部落地，屏各有独立 chunk；
 * ③ 首屏预算：entry 静态闭包 + home chunk + css ≤ 300KB；entry gzip ≤ 120KB；
 * ④ boot.<hash>.js 从 data-cc-* 读 bases 并 import 指纹入口；console.js 兼容别名=boot；
 * ⑤ main.js 的屏导入必须走 dynamic import()（不得回退静态 import * as）。
 * 真实构建一次（dist/ 为 gitignore 产物），断言机械可复验。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync, statSync } from 'node:fs';
import { gzipSync } from 'node:zlib';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const webRoot = path.join(here, '..');
const dist = path.join(webRoot, 'dist');
const read = (p) => readFileSync(p, 'utf8');
const HASH = '[0-9A-Za-z]{8}';

/* 构建一次（若并行 test 已产出也重建——确定性命名，无副作用面）。 */
execFileSync(process.execPath, ['esbuild.mjs'], { cwd: webRoot, stdio: 'pipe' });

const manifest = JSON.parse(read(path.join(dist, 'version.json')));
const assets = manifest.assets || {};

test('① esbuild 构型：ESM splitting + minify + sourcemap + 指纹命名', () => {
  const src = read(path.join(webRoot, 'esbuild.mjs'));
  assert.match(src, /format:\s*'esm'/, 'ESM 才能产 dynamic import chunk');
  assert.match(src, /splitting:\s*true/, 'splitting 在册');
  assert.match(src, /entryNames:\s*'\[name\]\.\[hash\]'/, '入口=内容哈希名');
  assert.match(src, /chunkNames:\s*'chunk-\[name\]\.\[hash\]'/, '分块=chunk-<name>.<hash>.js');
  assert.match(src, /minify:\s*true/, 'dist 走 minify');
  assert.match(src, /sourcemap:\s*true/, '外置 sourcemap 供排障');
});

test('② manifest：entry/boot/css/chunks 落地，屏各自独立 chunk', () => {
  assert.match(assets.entry || '', new RegExp('^console\\.' + HASH + '\\.js$'), 'entry 指纹名');
  assert.match(assets.boot || '', new RegExp('^boot\\.' + HASH + '\\.js$'), 'boot 指纹名');
  assert.match(assets.css || '', new RegExp('^console\\.' + HASH + '\\.css$'), 'css 指纹名');
  assert.equal(assets.js, assets.boot, '兼容别名 js=boot 启动器（老壳页也走动态入口）');
  for (const key of ['entry', 'boot', 'css']) {
    assert.ok(existsSync(path.join(dist, assets[key])), key + ' 产物在 dist');
  }
  for (const key of ['home', 'welcome', 'approvals', 'workflows', 'chat', 'objects', 'misc']) {
    const f = assets.chunks && assets.chunks[key];
    assert.ok(f, '屏 chunk 在 manifest：' + key);
    assert.match(f, new RegExp('^chunk-[a-z0-9_-]+\\.' + HASH + '\\.js$'), 'chunk 命名：' + f);
    assert.ok(existsSync(path.join(dist, f)), 'chunk 文件在 dist：' + f);
  }
  assert.ok(!Object.values(assets.chunks).some((f) => f.startsWith('chunk-chunk.')), '共享 chunk 已规范命名');
  assert.ok(existsSync(path.join(dist, assets.entry + '.map')), 'entry sourcemap 在册');
});

test('③ 首屏预算：entry 闭包 + home + css ≤300KB，entry gzip ≤120KB', () => {
  const readStaticClosure = (start, seen) => {
    if (seen.has(start)) return 0;
    seen.add(start);
    const fp = path.join(dist, start);
    if (!existsSync(fp)) return 0;
    let total = statSync(fp).size;
    const src = read(fp);
    for (const re of [/from"\.\/(chunk-[^"]+\.js)"/g, /import"\.\/(chunk-[^"]+\.js)"/g]) {
      for (const m of src.matchAll(re)) total += readStaticClosure(m[1], seen);
    }
    return total;
  };
  const seen = new Set();
  const entryClosure = readStaticClosure(assets.entry, seen);
  const home = statSync(path.join(dist, assets.chunks.home)).size;
  const css = statSync(path.join(dist, assets.css)).size;
  const firstScreen = entryClosure + home + css;
  assert.ok(firstScreen <= 300 * 1024, `首屏下载量 ${firstScreen}B 应 ≤300KB（entry+home+css）`);
  const gz = gzipSync(readFileSync(path.join(dist, assets.entry))).length;
  assert.ok(gz <= 120 * 1024, `entry gzip ${gz}B 应 ≤120KB`);
});

test('④ boot 启动器：data-cc-* bases + import 指纹入口；console.js 为兼容副本', () => {
  const boot = read(path.join(dist, assets.boot));
  assert.ok(boot.includes('import("./' + assets.entry + '")'), 'boot 应 import 指纹入口');
  for (const k of ['ccApi', 'ccWs', 'ccApply', 'ccDrafts']) {
    assert.ok(boot.includes('d.' + k), 'boot 应读 data-' + k.replace('cc', 'cc-').toLowerCase());
  }
  assert.ok(boot.includes('window.__CORE_CONSOLE_BASES__ || {}'), '保留壳页预置 bases（老插件 inline 路径）');
  assert.equal(read(path.join(dist, 'console.js')), boot, 'console.js 兼容别名=boot（经典脚本可加载）');
  assert.equal(read(path.join(dist, 'console.css')), read(path.join(dist, assets.css)), 'console.css 兼容副本');
});

test('⑤ main.js 屏导入=dynamic import()（不把屏塞回 entry）', () => {
  const main = read(path.join(webRoot, 'src/main.js'));
  assert.match(main, /const SCREEN_LOADERS = Object\.freeze\(\{/, '屏 loader 表在册');
  assert.match(main, /home: \(\) => import\('\.\/screens\/home\.js'\)/, 'home 走 dynamic import');
  assert.match(main, /approvals: \(\) => loadWorkspaceScreen\(import\('\.\/screens\/approvals\.js'\)\)/, 'approvals 走 dynamic import');
  assert.doesNotMatch(main, /import \* as \w+ from '\.\/screens\//, '不得回退静态 namespace 导入');
  assert.match(main, /function lazyScreen\(name, exportName = 'render'\)/, '路由懒加载器在册');
  assert.match(main, /if \(gen !== screenGen \|\| current\.signal\?\.aborted\) return;/, '换路由丢弃过期屏（竞态闸）');
});

test('lazy screen loaders resolve all styles to emitted CSS URLs', async (t) => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'document');
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, 'document', previous);
    else delete globalThis.document;
  });
  const files = [];
  globalThis.document = {
    createElement: () => ({ addEventListener(name, fn) { this[name] = fn; } }),
    head: { appendChild(link) {
      const filename = fileURLToPath(link.href);
      assert.equal(path.dirname(filename), dist);
      assert.match(path.basename(filename), /\.[a-zA-Z0-9]{8}\.css$/);
      assert.ok(statSync(filename).size > 0);
      files.push(path.basename(filename));
      link.load();
    } },
  };
  const screen = assets.chunks['console-workspace-styles'];
  assert.ok(screen, 'workspace stylesheet entry missing');
  const loader = await import(path.join(dist, screen));
  await loader.load();
  assert.ok(files.some(name => name.startsWith('chat-results.')));
  const count = files.length;
  await loader.load();
  assert.equal(files.length, count, 'repeat navigation reuses loaded styles');
});
