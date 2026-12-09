/* w4obj_session.test.mjs —— #74 ② session 编辑范式：草稿累积 / diff / 人工 Apply 唯一入口。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { sessionDraftsOf, objSessionModelOf, objEditScreenHtml } from '../src/screens/objects.js'

const ref = { kind: 'Goal', scope: 'global', name: 'north-star', rv: 5 }
const base = 'apiVersion: core/v1\nkind: Goal\nmetadata:\n  name: north-star\nspec:\n  title: old\n'

function assistant(text) { return { kind: 'assistant', seq: 1, text } }

test('sessionDraftsOf：只收含完整声明的 yaml 块；重复草稿不累加重影', () => {
  const rows = [
    { kind: 'user', text: '改标题' },
    assistant('说明\n```yaml\n' + base.replace('old', 'v1') + '\n```'),
    assistant('无代码块'),
    assistant('```yaml\n' + base.replace('old', 'v1') + '\n```'),
    assistant('```yaml\n' + base.replace('old', 'v2') + '\n```'),
  ]
  const drafts = sessionDraftsOf(rows)
  assert.equal(drafts.length, 2)
  assert.match(drafts[0], /title: v1/)
  assert.match(drafts[1], /title: v2/)
})

test('objSessionModelOf：草稿选中 / diff hunks / changed 判别（无草稿不冒充变更）', () => {
  const rows = [assistant('```yaml\n' + base.replace('old', 'v1') + '\n```')]
  const m = objSessionModelOf(rows, base, 0)
  assert.equal(m.active, 0)
  assert.equal(m.changed, true)
  assert.ok(m.hunks >= 1)
  assert.match(m.next, /title: v1/)
  const none = objSessionModelOf([], base, 3)
  assert.equal(none.active, -1)
  assert.equal(none.changed, false)
  assert.equal(none.next, '')
  const beyond = objSessionModelOf(rows, base, 99)
  assert.equal(beyond.active, 0, '越界 active 收敛至末份')
})

test('编辑屏：左成品 / 右会话 / 草稿栈 / Apply 吸底按钮在场', () => {
  const rows = [assistant('```yaml\n' + base.replace('old', 'v1') + '\n```')]
  const m = objSessionModelOf(rows, base, 0)
  const html = objEditScreenHtml(ref, base, { editable: true, word: '可编辑', reason: '' }, m, '')
  assert.match(html, /class="doc-layout"/)
  assert.match(html, /class="doc-main"/, '左成品')
  assert.match(html, /data-objs-transcript/, '右会话')
  assert.match(html, /data-objs-draft="0"/, '草稿栈')
  assert.match(html, /data-objs-draft-n>1 条草稿</, '草稿数带词形（#186 裸 0 修复）')
  assert.match(html, /Apply · 1/, 'Apply 吸底带变更数')
  assert.doesNotMatch(html, / disabled>/, '有草稿=Apply 可用')
})

test('编辑屏：已终态对象仍可见成品，但无会话/草稿/Apply 入口', () => {
  const gate = { editable: false, code: 'terminal', word: '已归档', reason: '生命周期已结束（archived）——不提供编辑入口' }
  const html = objEditScreenHtml(ref, base, gate, objSessionModelOf([], base), '')
  assert.match(html, /已归档/)
  assert.match(html, /class="doc-main"/, '成品可见只读')
  assert.doesNotMatch(html, /data-objs-transcript|data-objs-draft|data-objs-apply|data-objs-send/)
})
