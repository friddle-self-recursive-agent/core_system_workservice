// issue158-version.test.mjs —— #158 版本构建注入 + 侧栏底角展示机械验收。
// ① esbuild define/version.json 注入（package version + git 短 sha + 构建时刻）；
// ② 前端词形 `Fio vX.Y.Z (短sha)`；缺席诚实「dev 未注入」；点击复制完整串；
// ③ /v1/version 运行期回读合并（injected=true 优先，缺项回退构建值）；
// ④ cored version 同口径回读 version。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import path from 'node:path'
import {
  versionInfo, normalizeVersionPayload, mergeVersion, versionLabel, fullVersionString,
} from '../src/core/build-version.js'

const here = path.dirname(fileURLToPath(import.meta.url))
const read = (p) => readFileSync(path.join(here, '..', p), 'utf8')

test('① esbuild：define 注入四符号 + dist/version.json 同步产出（git sha/构建时刻）', () => {
  const src = read('esbuild.mjs')
  for (const k of ['__FIO_VERSION__', '__FIO_COMMIT__', '__FIO_DESCRIBE__', '__FIO_BUILD__']) {
    assert.match(src, new RegExp(k), 'define ' + k + ' 在册')
  }
  assert.match(src, /rev-parse', '--short=7', 'HEAD'/, '短 sha 来自 git HEAD')
  assert.match(src, /describe', '--tags', '--always', '--dirty'/, 'describe 可追溯构建')
  assert.match(src, /version\.json/, '静态版本读面 version.json')
  assert.match(src, /package\.json/, '版本号唯一源=package.json')
})

test('② 展示词形：Fio vX.Y.Z (短sha)；semver 缺席=「Fio commit 短sha」不冒「未注入」；真缺席=dev 未注入，不编造（#385 词形修正）', () => {
  const full = versionLabel({ version: '0.1.0', shortCommit: 'b9b5708' })
  assert.equal(full, 'Fio v0.1.0 (b9b5708)')
  assert.equal(versionLabel({ version: 'v1.2.3', shortCommit: '' }), 'Fio v1.2.3', '已带 v 不重复')
  assert.equal(versionLabel({ version: '', shortCommit: 'abc1234' }), 'Fio commit abc1234',
    '#385：commit 已注入=「Fio commit 短sha」，不再误导为「未注入」')
  assert.equal(versionLabel({}), 'Fio dev 未注入', '双缺席=诚实缺口（保留品牌位）')
  const whole = fullVersionString({ version: '0.1.0', shortCommit: 'b9b5708', describe: 'v0.0.1-64-gb9b5708', buildTime: '2026-12-01T00:00:00Z' })
  assert.match(whole, /Fio v0\.1\.0 \(b9b5708\)/)
  assert.match(whole, /describe=v0\.0\.1-64-gb9b5708/)
  assert.match(whole, /built=2026-12-01T00:00:00Z/)
})

test('③ 运行期 /v1/version 载荷归一 + 合并：真注入优先、缺项回退构建值', () => {
  const rt = normalizeVersionPayload({ version: '0.2.0', shortCommit: 'deadbee', buildTime: '2026-12-02T00:00:00Z', injected: true })
  assert.equal(rt.injected, true)
  assert.equal(rt.version, '0.2.0')
  assert.equal(rt.shortCommit, 'deadbee')
  const merged = mergeVersion({ version: '0.1.0', shortCommit: 'b9b5708', buildTime: 'x', injected: true, source: 'build' }, rt)
  assert.equal(merged.version, '0.2.0', '运行期 bin 版本权威')
  assert.equal(merged.source, 'runtime')
  const absent = normalizeVersionPayload({ version: '', commit: '', shortCommit: '', injected: false, note: '版本未注入' })
  assert.equal(absent.injected, false)
  const fallback = mergeVersion({ version: '0.1.0', shortCommit: 'b9b5708', injected: true, source: 'build' }, absent)
  assert.equal(fallback.version, '0.1.0', '未注入不遮蔽构建值')
  assert.equal(fallback.source, 'build')
})

test('② 侧栏底角：版本按钮在 side-foot，点击复制完整串（零新组件）；#385 版本唯一展示=side-foot——首页版本行退役', () => {
  const main = read('src/main.js')
  assert.match(main, /class="side-foot-ver mono" data-build-ver/, '底角版本按钮')
  assert.match(main, /data-ver-full=/, '完整版本串入 data 属性')
  assert.match(main, /\[data-build-ver\]/, '点击委托复制')
  assert.match(main, /hydrateBuildVersion\(root\)/, '挂载期运行期回读')
  assert.match(main, /api\.version\(\)/, '复用 #107 GET /v1/version')
  const css = read('styles/base.css')
  assert.match(css, /\.side-foot-ver/, '底角样式在册')
  const home = read('src/screens/home.js')
  assert.doesNotMatch(home, /home-build|data-home-version|data-home-commit/,
    '#385：首页不再复读版本（唯一展示=side-foot 底角钮）')
  assert.doesNotMatch(read('styles/home.css') + read('styles/theme-dsh.css'), /\.home-build\b/,
    '#385：首页版本行版型随退场，样式不再在册')
})

test('④ cored version：version= 与 commit/built 同源回读（未注入省略，不伪造）', () => {
  const go = read('../cmd/cored/version.go')
  assert.match(go, /cored version=%s commit=%s built=%s/, '注入时回读 version')
  assert.match(go, /strings\.EqualFold\(v, "unknown"\)/, 'unknown=缺口不冒充')
})
