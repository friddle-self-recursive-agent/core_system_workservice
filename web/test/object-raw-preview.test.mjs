import test from 'node:test'
import assert from 'node:assert/strict'
import { objEditScreenHtml, objSessionModelOf } from '../src/screens/objects.js'

test('object edit keeps manual text in preview, with display and read-only views protected', () => {
  const ref = { kind: 'Scheme', name: 'sample', scope: 'builtin', rv: 8 }
  const original = 'kind: Scheme\n'
  const next = 'kind: Scheme\ntitle: "</textarea><script>x</script>"\n'
  const session = objSessionModelOf([], original, 0, next)
  assert.equal(session.changed, true)
  assert.equal(session.next, next)
  const html = (editable, viewing) => objEditScreenHtml(ref, next, { editable }, session, '', '', '', 'obj', viewing)
  assert.match(html(true, false), /data-of-open/)
  assert.doesNotMatch(html(true, false), /<script>x/)
  assert.doesNotMatch(html(true, true), /data-of-open|<script>x/)
  assert.match(html(true, true), /<details class="workspace-surface of-panel of-original" open>[\s\S]*&lt;script&gt;x/)
  assert.doesNotMatch(html(false, false), /data-of-open/)
})
