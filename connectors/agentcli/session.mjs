import { listModels } from './models.mjs'
import { codexSettings } from './codex_settings.mjs'
import { spawn } from 'node:child_process'
import { randomUUID } from 'node:crypto'
import { mkdir, mkdtemp, readFile, symlink, writeFile } from 'node:fs/promises'
import { createInterface } from 'node:readline'
import { join } from 'node:path'

const [backend, action] = process.argv[2].split('-')
const resumeKey = process.argv[3]
const workerState = '/session'
const workspace = '/workspace'
const savedPath = join(workerState, 'resume.json')
const piHistory = join(workerState, 'pi.jsonl')
const directProvider = 'connectops'

async function writeJSON(path, value) {
  await writeFile(path, JSON.stringify(value), { mode: 0o600 })
}

function modelEndpoint(auth) {
  const url = new URL(auth.baseUrl)
  if (!auth.apiKey.trim() || url.protocol !== 'https:' || url.username || url.password || url.search || url.hash) {
    throw new Error('Invalid bearer Provider endpoint or authorization')
  }
  return url.href
}

async function configure(runtime, model, readonly) {
  const { auth, proxy, credentialFiles } = runtime
  if (!auth || Array.isArray(auth) || typeof auth !== 'object' || !Object.keys(auth).length) {
    throw new Error('Missing Provider authorization')
  }
  const home = await mkdtemp('/tmp/connectops-home-')
  const env = {
    HOME: home, USER: 'node', PATH: process.env.PATH, TERM: 'xterm-256color', LANG: 'C.UTF-8',
    XDG_CONFIG_HOME: join(home, '.config'),
    XDG_DATA_HOME: join(home, '.local/share'),
    XDG_CACHE_HOME: join(home, '.cache'),
    XDG_STATE_HOME: join(home, '.local/state'),
  }
  let modelRef = model
  switch (backend) {
    case 'cursor': {
      if (typeof auth.apiKey !== 'string' || !auth.apiKey.trim()) throw new Error('Missing Provider authorization')
      env.CURSOR_API_KEY = auth.apiKey
      env.NO_OPEN_BROWSER = '1'
      break
    }
    case 'opencode': {
      // OpenCode persists the session database relative to its data directory.
      env.XDG_DATA_HOME = workerState
      const permissions = readonly ? { '*': 'deny' } : {
        '*': 'deny', read: 'allow', grep: 'allow', glob: 'allow', list: 'allow',
        bash: 'allow', edit: 'allow',
      }
      const config = { permission: permissions }
      if (typeof auth.apiKey === 'string') {
        if (!model || model.startsWith('-')) throw new Error('Missing Provider model')
        modelRef = `${directProvider}/${model}`
        env.CONNECTOPS_MODEL_API_KEY = auth.apiKey
        config.provider = { [directProvider]: {
          npm: '@ai-sdk/openai-compatible', name: 'ConnectOps Provider',
          options: { baseURL: modelEndpoint(auth), apiKey: '{env:CONNECTOPS_MODEL_API_KEY}' },
          models: { [model]: { name: model } },
        } }
      } else {
        env.OPENCODE_AUTH_CONTENT = JSON.stringify(auth)
      }
      env.OPENCODE_CONFIG_CONTENT = JSON.stringify(config)
      env.OPENCODE_DISABLE_AUTOUPDATE = 'true'
      env.OPENCODE_DISABLE_LSP_DOWNLOAD = 'true'
      break
    }
    case 'pi': {
      const dir = join(home, '.pi/agent')
      env.PI_CODING_AGENT_DIR = dir
      await mkdir(dir, { recursive: true, mode: 0o700 })
      if (typeof auth.apiKey === 'string') {
        if (!model || model.startsWith('-')) throw new Error('Missing Provider model')
        modelRef = `${directProvider}/${model}`
        env.CONNECTOPS_MODEL_API_KEY = auth.apiKey
        await writeJSON(join(dir, 'models.json'), { providers: { [directProvider]: {
          baseUrl: modelEndpoint(auth),
          api: 'openai-completions',
          apiKey: 'CONNECTOPS_MODEL_API_KEY',
          compat: { supportsDeveloperRole: false, supportsStore: false },
          models: [{ id: model, name: model }],
        } } })
      } else {
        await writeJSON(join(dir, 'auth.json'), auth)
      }
      break
    }
    case 'claude': {
      env.CLAUDE_CONFIG_DIR = join(home, '.claude')
      env.CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC = '1'
      await mkdir(env.CLAUDE_CONFIG_DIR, { mode: 0o700 })
      const projects = join(workerState, 'projects')
      await mkdir(projects, { recursive: true, mode: 0o700 })
      await symlink(projects, join(env.CLAUDE_CONFIG_DIR, 'projects'))
      env.ANTHROPIC_AUTH_TOKEN = auth.apiKey
      env.ANTHROPIC_BASE_URL = modelEndpoint(auth)
      break
    }
    case 'codex': {
      env.CODEX_HOME = join(home, '.codex')
      await mkdir(env.CODEX_HOME, { mode: 0o700 })
      const sessions = join(workerState, 'sessions')
      await mkdir(sessions, { recursive: true, mode: 0o700 })
      await symlink(sessions, join(env.CODEX_HOME, 'sessions'))
      const settings = codexSettings(auth, typeof auth.apiKey === 'string' ? modelEndpoint(auth) : '')
      if (settings.apiKey) env[settings.keyVariable] = settings.apiKey
      else await writeJSON(join(env.CODEX_HOME, 'auth.json'), settings.authFile)
      await writeFile(join(env.CODEX_HOME, 'config.toml'), settings.settings + '[tui]\nresume_cwd = "session"\n', { mode: 0o600 })
      break
    }
  }
  if (proxy) {
    env.HTTPS_PROXY = proxy
    env.HTTP_PROXY = proxy
    env.NODE_USE_ENV_PROXY = '1'
    env.NO_PROXY = '127.0.0.1,localhost'
  }
  if (!readonly && credentialFiles) {
    const { kubeconfig, gitCredentials } = credentialFiles
    if (kubeconfig) {
      await mkdir(join(home, '.kube'), { mode: 0o700 })
      await writeFile(join(home, '.kube/config'), kubeconfig, { mode: 0o600 })
    }
    if (gitCredentials) {
      await writeFile(join(home, '.git-credentials'), gitCredentials, { mode: 0o600 })
      await writeFile(join(home, '.gitconfig'), '[credential]\n\thelper = store\n', { mode: 0o600 })
    }
  }
  return { env, modelRef }
}

