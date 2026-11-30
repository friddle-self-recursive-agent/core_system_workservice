/* w4obj_list.test.mjs —— #74 ① 清单屏纯函数验收：过滤 / 分页 / 标号 / 在册 N；
 * tag 过滤取正文 tags（缺席=不命中，不冒充）；不可编辑对象清单标不可编辑。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { objlistFilters, objlistRows, objlistScreenHtml } from '../src/screens/objects.js'

const objs = [
  { kind: 'Goal', scope: 'global', name: 'zeta', rv: 1 },
  { kind: 'Goal', scope: 'systems/dev', name: 'alpha', rv: 2 },
  { kind: 'Agent', scope: 'global', name: 'core', rv: 3 },
  { kind: 'Task', scope: 'global', name: 'build', rv: 4 },
]
function tagIndex() {
  const m = new Map()
  m.set('Goal|global|zeta|1', { tags: ['domain:core'], service: 'global', content: '' })
  m.set('Goal|systems/dev|alpha|2', { tags: ['domain:dev'], service: 'dev', content: '' })
  m.set('Agent|global|core|3', { tags: ['mech:agent'], service: 'global', content: '' })
  m.set('Task|global|build|4', { tags: ['domain:core'], service: 'global', content: '' })
  return m
}
const ctx = { store: { kinds: () => [] } }

test('objlistFilters：参数与本地态合并，page 至少 1', () => {
  assert.deepEqual(objlistFilters({ kind: 'Goal', page: undefined }, { tag: 'core', page: 3 }),
    { kind: 'Goal', scope: '', tag: 'core', q: '', service: '', page: 3 })
  assert.equal(objlistFilters({}, { page: 0 }).page, 1)
})

test('objlistRows：kind/scope/tag/q 过滤 + 序号 + 稳定键', () => {
  const all = objlistRows(objs, { kind: '', scope: '', tag: '', q: '', page: 1 }, ctx, tagIndex())
  assert.equal(all.registered, 4)
  assert.equal(all.total, 4)
  assert.deepEqual(all.rows.map((r) => r.no), [1, 2, 3, 4])
  assert.equal(all.rows[0].key, 'Agent|global|core|3', '声明排序：kind 桶序 + 名字')

  const byKind = objlistRows(objs, { kind: 'Goal' }, ctx, tagIndex())
  assert.deepEqual(byKind.rows.map((r) => r.ref.name), ['zeta', 'alpha'])
  const byScope = objlistRows(objs, { scope: 'global' }, ctx, tagIndex())
  assert.equal(byScope.total, 3)
  const byTag = objlistRows(objs, { tag: 'core' }, ctx, tagIndex())
  assert.deepEqual(byTag.rows.map((r) => r.ref.name), ['zeta', 'build'], 'tag=core 命中裸名与带前缀')
  const miss = objlistRows(objs, { tag: 'nope' }, ctx, tagIndex())
  assert.equal(miss.total, 0, 'tag 零命中=空清单，不冒充全量')
})

test('objlistRows：跨页序号稳定，pages 计算有界', () => {
  const rows = Array.from({ length: 25 }, (_, i) => ({ kind: 'Doc', scope: 'global', name: 'd' + i, rv: 1 }))
  const p1 = objlistRows(rows, { kind: 'Doc', page: 1 }, ctx, new Map())
  const p2 = objlistRows(rows, { kind: 'Doc', page: 2 }, ctx, new Map())
  assert.equal(p1.rows.length, 20)
  assert.equal(p2.rows.length, 5)
  assert.equal(p2.rows[0].no, 21, '第二页的首行=21（跨页连续标号）')
  assert.equal(p2.pages, 2)
})

test('objlistScreenHtml：过滤区 / 标号 / 在册 N / 当前页 / 行链接均在场', () => {
  const view = objlistRows(objs, { kind: '', scope: '', tag: '', q: '', page: 1 }, ctx, tagIndex())
  const html = objlistScreenHtml(view, { kindValues: ['Agent', 'Goal', 'Task'], scopeValues: ['global'], tagValues: ['core'], q: '' }, null)
  assert.match(html, /data-objs-kind/)
  assert.match(html, /data-objs-scope/)
  assert.match(html, /data-objs-tag/)
  assert.match(html, /#1/, '标号')
  assert.match(html, /在册 4/, '在册 N 显式')
  assert.match(html, /第 1 页 · 共 1 页/, '分页=上一页/下一页 + 计数词形')
  assert.doesNotMatch(html, /当前页\s*\d+\s*\/\s*\d+/, '裸「1/16」词形清零 (#123)')
  assert.doesNotMatch(html, /可编辑/, '普遍态「可编辑」徽章噪音清零 (#123)')
  assert.match(html, /data-go="obj\/Agent\/global\/core"/, '点行进 #/obj 编辑')
  assert.match(html, /data-objs-page="next"/, '分页按钮')
})
