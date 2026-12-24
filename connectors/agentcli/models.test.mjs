import { test } from 'node:test'
import assert from 'node:assert/strict'
import { EventEmitter } from 'node:events'
import { PassThrough } from 'node:stream'
import { listModels } from './models.mjs'

function child() {
  return Object.assign(new EventEmitter(), {
    stdin: new PassThrough(), stdout: new PassThrough(),
    kill() { this.stdout.end(); this.emit('close', 0) },
  })
}

test('Codex uses only initialize and paginated model/list', async () => {
  const methods = []
  const result = await listModels('codex', {}, (bin, args) => {
    assert.equal(bin, 'codex')
    assert.deepEqual(args, ['app-server'])
    const proc = child()
    proc.stdin.on('data', data => {
      const { id, method, params } = JSON.parse(data)
      methods.push(method)
      if (!id) return
      const result = id === 1 ? {} : params.cursor
        ? { data: [{ model: 'last' }] }
        : { data: [{ model: 'first' }, { id: 'hide', hidden: true }], nextCursor: 'p2' }
      proc.stdout.write(JSON.stringify({ id, result }) + '\n')
    })
    return proc
  })
  assert.deepEqual(result.models, ['first', 'last'])
  assert.deepEqual(methods, ['initialize', 'initialized', 'model/list', 'model/list'])
})

test('native lists ignore diagnostics and require a successful exit', async () => {
  const cases = [
    ['cursor', 'agent', '--list-models', 'Available models:\nmodel-1 - Model One\nmodel-2 (default)\n', ['model-1','model-2']],
    ['opencode', 'opencode', 'models', 'warn: old cli\np/m\np/m\nq/n\n', ['p/m','q/n']],
  ]
  for (const [backend, binary, flag, text, models] of cases) {
    const fake = status => (bin, args) => {
      assert.equal(bin, binary)
      assert.deepEqual(args, [flag])
      const proc = child()
      setImmediate(() => { proc.stdout.end(text); proc.emit('close', status) })
      return proc
    }
    assert.deepEqual((await listModels(backend, {}, fake(0))).models, models)
    await assert.rejects(listModels(backend, {}, fake(1)))
  }
})
