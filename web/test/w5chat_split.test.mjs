// w5chat_split.test.mjs —— #84 R-ENG-7 chat.js 零语义拆分验收探针。
// 断言四项：① 每个拆分文件 ≤800 行；② chat.js 导出面与 HEAD 逐名一致；
// ③ chat-*.js 依赖图单向无环（且无任何模块反向 import 门面）；
// ④ 顶层函数体按 fixture（#84 HEAD + 历次批次再生）逐字比对（SHA-256 逐名）；
//    intentionalDrifts 记账随批更新（#207 render/清单两级路由）。零 DOM，node 直测。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import path from 'node:path'

const here = path.dirname(fileURLToPath(import.meta.url))
const screens = path.resolve(here, '../src/screens')
const FILES = [
  'chat.js', 'chat-state.js', 'chat-stage.js', 'chat-dock.js', 'chat-apply.js', 'chat-stream.js',
]
const read = (f) => readFileSync(path.join(screens, f), 'utf8')
const text = Object.fromEntries(FILES.map((f) => [f, read(f)]))
const lines = Object.fromEntries(FILES.map((f) => [f, text[f].split('\n')]))
const fixture = JSON.parse(readFileSync(path.join(here, 'w5chat_head_hashes.json'), 'utf8'))

// ---- helpers ---------------------------------------------------------------

/** 函数体结束行：单行函数即声明行自身；否则第一条列 0 的 `}`（与 HEAD fixture 生成同口径）。 */
function bodyEnd(ls, start) {
  const opens = (ls[start].match(/\{/g) || []).length
  const closes = (ls[start].match(/\}/g) || []).length
  if (opens && opens === closes) return start
  for (let i = start + 1; i < ls.length; i += 1) if (ls[i] === '}') return i
  return -1
}

/** 顶层函数声明 → 逐字函数体（与 HEAD fixture 生成脚本同口径）。 */
function functionBodies(src) {
  const ls = src.split('\n')
  const out = new Map()
  const decl = /^(?:export )?(?:async )?function ([A-Za-z_$][\w$]*)\s*\(/
  for (let i = 0; i < ls.length; i += 1) {
    const m = decl.exec(ls[i])
    if (!m) continue
    const j = bodyEnd(ls, i)
    assert.ok(j >= i, `unclosed function ${m[1]} @ line ${i + 1}`)
    const body = ls.slice(i, j + 1).join('\n').replace(/^export /, '')
    assert.ok(!out.has(m[1]), `duplicate function ${m[1]}`)
    out.set(m[1], body)
  }
  return out
}

/** 导出名集合：export function/const/let/class + export {…} [from …]（含多行块）。 */
function exportNames(src) {
  const out = new Set()
  for (const m of src.matchAll(/^export\s+(?:async\s+)?function\s+([A-Za-z_$][\w$]*)/gm)) out.add(m[1])
  for (const m of src.matchAll(/^export\s+(?:const|let|var|class)\s+([A-Za-z_$][\w$]*)/gm)) out.add(m[1])
  for (const m of src.matchAll(/^export\s*\{([^}]*)\}(?:\s*from\s*['"][^'"]+['"])?\s*;/gm)) {
    for (const part of m[1].split(',')) {
      const n = part.trim().split(/\s+as\s+/).pop().trim()
      if (n) out.add(n)
    }
  }
  return out
}

