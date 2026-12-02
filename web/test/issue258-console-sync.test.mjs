// issue258-console-sync.test.mjs —— #258 前端版本与 workservice main 脱钩的机械验收。
// ① pin 判定：一致 / 落后 ≤ maxBehind / 落后超限 / 分叉 / 缺席；
// ② 产物自证：version.json 必须 injected，commit 与 pin 同一提交；
// ③ 运行时漂移：前端构建 commit ≠ /v1/version commit 时黄条数据源非空；
// ④ 构建注入：console.js 头部 __BUILD__ + version.json 的 builtAt/pin；
// ⑤ 一键重建脚本与跨仓闸在位（源码锚；CLI 用临时 git 仓做真行为验收）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import {
  judgeBuildVersion, judgePin, judgeRuntimeDrift, normalizeBuildVersion, parseLsTreePin, sameCommit,
} from '../console-sync-lib.mjs'
import { versionDrift } from '../src/core/build-version.js'

const here = path.dirname(fileURLToPath(import.meta.url))
const webDir = path.join(here, '..')
const read = (p) => readFileSync(path.join(webDir, p), 'utf8')

test('① 子仓 pin 判定：一致/允许落后/超限/分叉/缺席', () => {
  const aligned = judgePin({ pin: 'aaaaaaa', main: 'aaaaaaa', behind: 0, ancestor: true })
  assert.equal(aligned.ok, true)
  assert.equal(aligned.status, 'aligned')

  const allowed = judgePin({ pin: 'aaaaaaa', main: 'bbbbbbb', behind: 1, ancestor: true, maxBehind: 1 })
  assert.equal(allowed.ok, true, '落后 ≤ 1 个合并允许')
  assert.equal(allowed.status, 'behind-allowed')

  const behind = judgePin({ pin: 'aaaaaaa', main: 'bbbbbbb', behind: 2, ancestor: true, maxBehind: 1 })
  assert.equal(behind.ok, false)
  assert.equal(behind.status, 'behind')
  assert.match(behind.message, /请 bump/)

  const diverged = judgePin({ pin: 'aaaaaaa', main: 'bbbbbbb', behind: 0, ancestor: false })
  assert.equal(diverged.ok, false)
  assert.equal(diverged.status, 'diverged')

  const missing = judgePin({ pin: '', main: 'bbbbbbb' })
  assert.equal(missing.ok, false)
  assert.equal(missing.status, 'missing')
})

test('① ls-tree gitlink 解析 + 完整/短 sha 同一提交', () => {
  assert.equal(parseLsTreePin('160000 commit 785830f37d6e04e7530a4250fbfc4077c9a2079e\tcore_system\n'), '785830f37d6e04e7530a4250fbfc4077c9a2079e')
  assert.equal(parseLsTreePin('100644 blob abc\tREADME.md\n'), '')
  assert.equal(sameCommit('785830f', '785830f37d6e04e7530a4250fbfc4077c9a2079e'), true)
  assert.equal(sameCommit('785830f', 'deadbee'), false)
  assert.equal(sameCommit('', 'deadbee'), false)
})

test('② 产物自证：version.json 未注入/缺 commit/commit 不匹配/对齐', () => {
  const absent = judgeBuildVersion({ version: { injected: false } })
  assert.equal(absent.ok, false)
  assert.equal(absent.status, 'missing')

  const noCommit = judgeBuildVersion({ version: { version: '0.1.0', injected: true } })
  assert.equal(noCommit.ok, false)
  assert.equal(noCommit.status, 'no-commit')

  const mismatch = judgeBuildVersion({
    version: { version: '0.1.0', commit: 'aaaaaaa', injected: true, pin: 'aaaaaaa' },
    expectedPin: 'bbbbbbb',
  })
  assert.equal(mismatch.ok, false)
  assert.equal(mismatch.status, 'mismatch')

  const aligned = judgeBuildVersion({
    version: { version: '0.1.0', commit: 'bbbbbbb', injected: true, pin: 'bbbbbbb' },
    expectedPin: 'bbbbbbb',
  })
  assert.equal(aligned.ok, true)
  assert.equal(aligned.status, 'aligned')

  const aliases = normalizeBuildVersion({ version: '0.1.0', commit: 'abc1234', builtAt: '2026-12-02T00:00:00Z' })
  assert.equal(aliases.builtAt, '2026-12-02T00:00:00Z')
  assert.equal(aliases.pin, 'abc1234')
})

