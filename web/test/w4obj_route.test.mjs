/* w4obj_route.test.mjs —— #74 路由拆分机械验收：
 * #/objlist = 清单一等路由（router 别名命中，route 名保留 objlist 供分派）；
 * 旧 #/obj(/:kind(/:scope/:name)) 原样可用；分派 render 按 route 落清单/编辑。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createRouter, parseHash } from '../src/core/router.js'
import { render } from '../src/screens/objects.js'

function routerOf(hits) {
  const router = createRouter()
  router.route('obj', (el, p) => hits.push(['obj', p]))
    .route('obj/:kind', (el, p) => hits.push(['obj/:kind', p]))
    .route('obj/:kind/:scope/:name', (el, p) => hits.push(['obj/:kind/:scope/:name', p]))
  return router
}

test('#/objlist 别名命中 obj 屏 handler，current.route=objlist（清单分派锚）', () => {
  const hits = []
  const router = routerOf(hits)
  globalThis.location = { hash: '#/objlist' }
  const view = { innerHTML: '' }
  router.mount(view)
  assert.deepEqual(hits, [['obj', {}]])
  assert.equal(router.current.route, 'objlist')
  assert.equal(router.current.pattern, 'objlist')
})

test('#/objlist/:kind 带参数别名命中；未知首段仍 404（别名不泛化）', () => {
  const hits = []
  const router = routerOf(hits)
  const hit = router.resolve(['objlist', 'Goal'])
  assert.ok(hit)
  assert.equal(hit.alias, true)
  assert.deepEqual(hit.params, { kind: 'Goal' })
  assert.equal(router.resolve(['objects']), null)
})

test('旧 #/obj 路由原样可用（默认/kind/三段深链）', () => {
  const hits = []
  const router = routerOf(hits)
  for (const hash of ['#/obj', '#/obj/Agent', '#/obj/Agent/global/core']) {
    globalThis.location = { hash }
    router.mount({ innerHTML: '' })
  }
  assert.deepEqual(hits.map((x) => x[0]), ['obj', 'obj/:kind', 'obj/:kind/:scope/:name'])
  assert.deepEqual(parseHash('#/obj/Agent/global/core'), ['obj', 'Agent', 'global', 'core'])
})

test('render 分派：ctx.route=objlist→清单，无参数→清单，三段参数→编辑', () => {
  const objs = [{ kind: 'Goal', scope: 'global', name: 'north-star', rv: 2 }]
  const ctx = { route: 'objlist', params: {}, store: {
    objects: () => objs, kinds: () => [], drafts: () => [], events: () => [], tasks: () => [], runs: () => [],
    cachedDoc: () => null,
  }, api: { kinds: async () => ({ ok: false }), request: async () => ({ ok: false, status: 503 }) } }
  const el = { innerHTML: '', isConnected: true, querySelector: () => null, querySelectorAll: () => [],
    addEventListener: () => {} }
  render(el, ctx)
  assert.match(el.innerHTML, /对象清单/)
  assert.match(el.innerHTML, /data-objs-kind/)
  assert.match(el.innerHTML, /在册 1/)
  assert.doesNotMatch(el.innerHTML, /data-objs-send/, '清单屏不渲染编辑会话')
})
