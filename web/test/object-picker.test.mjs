// object-picker.test.mjs —— #15 对象切换器纯逻辑验收：归属系统（ownerRefs/scope）、
// 声明排序（kind 桶序+name 字典序）、四维过滤、分页有界与显式截断计数。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  serviceOfScope, serviceOfDoc, serviceOfRef, sortedObjectRefs,
  filterObjectRefs, pageObjectRefs, mergeObjectRefs, PICKER_PAGE, PICKER_CAP,
} from '../src/screens/objects.js'

const refs = [
  { kind: 'Agent', scope: 'global', name: 'zeta', rv: 1 },
  { kind: 'Agent', scope: 'global', name: 'alpha', rv: 1 },
  { kind: 'Workflow', scope: 'systems/dev', name: 'build', rv: 2 },
  { kind: 'Provider', scope: 'global', name: 'openai', rv: 1 },
]

test('serviceOfScope：global/builtin 原词，systems/<s> 取系统段', () => {
  assert.equal(serviceOfScope('global'), 'global')
  assert.equal(serviceOfScope('builtin'), 'builtin')
  assert.equal(serviceOfScope('systems/developer-system/ci'), 'developer-system')
  assert.equal(serviceOfScope(''), 'global')
})

test('serviceOfDoc：正文 ownerRefs 的 ServiceDesc/ServiceInstance 归属优先（两词形）', () => {
  const md = '---\nownerRefs: [{kind: ServiceDesc, name: developer-system}]\n---\n# 正文'
  assert.equal(serviceOfDoc(md), 'developer-system')
  assert.equal(serviceOfDoc('metadata:\n  ownerRefs: [ServiceInstance/global/ci-runner]\nspec: {}\n'), 'ci-runner')
  assert.equal(serviceOfDoc('metadata: {ownerRefs: [{kind: Agent, name: core-headless}]}\n'), '')
})

test('serviceOfRef：ownerRefs 现读命中优先，缺席按 scope 推，索引可复用', () => {
  const cache = new Map()
  assert.equal(serviceOfRef(refs[2], null, cache), 'dev')
  cache.set('Workflow|systems/dev|build|2', 'developer-system')
  assert.equal(serviceOfRef(refs[2], null, cache), 'developer-system')
  const ctx = { store: { cachedDoc: () => ({ content: 'metadata:\n  ownerRefs: [{kind: ServiceDesc, name: explorer}]\n' }) } }
  assert.equal(serviceOfRef({ kind: 'Rule', scope: 'global', name: 'r', rv: 1 }, ctx, new Map()), 'explorer')
})

test('sortedObjectRefs：scheme kind 桶序 + name 字典序，未知 kind 殿后（不靠 Go map 键序）', () => {
  const rows = sortedObjectRefs([refs[0], refs[2], refs[1], refs[3], { kind: 'Mystery', scope: 'global', name: 'a' }],
    ['Provider', 'Agent', 'Workflow'])
  assert.deepEqual(rows.map((r) => r.kind + '/' + r.name), [
    'Provider/openai', 'Agent/alpha', 'Agent/zeta', 'Workflow/build', 'Mystery/a',
  ])
})

test('filterObjectRefs：kind + scope + service + 关键词四维过滤（大小写不敏感）', () => {
  const svc = (o) => (o.kind === 'Workflow' ? 'developer-system' : 'global')
  assert.deepEqual(filterObjectRefs(refs, { kind: 'Agent' }, svc).map((r) => r.name), ['zeta', 'alpha'])
  assert.deepEqual(filterObjectRefs(refs, { scope: 'global' }, svc).map((r) => r.name), ['zeta', 'alpha', 'openai'])
  assert.deepEqual(filterObjectRefs(refs, { service: 'developer-system' }, svc).map((r) => r.name), ['build'])
  assert.deepEqual(filterObjectRefs(refs, { q: 'ALPHA' }, svc).map((r) => r.name), ['alpha'])
  assert.deepEqual(filterObjectRefs(refs, { kind: 'Agent', q: 'global' }, svc).map((r) => r.name), ['zeta', 'alpha'])
  assert.equal(filterObjectRefs(refs, { q: '不存在' }, svc).length, 0)
})

test('mergeObjectRefs：REST 清单补快照外对象，同键以快照为先不重复', () => {
  const snap = [{ kind: 'Agent', scope: 'global', name: 'a', rv: 2 }]
  const rest = { Agent: [
    { kind: 'Agent', scope: 'global', name: 'a', rv: 3 },
    { kind: 'Agent', scope: 'global', name: 'b', rv: 1 },
  ] }
  const out = mergeObjectRefs(snap, rest)
  assert.equal(out.length, 2)
  assert.equal(out[0].rv, 2, '快照版本权威')
  assert.equal(out[1].name, 'b')
})

test('pageObjectRefs：分页 next 游标 + 到顶留 hidden 显式计数（零静默截断）', () => {
  const all = Array.from({ length: 55 }, (_, i) => ({ name: 'o' + i }))
  const p1 = pageObjectRefs(all, 0, PICKER_PAGE, PICKER_CAP)
  assert.equal(p1.rows.length, PICKER_PAGE)
  assert.equal(p1.next, PICKER_PAGE)
  assert.equal(p1.hidden, 35)
  const p3 = pageObjectRefs(all, 40, PICKER_PAGE, PICKER_CAP)
  assert.equal(p3.rows.length, 15)
  assert.equal(p3.next, null)
  assert.equal(p3.hidden, 0)
  // 硬上限：超过 PICKER_CAP 显式标注（用户可据提示缩小范围）。
  const huge = Array.from({ length: PICKER_CAP + 12 }, (_, i) => ({ name: 'x' + i }))
  const cap = pageObjectRefs(huge, PICKER_CAP - 5, 20, PICKER_CAP)
  assert.equal(cap.rows.length, 5)
  assert.equal(cap.next, null)
  assert.equal(cap.hidden, 12)
  assert.equal(cap.capped, true)
})
