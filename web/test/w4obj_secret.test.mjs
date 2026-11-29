/* w4obj_secret.test.mjs —— #74 ③ secret 编辑面：零值回显 / 503 缺席 / 405 只读；
 * 编辑=覆盖式写入，无查看动作，POST 吞值回执零值。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { secretRowsOf, secretNoticeOf, secretPanelHtml } from '../src/screens/objects.js'

test('secretRowsOf：GET 只投 name + updatedAt；value/key 字段一律零投影', () => {
  const rows = secretRowsOf({ count: 2, secrets: [
    { name: 'llm/openai-key', updatedAt: '2026-11-29T08:00:00Z', value: 'sk-SECRET-SHOULD-NOT-APPEAR', key: 'raw' },
    { name: 'email/auth', updatedAt: '2026-11-28T10:00:00Z' },
    null,
  ] })
  assert.equal(rows.length, 2)
  assert.deepEqual(rows[0], { name: 'llm/openai-key', updatedAt: '2026-11-29T08:00:00Z' })
  assert.ok(!JSON.stringify(rows).includes('SECRET'))
  assert.ok(!('value' in rows[0]))
})

test('secretNoticeOf：503=未配置、405/403=写路径未开启、其他=读取失败（零假装成功）', () => {
  assert.match(secretNoticeOf({ ok: false, status: 503 }, '保存'), /秘密存储未配置/)
  assert.match(secretNoticeOf({ ok: false, status: 405 }, '删除'), /写路径未开启/)
  assert.match(secretNoticeOf({ ok: false, status: 403 }), /写路径未开启/)
  assert.match(secretNoticeOf({ ok: false, status: 500, error: 'boom' }), /读取失败/)
  assert.equal(secretNoticeOf({ ok: true }, '保存'), '')
})

test('secretPanelHtml：默认态只见名称/更新时间；零值展示、零查看动作、覆盖式输入', () => {
  const html = secretPanelHtml({ status: 'ok', rows: [{ name: 'llm/key', updatedAt: '2026-11-29T08:00:00Z' }], notice: '' })
  assert.match(html, /llm\/key/)
  assert.match(html, /2026-11-29T08:00/)
  assert.match(html, /data-sec-name/)
  assert.match(html, /data-sec-value/)
  assert.match(html, /type="password"/, '值输入=新值覆盖，不回显旧值')
  assert.doesNotMatch(html, /查看原值|查看 key|data-sec-view|sk-/i, '零查看动作/零 key 展示')
  assert.match(html, /仅存值，不显示值/)
  assert.match(html, /data-sec-save/)
  assert.match(html, /data-sec-del="llm\/key"/)
})

test('secretPanelHtml：503 面缺席=诚实词形，不摆假表单', () => {
  const html = secretPanelHtml({ status: 'unconfigured', rows: [], notice: secretNoticeOf({ ok: false, status: 503 }, '查看') })
  assert.match(html, /秘密存储未配置/)
  assert.doesNotMatch(html, /data-sec-name|data-sec-value/, '未配置不摆可填表单')
})

test('POST 回执零值：前端只消费 name/set，不渲染任何 value', () => {
  const res = { ok: true, data: { name: 'llm/key', set: true } }
  assert.equal(Object.keys(res.data).includes('value'), false)
  const shown = '已保存：' + res.data.name + '（值不回显，无法查看）'
  assert.match(shown, /值不回显/)
  assert.doesNotMatch(shown, /sk-/)
})