function options({ model, effort, prompt, sessionId, readonly, interactive }) {
  const args = []
  switch (backend) {
    case 'cursor':
      if (interactive) args.push('--resume', sessionId)
      else args.push('--print', '--output-format', 'stream-json')
      if (readonly) args.push('--mode', 'ask')
      if (model) args.push('--model', model)
      break
    case 'opencode':
      if (interactive) args.push('--pure', '--session', sessionId)
      else args.push('run', '--format', 'json', '--pure', '--title', 'ConnectOps session')
      if (model) args.push('--model', model)
      if (effort && !interactive) args.push('--variant', effort)
      break
    case 'pi':
      args.push('--session', piHistory, '--no-approve', '--no-extensions',
        '--no-mcp', '--no-skills', '--no-prompt-templates')
      if (!interactive) args.push('--print', '--mode', 'json')
      if (readonly) args.push('--no-tools')
      if (model) args.push('--model', model)
      if (effort) args.push('--thinking', effort)
      break
    case 'claude':
      args.push('--settings', '{"skipWebFetchPreflight":true}', '--setting-sources', '')
      if (model) args.push('--model', model)
      if (readonly) args.push('--tools', '')
      if (interactive) args.push('--resume', sessionId)
      else args.push('--print', '--output-format', 'stream-json', '--verbose', '--session-id', sessionId)
      break
    case 'codex':
      args.push('-a', 'never', '--sandbox', 'danger-full-access')
      if (model) args.push('--model', model)
      if (interactive) args.push('resume', sessionId)
      else args.push('exec', '--json', '--skip-git-repo-check')
      break
  }
  if (!interactive) args.push('--', prompt)
  return [backend === 'cursor' ? 'agent' : backend, args]
}

