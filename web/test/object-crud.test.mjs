// object-crud.test.mjs —— #17 对象工作台 CRUD 前端验收：新建骨架 / 保存载荷乐观锁 /
// 删除逐字确认 / REST 清单与删除封装（URL 参数+主体头+错误判别联合）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { applyPayloadOf, objectSkeleton, deleteNameMatches } from '../src/screens/objects.js'
import { createApi } from '../src/core/api.js'

test('objectSkeleton：kind/scope/name 显式，spec 留空由 scheme 校验，必填段提示', () => {
  const yaml = objectSkeleton('Task', 'global', 'my-task', { requiredSections: ['背景', '验收'] })
  assert.match(yaml, /^# 新对象骨架/)
  assert.match(yaml, /kind: Task/)
  assert.match(yaml, /name: "my-task"/)
  assert.match(yaml, /scope: "global"/)
  assert.match(yaml, /必填章节: 背景, 验收/)
  assert.match(yaml, /spec: \{\}/)
  // 名字含冒号/空格也保持合法 YAML 引号标量。
  assert.match(objectSkeleton('Agent', 'global', 'a: b'), /name: "a: b"/)
})

test('applyPayloadOf：新建 rv=0，编辑携带 face rv，字段管理器/理由显式', () => {
  const create = applyPayloadOf({ kind: 'Agent', scope: 'global', name: 'x', rv: 0 }, 'kind: Agent\n', 'console:object-create', 'create:x')
  assert.equal(create.resourceVersion, 0)
  assert.equal(create.fieldManager, 'console:object-create')
  assert.equal(create.reasonRef, 'create:x')
  const edit = applyPayloadOf({ kind: 'Agent', scope: 'global', name: 'x', rv: 7 }, 'kind: Agent\n', 'console:object-apply', 'apply:x')
  assert.equal(edit.resourceVersion, 7, '编辑必须带乐观锁期望')
})

test('deleteNameMatches：逐字回显才放行（空串/别名/大小写不猜）', () => {
  assert.equal(deleteNameMatches('core-headless', 'core-headless'), true)
  assert.equal(deleteNameMatches(' core-headless ', 'core-headless'), true)
  assert.equal(deleteNameMatches('Core-Headless', 'core-headless'), false)
  assert.equal(deleteNameMatches('', 'core-headless'), false)
  assert.equal(deleteNameMatches('core-headless', ''), false)
})

test('api.listObjects / deleteObject：scope 恒显式，expectRV 与主体头透传，409 显式失败', async () => {
  const calls = []
  const prev = global.fetch
  global.fetch = async (url, opts) => {
    calls.push({ url: String(url), opts })
    if (String(url).includes('expectRV=9')) return { ok: false, status: 409, text: async () => '{"error":"乐观锁冲突"}' }
    return { ok: true, status: 200, text: async () => '{"deleted":true}' }
  }
  try {
    const api = createApi('/base')
    const listed = await api.listObjects('Agent', 'global')
    assert.equal(listed.ok, true)
    assert.equal(calls[0].url, '/base/v1/objects/Agent?scope=global')
    const ok = await api.deleteObject('Agent', 'systems/dev', 'core-headless', 3, {
      fieldManager: 'console:delete', reasonRef: 'page', headers: { 'X-Core-Subject': '{"user":"tester"}' },
    })
    assert.equal(ok.ok, true)
    assert.equal(calls[1].opts.method, 'DELETE')
    assert.match(calls[1].url, /v1\/objects\/Agent\/core-headless\?scope=systems%2Fdev/)
    assert.match(calls[1].url, /expectRV=3/)
    assert.match(calls[1].url, /fieldManager=console%3Adelete/)
    assert.equal(calls[1].opts.headers['X-Core-Subject'], '{"user":"tester"}')
    const clash = await api.deleteObject('Agent', 'global', 'x', 9)
    assert.equal(clash.ok, false)
    assert.equal(clash.status, 409)
    assert.match(clash.error, /冲突/)
    // rv=0 不设防：查询串不带 expectRV。
    await api.deleteObject('Agent', 'global', 'x', 0)
    assert.ok(!calls[3].url.includes('expectRV'))
  } finally {
    global.fetch = prev
  }
})