test('③ 运行时漂移：不同 commit=黄条数据源；相同/缺席=null', () => {
  const drift = judgeRuntimeDrift(
    { commit: 'aaaaaaa', version: '0.1.0', injected: true, pin: 'aaaaaaa' },
    { shortCommit: 'bbbbbbb', injected: true },
  )
  assert.ok(drift)
  assert.equal(drift.buildCommit, 'aaaaaaa')
  assert.equal(drift.runtimeCommit, 'bbbbbbb')
  assert.equal(judgeRuntimeDrift({ commit: 'aaaaaaa', injected: true }, { shortCommit: 'aaaaaaa', injected: true }), null)
  assert.equal(judgeRuntimeDrift({ commit: '', injected: false }, { shortCommit: 'bbbbbbb', injected: true }), null)
  // 浏览器侧同口径（#258 黄条）
  assert.ok(versionDrift({ shortCommit: 'aaaaaaa', injected: true, pin: 'aaaaaaa' }, { shortCommit: 'bbbbbbb', injected: true }))
  assert.equal(versionDrift({ shortCommit: 'aaaaaaa', injected: true }, { shortCommit: 'aaaaaaa', injected: true }), null)
})

test('④ esbuild 产物自证：__BUILD__ + version.json 的 builtAt/pin', () => {
  const src = read('esbuild.mjs')
  assert.match(src, /var __BUILD__ =/, 'console.js 头部写 __BUILD__')
  assert.match(src, /commit: buildCommit/, '__BUILD__ 带 commit')
  assert.match(src, /time: buildTime/, '__BUILD__ 带 time')
  assert.match(src, /builtAt: buildTime/, 'version.json 带 builtAt 稳定别名')
  assert.match(src, /pin: buildCommit/, 'version.json 带 pin（构建源 commit）')
  assert.match(src, /banner:\s*\{\s*js:/, 'banner 进入 esbuild 配置')
  assert.match(src, /const buildBanner = 'var __BUILD__ = '/, '统一 buildBanner 供全部产物复用')
  assert.match(src, /const bootBody = buildBanner \+/, 'boot/console.js 兼容别名也带 __BUILD__（curl 可读）')
  const main = read('src/main.js')
  assert.match(main, /paintVersionDrift\(root, versionDrift\(build, runtime\)\)/, '运行期回读后判定漂移')
  assert.match(main, /data-ver-drift/, '顶部黄条锚点')
  const css = read('styles/base.css')
  assert.match(css, /\.ver-drift/, '黄条样式在册')
})

test('⑤ 跨仓闸/一键重建脚本在位且步骤顺序正确', () => {
  const gate = read('check-deploy-sync.mjs')
  assert.match(gate, /crossRepoChecks\(results\)/, '同步闸接 pin/产物版本校验')
  assert.match(gate, /judgePin/, 'pin 判定复用同一纯逻辑')
  assert.match(gate, /version\.json/, '产物版本文件在校验面')
  const pin = read('check-console-pin.mjs')
  assert.match(pin, /ls-tree/, '读插件子仓 gitlink')
  assert.match(pin, /merge-base/, '判定 pin 是否主线祖先')
  assert.match(pin, /rev-list/, '统计落后提交数')
  assert.match(pin, /--require-dist/, '部署自检可要求 dist 在场')
  const rebuild = read('rebuild-console.sh')
  for (const step of ['submodule update --init', 'npm ci', 'npm run build', 'check-console-pin.mjs', 'RELOAD_CMD']) {
    assert.ok(rebuild.includes(step), '重建脚本缺步骤：' + step)
  }
  assert.ok(rebuild.indexOf('check-console-pin.mjs') < rebuild.indexOf('npm run build'), '先校 pin 再构建（不拿旧 pin 构建）')
  assert.match(rebuild, /version\.json/, '重建后校验产物自证版本')
  assert.match(rebuild, /cp -a "\$SRC_DIST"\/\./, '整目录同步 #260 指纹入口/分块/boot 产物')
  assert.match(rebuild, /assets\.chunks/, '同步后核对 manifest 引用的 chunk 都在部署面')
  const bump = read('bump-console-pin.sh')
  assert.match(bump, /checkout --detach/, 'bump 脚本切到目标 commit')
  assert.match(bump, /git -C "\$PLUGIN_DIR" add/, 'bump 脚本暂存子仓指针')
  assert.match(bump, /origin HEAD:main/, 'bump 脚本可 push 插件仓 main')
  const ci = read('../.github/workflows/console-sync.yml')
  assert.match(ci, /check-console-pin\.mjs/, 'CI 接线 pin 校验')
  assert.match(ci, /--max-behind 1/, 'CI 允许落后 ≤1')
  assert.match(ci, /fetch-depth: 0/, 'CI 取全历史（pin 是历史提交，浅克隆会假红）')
})

test('⑤ CLI 真行为：临时 git 仓对齐/落后超限分别 0/1 退出', () => {
  const root = mkdtempSync(path.join(tmpdir(), 'console-pin-'))
  const repo = path.join(root, 'workservice')
  const plugin = path.join(root, 'plugin')
  mkdirSync(repo); mkdirSync(plugin); mkdirSync(path.join(plugin, 'core_system')); mkdirSync(path.join(repo, 'web'))
  writeFileSync(path.join(repo, 'go.mod'), 'module example.test/workservice\n\ngo 1.26\n')
  const git = (cwd, args) => execFileSync('git', args, { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim()
  const commit = (cwd, msg) => {
    writeFileSync(path.join(cwd, 'f.txt'), msg)
    git(cwd, ['add', '-A'])
    git(cwd, ['-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-q', '-m', msg])
    return git(cwd, ['rev-parse', 'HEAD'])
  }
  try {
    git(repo, ['init', '-q', '-b', 'main'])
    const a = commit(repo, 'a')
    const b = commit(repo, 'b')
    const c = commit(repo, 'c')

    git(plugin, ['init', '-q', '-b', 'main'])
    // 用 gitlink 表示子仓 pin：pin=b，workservice main=c → 落后 1（允许）；max-behind 0 → 失败。
    git(plugin, ['update-index', '--add', '--cacheinfo', '160000,' + b + ',core_system'])
    git(plugin, ['-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-q', '-m', 'pin-b'])

    const run = (args) => {
      try {
        const out = execFileSync(process.execPath, [path.join(webDir, 'check-console-pin.mjs'), ...args], {
          cwd: webDir, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'],
        })
        return { code: 0, out }
      } catch (e) {
        return { code: e.status, out: String(e.stdout || '') + String(e.stderr || '') }
      }
    }
    const common = ['--repo', repo, '--plugin', plugin, '--base', 'main', '--dist', path.join(root, 'nodist'), '--json']
    const allowed = run([...common, '--max-behind', '1'])
    assert.equal(allowed.code, 0, allowed.out)
    assert.match(allowed.out, /"status": "behind-allowed"/)
    assert.match(allowed.out, new RegExp('"pin": "' + b.slice(0, 7) + '"'))

    const tooFar = run([...common, '--max-behind', '0'])
    assert.equal(tooFar.code, 1, tooFar.out)
    assert.match(tooFar.out, /"status": "behind"/)

    // 把 pin 改成 c → 对齐。
    git(plugin, ['update-index', '--cacheinfo', '160000,' + c + ',core_system'])
    git(plugin, ['-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-q', '-m', 'pin-c'])
    const aligned = run([...common, '--max-behind', '0'])
    assert.equal(aligned.code, 0, aligned.out)
    assert.match(aligned.out, /"status": "aligned"/)
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})
