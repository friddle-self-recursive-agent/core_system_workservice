/* issue260-chunk-hash-isolation.test.mjs —— #260 验收①「改任意一个屏 → 只有对应 chunk 的 hash 变」
 * 的机械回归：此前只验了「分块+指纹名存在」，没验「改一屏不牵连其余产物」，缓存收益可能悄悄回退。
 *
 * 做法：把 web 构建面（src/styles/esbuild.mjs/package.json）复制到系统临时目录（node_modules 软链
 * 复用本仓依赖），在隔离副本里真实构建三次：
 *   ① 同源码重建两次 → 全资产 manifest 逐项相同（内容哈希可复现；CC_BUILD_TIME 固定时间戳，
 *      否则 entry 内注入的构建时刻会让每次构建都换 hash）；
 *   ② 只往 screens/misc.js 追加一个导出 → 只有 chunks.misc 换 hash；entry/boot/css/其余屏与共享
 *      chunk 全部原样（改一屏不炸全量缓存）；
 *   ③ 改名后的旧文件不再出现在新 manifest，且新 chunk 文件真实落盘。
 * 临时目录建在 os.tmpdir()（不污染仓内扫描面），finally 清理。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { appendFileSync, cpSync, existsSync, mkdtempSync, readFileSync, rmSync, symlinkSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const webRoot = path.join(here, '..');
const FIXED_TIME = '2026-12-02T00:00:00.000Z';

test('#260 哈希隔离：改一屏只变该 chunk；同源码重建全资产稳定', () => {
  const tmp = mkdtempSync(path.join(tmpdir(), 'cc260-'));
  try {
    for (const d of ['src', 'styles']) {
      cpSync(path.join(webRoot, d), path.join(tmp, d), { recursive: true });
    }
    for (const f of ['esbuild.mjs', 'package.json']) {
      cpSync(path.join(webRoot, f), path.join(tmp, f));
    }
    /* 构建器从自身目录向上解析 esbuild；临时目录不在仓内，显式软链依赖。 */
    symlinkSync(path.join(webRoot, 'node_modules'), path.join(tmp, 'node_modules'), 'dir');

    const build = () => {
      execFileSync(process.execPath, ['esbuild.mjs'], {
        cwd: tmp,
        stdio: 'pipe',
        env: { ...process.env, CC_BUILD_TIME: FIXED_TIME },
      });
      return JSON.parse(readFileSync(path.join(tmp, 'dist', 'version.json'), 'utf8')).assets;
    };

    const readDist = (f) => readFileSync(path.join(tmp, 'dist', f), 'utf8');
    const first = build();
    /* 构建器每拍 rm -rf dist：旧指纹文件的字节要先留档，才能断言 entry/boot 差异只有文件名替换。 */
    const firstEntry = readDist(first.entry);
    const firstBoot = readDist(first.boot);
    const rebuilt = build();
    assert.deepEqual(rebuilt, first, '同源码重建：entry/boot/css/chunks 内容哈希应逐项稳定');

    appendFileSync(path.join(tmp, 'src', 'screens', 'misc.js'),
      "\nexport const __issue260HashProbe = 'only-this-chunk';\n");
    const changed = build();

    assert.notEqual(changed.chunks.misc, first.chunks.misc, '改 misc 屏=该屏 chunk 换 hash');
    assert.ok(existsSync(path.join(tmp, 'dist', changed.chunks.misc)), '新 misc chunk 真实落盘');
    for (const key of Object.keys(first.chunks)) {
      if (key === 'misc') continue;
      assert.equal(changed.chunks[key], first.chunks[key], '改 misc 屏不应牵动其它 chunk：' + key);
    }
    assert.equal(changed.css, first.css, '改屏不应换样式产物');
    /* entry/boot 是 chunk 名的引用方：ESM dynamic import 的说明符里带内容哈希，换 chunk 名必然
     * 改 entry（再改 boot 里的 entry 名）。断言差异**只有**这处文件名替换——不得混入别的屏代码。 */
    /* entry 末尾的 sourceMappingURL 也含 entry 自身指纹名（自引用），归一后再比对。 */
    const noSelfMap = (s) => s.replace(/\/\/# sourceMappingURL=console\.[0-9A-Za-z]{8}\.js\.map/g,
      '//# sourceMappingURL=console.HASH.js.map');
    assert.equal(noSelfMap(firstEntry).split(first.chunks.misc).join(changed.chunks.misc), noSelfMap(readDist(changed.entry)),
      'entry 差异仅限 misc chunk 文件名替换（除自引用 sourceMappingURL）');
    assert.equal(firstBoot.split(first.entry).join(changed.entry), readDist(changed.boot),
      'boot 差异仅限 entry 文件名替换');
    assert.ok(!Object.values(changed.chunks).includes(first.chunks.misc), '旧 misc chunk 名已退场');
  } finally {
    rmSync(tmp, { recursive: true, force: true });
  }
});
