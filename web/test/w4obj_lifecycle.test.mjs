/* w4obj_lifecycle.test.mjs —— #74 ② 生命周期判定：只读对象不提供编辑入口。
 * 判定只取对象正文声明 + scheme 声明，零硬编码对象名单。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { OBJ_TERMINAL, editabilityOf, objTreeOf, objEditScreenHtml, objSessionModelOf } from '../src/screens/objects.js'

const ref = { kind: 'Task', scope: 'global', name: 't1', rv: 3 }

test('objTreeOf：纯 yaml / frontmatter 双形态均解析（坏 yaml=空树不抛）', () => {
  assert.equal(objTreeOf('kind: Task\nspec:\n  lifecycle: archived\n').spec.lifecycle, 'archived')
  assert.equal(objTreeOf('---\nkind: Task\nspec:\n  lifecycle: done\n---\n# 正文').spec.lifecycle, 'done')
  assert.deepEqual(objTreeOf('{{bad'), {})
})

test('editabilityOf：终态 lifecycle / status.phase 一律不可编辑（形态=已归档）', () => {
  for (const v of ['archived', 'done', 'retired', 'canceled', 'failed', 'landed']) {
    const g = editabilityOf(ref, 'kind: Task\nspec:\n  lifecycle: ' + v + '\n')
    assert.equal(g.editable, false, v)
    assert.equal(g.code, 'terminal', v)
    assert.equal(g.word, '已归档', v)
    assert.match(g.reason, /不提供编辑入口/)
  }
  const byPhase = editabilityOf(ref, 'kind: Task\nstatus:\n  phase: closed\n')
  assert.equal(byPhase.code, 'terminal')
})

test('editabilityOf：immutable / immutableNodes / archived / builtin 固定对象各自命中', () => {
  assert.equal(editabilityOf(ref, 'spec:\n  immutable: true\n').code, 'immutable')
  assert.equal(editabilityOf(ref, 'metadata:\n  immutable: true\n').code, 'immutable')
  assert.equal(editabilityOf(ref, 'spec:\n  immutableNodes: true\n').code, 'immutableNodes')
  assert.equal(editabilityOf(ref, 'status:\n  archived: true\n').code, 'archived')
  const fixed = editabilityOf({ kind: 'Workflow', scope: 'global', name: 'core-loop', rv: 1 }, 'kind: Workflow',
    { name: 'Workflow', kind: 'Workflow', builtin: true, builtinSet: ['core-loop'] })
  assert.equal(fixed.code, 'builtin')
  assert.equal(fixed.editable, false)
})

test('editabilityOf：无终态声明=可编辑；其他对象的 builtinSet 不误伤', () => {
  const g = editabilityOf(ref, 'kind: Task\nspec:\n  lifecycle: active\nstatus:\n  phase: running\n')
  assert.deepEqual(g, { editable: true, code: 'editable', word: '可编辑', reason: '' })
  const other = editabilityOf(ref, 'kind: Task\n', { name: 'Workflow', builtin: true, builtinSet: ['core-loop'] })
  assert.equal(other.editable, true)
  assert.equal(OBJ_TERMINAL.has('running'), false)
})

test('编辑屏：不可编辑对象无 composer / Apply / 会话；可编辑对象具备独立会话与分层编辑', () => {
  const locked = editabilityOf(ref, 'spec:\n  lifecycle: archived\n')
  const htmlLocked = objEditScreenHtml(ref, 'kind: Task\nspec:\n  lifecycle: archived\n', locked, objSessionModelOf([], ''), '')
  assert.match(htmlLocked, /已归档/)
  assert.doesNotMatch(htmlLocked, /data-objs-send|data-objs-apply|data-objs-text/, '锁定对象零编辑入口')
  assert.match(htmlLocked, /不提供编辑入口/)

  const editable = editabilityOf(ref, 'kind: Task\n')
  const htmlEdit = objEditScreenHtml(ref, 'kind: Task\n', editable, objSessionModelOf([], 'kind: Task\n'), '')
  assert.match(htmlEdit, /data-of-editor/)
  assert.match(htmlEdit, /data-of-open/)
  assert.match(htmlEdit, /data-obj-chat-edit/)
  assert.doesNotMatch(htmlEdit, /data-objs-text|data-objs-apply|doc-collab/)
  assert.doesNotMatch(htmlEdit, /Apply（无草稿）|已累积草稿|说明想怎么改/, '功能描述文案清零')
})

test('a builtin Workflow that explicitly allows node edits keeps its object chat editor', () => {
  const workflow = { kind: 'Workflow', scope: 'global', name: 'core-system-developer-loop', rv: 1 };
  const registry = { name: 'Workflow', builtin: true, builtinSet: [workflow.name] };
  const content = 'kind: Workflow\nspec:\n  immutableNodes: false\n  undeletable: true\n';
  const edit = editabilityOf(workflow, content, registry);
  assert.equal(edit.editable, true);
  assert.match(objEditScreenHtml(workflow, content, edit), /data-obj-chat-edit/);
});