async function collect(child, sessionId, includeMessages) {
  let announced = false
  let finalText = ''
  let failure = false
  let errorCode
  let completed = false
  let usage
  const messages = []
  const steps = []
  let stepsOmitted = 0
  function step(type) {
    if (steps.length < 64) steps.push({ type })
    else stepsOmitted++
  }
  function message(text) {
    if (typeof text !== 'string' || !text.trim()) return
    finalText = text.slice(0, 16000)
    if (messages.length === 8) messages.shift()
    messages.push(finalText)
    step('agent_message')
  }
  function assistant(content) {
    if (Array.isArray(content)) message(content.filter(part => part.type === 'text').map(part => part.text).join(''))
  }

  const exited = new Promise(resolve => {
    child.once('error', () => resolve(-1))
    child.once('close', resolve)
  })
  for await (const line of createInterface({ input: child.stdout })) {
    if (line.length > 2 << 20) continue
    let event
    try {
      event = JSON.parse(line)
    } catch {
      continue
    }
    const code = event.error?.code || event.error?.type || event.error?.data?.code
    if (['insufficient_quota','insufficient_balance','usage_limit_reached','rate_limit_exceeded','max_output_tokens','context_length_exceeded'].includes(code)) errorCode = code
    switch (backend) {
      case 'opencode':
        if (typeof event.sessionID === 'string') sessionId = event.sessionID
        if (event.type === 'text') message(event.part?.text)
        if (event.type === 'tool_use') step('tool_execution')
        if (event.type === 'error') failure = true
        if (event.type === 'step_finish') completed = true
        break
      case 'pi':
        if (event.type === 'session' && typeof event.id === 'string') sessionId = event.id
        if (event.type === 'tool_execution_end') step('tool_execution')
        if (event.type === 'message_end' && event.message?.role === 'assistant') {
          failure = ['aborted', 'error'].includes(event.message.stopReason)
          assistant(event.message.content)
        }
        if (event.type === 'agent_end') completed = true
        break
      case 'cursor':
        if (typeof event.session_id === 'string') sessionId = event.session_id
        if (event.type === 'assistant') assistant(event.message?.content)
        if (event.type === 'tool_call') step('tool_execution')
        if (event.type === 'result') {
          completed = !event.is_error && event.subtype === 'success'
          if (completed && messages.length === 0) message(event.result)
        }
        break
      case 'claude':
        if (typeof event.session_id === 'string') sessionId = event.session_id
        if (event.type === 'assistant') assistant(event.message?.content)
        if (event.type === 'result') {
          completed = !event.is_error && event.subtype === 'success'
          if (completed && messages.length === 0) message(event.result)
        }
        break
      case 'codex':
        if (event.type === 'thread.started') sessionId = event.thread_id
        if (event.type === 'item.completed' && event.item?.type === 'agent_message') message(event.item.text)
        if (event.type === 'turn.failed') failure = true
        if (event.type === 'turn.completed') {
          completed = true
          const { input_tokens, cached_input_tokens = 0, output_tokens } = event.usage ?? {}
          if ([input_tokens, cached_input_tokens, output_tokens].every(n => Number.isSafeInteger(n) && n >= 0) && cached_input_tokens <= input_tokens) {
            usage = { input_tokens, cached_input_tokens, output_tokens }
          }
        }
        break
    }
    if (!announced && process.argv[4] === '--session-events' &&
        typeof sessionId === 'string' && /^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/.test(sessionId)) {
      process.stdout.write('\x1e' + JSON.stringify({ sessionId }) + '\n')
      announced = true
    }
  }

  const success = await exited === 0 && completed && !failure && !!sessionId
  const decision = finalText.match(/^\[decision:([A-Za-z0-9_-]+)\]\s*$/m)?.[1]
  return {
    sessionId, status: success ? 'completed' : 'failed',
    summary: success ? Array.from(finalText).slice(0, 1024).join('') : 'Agent CLI did not complete the turn',
    decision: success ? decision : undefined,
    errorCode: success ? undefined : errorCode,
    ...(includeMessages && messages.length ? { messages } : {}),
    ...(usage ? { usage } : {}),
    steps, stepsOmitted,
  }
}

