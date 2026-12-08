/* issue381-deploy-retention.test.mjs —— #381 dist 产物保留窗锚测：
 *   ① 同步与回滚都不 --delete：旧 index/chunk 留在 DST，已开会话 SPA 内跳转不再 404；
 *   ② 按时间窗 GC 只清超期「带内容哈希」的 *.js/*.css（含 .map），别名/清单不参与；
 *   ③ 兜底自愈仍在位（#356 既有 boot/chunk 404 强刷一次）——回归守护，非必须动作。
 * 源码锚 + 正则功能直测口径（同 issue356/deploy 族）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const DEPLOY_SRC = readFileSync(new URL('../../scripts/deploy-console.sh', import.meta.url), 'utf8');
const MAIN_SRC = readFileSync(new URL('../src/main.js', import.meta.url), 'utf8');
const ESBUILD_SRC = readFileSync(new URL('../esbuild.mjs', import.meta.url), 'utf8');

test('#381 同步与回滚都不 --delete：旧 index 引用的 chunk 留在 DST', () => {
  const rsyncLines = DEPLOY_SRC.split('\n')
    .map((l) => l.replace(/#.*$/, '').trim()) // 剥注释（回滚行尾有「不 --delete」注记）
    .filter((l) => l.startsWith('rsync '));
  assert.equal(rsyncLines.length, 2, '主同步 + 回滚两条 rsync 都在');
  for (const line of rsyncLines) {
    assert.ok(!/--delete\b/.test(line), 'rsync 不得 --delete：' + line);
  }
  assert.match(rsyncLines[0], /"\$SRC\/" "\$DST\/"/, '主同步：SRC → DST');
  assert.match(rsyncLines[1], /"\$BAK\/" "\$DST\/"/, '回滚：BAK → DST');
});

test('#381 产物保留窗 GC：按 mtime 时间窗清超期哈希 chunk，别名/清单不参与', () => {
  assert.match(DEPLOY_SRC, /RETENTION_HOURS="\$\{RETENTION_HOURS:-24\}"/, '保留窗可配置（默认 24h）');
  assert.match(DEPLOY_SRC, /-mmin\s*"\+\$GC_AGE_MIN"/, '按 mtime 时间窗清理');
  assert.match(DEPLOY_SRC, /-maxdepth 1 -type f/, '只扫 DST 顶层产物文件，不递归、不碰 .bak 兄弟目录');

  // 直接取脚本里的 GC 正则做功能验证（ERE 与 JS RegExp 对本模式同义）。
  const m = /GC_RE='([^']+)'/.exec(DEPLOY_SRC);
  assert.ok(m, 'GC 正则锚在位');
  const re = new RegExp(m[1]);
  for (const f of ['boot.a1b2c3d4.js', 'console.aa11bb22.js', 'chunk-home.1234abcd.js',
    'chunk-shared.abcdef12.js.map', 'console.aa11bb22.css']) {
    assert.match(f, re, '带 8 位内容哈希的构建产物应被 GC 命中：' + f);
  }
  for (const f of ['console.js', 'console.css', 'version.json', 'index.html']) {
    assert.doesNotMatch(f, re, '无哈希别名/清单不得被 GC 命中：' + f);
  }
});

test('#381 兜底自愈仍在位：boot/chunk 404 强刷一次（#356 既有，回归守护）', () => {
  assert.match(ESBUILD_SRC, /__ccBootHardReload/, 'boot 强刷哨兵在位');
  assert.match(MAIN_SRC, /__ccChunkHardReload/, 'chunk 强刷哨兵在位');
  assert.match(MAIN_SRC, /location\.reload\(\)/, '懒加载失败强刷在位');
  assert.match(MAIN_SRC, /data-retry-screen/, '真坏仍落手动重试面板');
});
