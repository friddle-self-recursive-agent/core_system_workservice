import { spawn } from 'node:child_process'
import { createInterface } from 'node:readline'
import { stripVTControlCharacters } from 'node:util'

// Never invoke a prompt command, create a thread, or return native diagnostics.
export async function listModels(backend, env, launch = spawn) {
  const codex = backend === 'codex'
  const cursor = backend === 'cursor'
  if (!codex && !cursor && backend !== 'opencode') throw new Error('Unsupported model catalogue')
  const child = launch(cursor ? 'agent' : backend, codex ? ['app-server'] : cursor ? ['--list-models'] : ['models'],
    { env, stdio: ['pipe', 'pipe', 'ignore'], timeout: 18000 })
  const exit = new Promise(resolve => {
    child.once('error', () => resolve(-1))
    child.once('close', resolve)
  })
  child.stdin.on('error', () => {})
  const send = msg => child.stdin.write(JSON.stringify(msg) + '\n')
  const ids = new Set()
  function add(id) {
    if (typeof id === 'string' && /^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,119}$/.test(id) && ids.size < 500) ids.add(id)
  }
  if (codex) send({ id: 1, method: 'initialize', params: { clientInfo: { name: 'connectops', version: '1' } } })
  else child.stdin.end()
  let bytes = 0, page = 1, finished = false
  try {
    for await (const raw of createInterface({ input: child.stdout })) {
      bytes += Buffer.byteLength(raw)
      if (bytes > 1048576) throw new Error('Model list too large')
      if (codex) {
        const msg = JSON.parse(raw)
        if (msg.id !== page) continue
        if (!msg.result || msg.error) throw new Error('Model catalogue unavailable')
        if (page === 1) send({ method: 'initialized', params: {} })
        else {
          for (const m of msg.result.data) if (!m.hidden) add(m.model || m.id)
          if (!msg.result.nextCursor || ids.size >= 500) { finished = true; break }
        }
        if (++page > 12) throw new Error('Too many model pages')
        send({ id: page, method: 'model/list', params: { limit: 100, cursor: msg.result.nextCursor || null } })
      } else {
        const line = stripVTControlCharacters(raw).trim()
        if (cursor) add(line.match(/^(?:[-*•]\s+)?([\w./:-]+)(?:\s+[-–—]\s+.*|\s+\(.*\))?$/)?.[1])
        else if (line.includes('/')) add(line)
      }
    }
    if (codex ? !finished : await exit !== 0) throw new Error('Model catalogue unavailable')
    return { models: [...ids] }
  } finally {
    if (child.exitCode == null) child.kill()
  }
}