/** chat-*.js 之间的依赖边（import … from 与 export … from 都算）。 */
function edges(src) {
  const out = new Set()
  for (const m of src.matchAll(/(?:import|export)\s[^;]*?from\s*['"]\.\/(chat[\w.-]*\.js)['"]/g)) out.add(m[1])
  for (const m of src.matchAll(/^import\s*['"]\.\/(chat[\w.-]*\.js)['"]/gm)) out.add(m[1])
  return [...out]
}

// ---- tests -----------------------------------------------------------------

test('w5chat ① R-ENG-7：门面与全部拆分模块均 ≤800 行（lint/max-file-lines 同口径）', () => {
  for (const f of FILES) {
    const n = lines[f].length - (lines[f].at(-1) === '' ? 1 : 0)
    // verify 增量预警（issue #84 建议 2 的文件内代理：文件互斥表不含 verify gate 源码，
    // 故在本 w5chat_ 探针里落地——>750 warn、>800 硬拦，防「每批加一点终成超限」）。
    if (n > 750) process.emitWarning(`w5chat 增量预警：${f} 已 ${n} 行，逼近 R-ENG-7 800 行红线`)
    assert.ok(n <= 800, `${f} ${n} 行 > 800（R-ENG-7 红线）`)
  }
  assert.ok(lines['chat.js'].length <= 800)
})

test('w5chat ② 导出面精确一致：门面导出名与 fixture 逐名相等（不丢不多；#207 后 40 项）', async () => {
  assert.equal(fixture.head, 'b856d1b', 'fixture 必须来自拆分前 HEAD')
  assert.equal(fixture.exports.length, 40, '#207 清单两级路由函数入册（listAgentOf/filterByAgent）、侧栏开合函数退役')
  const got = [...exportNames(text['chat.js'])].sort()
  assert.deepEqual(got, fixture.exports)
  // 逐名可解析（re-export 目标真实存在，不是死导出）
  const surface = await import('../src/screens/chat.js')
  for (const n of fixture.exports) assert.ok(n in surface, `export ${n} 不可解析`)
})

test('w5chat ③ 依赖单向无环：模块不 import 门面，chat-*.js 子图 DFS 无环', () => {
  const graph = Object.fromEntries(FILES.map((f) => [f, edges(text[f]).filter((x) => x !== f && FILES.includes(x))]))
  for (const f of FILES.slice(1)) {
    assert.ok(!graph[f].includes('chat.js'), `${f} 反向 import chat.js——拆分后必须单向`)
  }
  // 预期单向链：state ← stage/apply ← dock ← stream ← 门面；任何环都判失败。
  const seen = new Set()
  const stack = new Set()
  const walk = (n) => {
    assert.ok(!stack.has(n), `依赖成环：${[...stack, n].join(' → ')}`)
    if (seen.has(n)) return
    seen.add(n); stack.add(n)
    for (const nx of graph[n] || []) walk(nx)
    stack.delete(n)
  }
  for (const f of FILES) walk(f)
  assert.equal(seen.size, FILES.length)
})

test('w5chat ④ 函数体逐字相同：84 函数 SHA-256 逐名命中（#84 基线 + 历次批次再生；fixture 随批再生）', () => {
  const all = new Map()
  for (const f of FILES) {
    for (const [name, body] of functionBodies(text[f])) {
      assert.ok(!all.has(name), `函数 ${name} 在 ${f} 与 ${all.get(name)?.file} 重复`)
      all.set(name, { file: f, hash: createHash('sha256').update(body).digest('hex') })
    }
  }
  assert.equal(fixture.count, 87, '#84 基线 + 历次批次再生；#256 探活/未就绪两函数入册；#451 链锚挂载入册')
  assert.equal(all.size, fixture.count, `函数数不符：当前 ${all.size} / HEAD ${fixture.count}`)
  for (const [name, want] of Object.entries(fixture.hashes)) {
    const got = all.get(name)
    assert.ok(got, `HEAD 函数 ${name} 在拆分后缺失`)
    assert.equal(got.hash, want, `函数 ${name}（${got.file}）函数体与 HEAD 不一致`)
  }
})

test('w5chat ⑤ 门面仍是可执行入口：render/list 两级路由函数为函数，模块导出可经门面触达', async () => {
  const chat = await import('../src/screens/chat.js')
  assert.equal(typeof chat.render, 'function')
  assert.equal(chat.defaultSideOpen, undefined, '#207 侧栏开合形态退役')
  assert.equal(chat.sessionOpenRoute('s-1'), 'session/s-1', '清单行→详情深链')
  assert.match(chat.chatListShellHtml(), /data-cc-list/, 'list 全屏页骨架在册')
  assert.equal(typeof chat.stageTabModel, 'function')  // chat-stage.js re-export
  assert.equal(typeof chat.dockBodyHtml, 'function')   // chat-dock.js re-export
  assert.equal(typeof chat.applyModelOf, 'function')   // chat-apply.js re-export
  assert.equal(typeof chat.applyIncremental, 'function') // chat-stream.js re-export
})