async function run({ op, payload, runtime }) {
  if (action === 'models' && op === process.argv[2]) {
    if (Object.keys(payload || {}).length) throw new Error('Invalid agent input')
    const { env } = await configure(runtime, '', true)
    return listModels(backend, env)
  }
  if (op !== process.argv[2] || typeof payload?.prompt !== 'string' || !payload.prompt.trim() ||
      Buffer.byteLength(payload.prompt) > 96 << 10) {
    throw new Error('Invalid agent input')
  }
  if (payload.checkout) throw new Error('This connector requires a task without a managed checkout')
  const readonly = action === 'prompt'
  const { env, modelRef } = await configure(runtime, payload.model || '', readonly)
  const initialId = backend === 'claude' ? randomUUID() : ''
  const [binary, args] = options({
    model: modelRef, effort: payload.reasoningEffort, prompt: payload.prompt, sessionId: initialId, readonly,
  })
  const child = spawn(binary, args, { cwd: workspace, env, stdio: ['ignore', 'pipe', 'ignore'] })
  const result = await collect(child, initialId, payload.includeMessages)
  if (result.status === 'completed') {
    await writeJSON(savedPath, {
      backend, sessionId: result.sessionId, model: payload.model || '', effort: payload.reasoningEffort, readonly,
    })
    result.resumeKey = resumeKey
  }
  return result
}

/* ── 智能体问询（人机协同，2026-12-17 用户令）──
 * waiting-input：worker 停等输入时向 cored webhook 上报结构化问题
 *   （POST /v1/agent-questions/webhook，机械 token 闸），human 在人机协同页作答；
 * reply：worker 侧拉取答案批（长轮询，wait=true,waitSeconds≤30）——上报后调用即挂起等答。
 * 两 op 都要求 payload.questions/answers 为合法 JSON；callId=稳定键（幂等）。 */
function questionsWebhookBase(runtime) {
  const raw = runtime?.questionsWebhook || process.env.CONNECTOPS_QUESTIONS_WEBHOOK || ''
  return String(raw || '').trim().replace(/\/webhook$/, '')
}

function questionsToken(runtime) {
  return String(runtime?.questionsToken || process.env.CONNECTOPS_QUESTIONS_TOKEN || '').trim()
}

async function waitingInput({ payload, runtime }) {
  const questions = payload.questions
  if (!Array.isArray(questions) || !questions.length || typeof payload.callId !== 'string' || !payload.callId.trim()) {
    throw new Error('Invalid agent input')
  }
  const base = questionsWebhookBase(runtime)
  if (!base) throw new Error('Questions webhook is not configured')
  const res = await fetch(base + '/webhook', {
    method: 'POST',
    headers: {
      'content-type': 'application/json',
      ...(questionsToken(runtime) ? { 'x-agent-question-token': questionsToken(runtime) } : {}),
    },
    body: JSON.stringify({
      callId: payload.callId.trim(), sessionId: payload.sessionId || '', agent: payload.agent || '',
      connector: payload.connector || '', op: process.argv[2], resumeKey: payload.resumeKey || '',
      run: payload.run || 0, workflow: payload.workflow || '', node: payload.node || '',
      agentSessionId: payload.agentSessionId, plan: payload.plan, attempt: payload.attempt,
      pod: payload.pod, action: payload.action, target: payload.target, preflight: payload.preflight,
      questions, expiresInMinutes: payload.expiresInMinutes || 0,
    }),
  })
  const body = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(body.error || `Questions webhook returned HTTP ${res.status}`)
  return { ok: true, callId: payload.callId.trim(), answerPath: body.answerPath || '' }
}

async function replyOp(request) {
  const { payload, runtime } = request
  if (typeof payload.callId !== 'string' || !payload.callId.trim()) throw new Error('Invalid agent input')
  const base = questionsWebhookBase(runtime)
  if (!base) throw new Error('Questions webhook is not configured')
  const wait = payload.wait !== false
  const seconds = Math.max(0, Math.min(30, Number(payload.waitSeconds) || 30))
  const deadline = Date.now() + seconds * 1000
  for (;;) {
    const res = await fetch(base + '/webhook/reply', {
      method: 'POST',
      headers: {
        'content-type': 'application/json',
        ...(questionsToken(runtime) ? { 'x-agent-question-token': questionsToken(runtime) } : {}),
      },
      body: JSON.stringify({ callId: payload.callId.trim(), wait: seconds > 0, waitSeconds: seconds }),
    })
    const body = await res.json().catch(() => ({}))
    if (res.ok && body.settled) {
      return { ok: true, callId: payload.callId.trim(), answers: body.answers || [], answerText: body.answerText || '' }
    }
    if (!wait || Date.now() >= deadline) {
      return { ok: false, error: 'No answer yet', pending: true }
    }
    await new Promise(resolve => setTimeout(resolve, 2000))
  }
}

async function resume() {
  const { payload, runtime } = JSON.parse(await readFile('/run/connectops-request.json'))
  const saved = JSON.parse(await readFile(savedPath))
  if (saved.backend !== backend || !/^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/.test(saved.sessionId) ||
      saved.sessionId !== payload.sessionId) {
    throw new Error('The requested native session does not match the saved conversation')
  }
  const { env, modelRef } = await configure(runtime, saved.model, saved.readonly)
  const [binary, args] = options({ ...saved, model: modelRef, interactive: true })
  const cwd = backend === 'codex' && saved.workDir === workspace + '/repo' ? saved.workDir : workspace
  const child = spawn(binary, args, { cwd, env, stdio: 'inherit' })
  process.exitCode = await new Promise(resolve => {
    child.once('error', () => resolve(1))
    child.once('close', code => resolve(code ?? 1))
  })
}

const safeMessages = new Set([
  'Invalid agent input',
  'Invalid bearer Provider endpoint or authorization',
  'Missing Provider model',
  'Missing Provider authorization',
  'The requested native session does not match the saved conversation',
  'This connector requires a task without a managed checkout',
  'Questions webhook is not configured',
])
if (action === 'waiting-input') {
  let reply
  try {
    const chunks = []
    for await (const chunk of process.stdin) chunks.push(chunk)
    reply = { ok: true, result: await waitingInput(JSON.parse(Buffer.concat(chunks))) }
  } catch (err) {
    reply = { ok: false, error: safeMessages.has(err.message) ? err.message : 'Agent question report failed' }
  }
  process.stdout.write(JSON.stringify(reply) + '\n')
} else if (action === 'reply') {
  let reply
  try {
    const chunks = []
    for await (const chunk of process.stdin) chunks.push(chunk)
    reply = { ok: true, result: await replyOp(JSON.parse(Buffer.concat(chunks))) }
  } catch (err) {
    reply = { ok: false, error: safeMessages.has(err.message) ? err.message : 'Agent answer fetch failed' }
  }
  process.stdout.write(JSON.stringify(reply) + '\n')
} else if (action === 'resume') {
  try {
    await resume()
  } catch (err) {
    console.error(safeMessages.has(err.message) ? err.message : 'The saved agent terminal could not start')
    process.exitCode = 1
  }
} else {
  let reply
  try {
    const chunks = []
    for await (const chunk of process.stdin) chunks.push(chunk)
    reply = { ok: true, result: await run(JSON.parse(Buffer.concat(chunks))) }
  } catch (err) {
    reply = { ok: false, error: safeMessages.has(err.message) ? err.message : 'Agent session could not start' }
  }
  process.stdout.write(JSON.stringify(reply) + '\n')
}
