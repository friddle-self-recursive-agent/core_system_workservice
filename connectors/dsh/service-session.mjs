#!/usr/bin/env node
// service-session.mjs —— service 节点执行会话宿主命令本体（service-session.sh 薄壳调用）。
// #317 单一权威源（2026-12-08）：本文件=部署面 ~/bin/service-session.mjs 的权威源——
// 仓内版追平部署版全部词形（contextPack/心跳/模型重试/异步 spawn/auth token）并保留
// 仓内 #331/#337 增量（回执 sessionId/transcriptPath + 完成信号重试链）＝两侧超集；
// 部署面从本仓 pin 安装（install.sh），cored 启动时 deploy 指纹对账（cmd/cored
// deploy_fingerprint317.go）漂移即告警日志。禁止部署侧手工热改本命令（改仓→install）。
// 2026-11-27 session 裁决（workflow.md §1.3 / console-ui.md §19.8.9）：run 落 unit=service
// 节点 → cored 桥 POST /service/spawn → 本命令：
//   ① 读 stdin 载荷 JSON {spawnSeq,workflow,run,node,phase,service,op,agent,role,context[],
//      job,briefing}（2026-11-28 E3 增富：job=ServiceDesc 作业文本、briefing=输入实体
//      planItem/judge/issue——contextPassing 字段名的真内容）；
//   ② 写首轮 prompt（作业定义+输入实体+contextPassing 声明）→ 单轮 dsh --profile core-headless
//      --approval-policy never 会话（task-spawn.sh 同形；前台等退出——单飞锁活性载体）；
//   ③ 退出后经 cored 注入面发布 ServiceSessionCompleted（involved=Workflow/global/<wf>，
//      run 定向；exit≠0 → level=error=失败退出不续行；cored addr 随重启轮换→现读
//      ~/.dsh/cored.addr；subject=builtin-user+global/admin 文档面主体）。
import { spawn } from 'node:child_process'
import { readFileSync, writeFileSync, mkdirSync, openSync, readdirSync, statSync, copyFileSync } from 'node:fs'
import { join } from 'node:path'

const raw = await new Promise((res) => {
  let d = ''
  process.stdin.on('data', (c) => { d += c })
  process.stdin.on('end', () => res(d))
})
let p
try { p = JSON.parse(raw) } catch {
  console.error('[service-session] 载荷不可解析（期望 JSON 对象）')
  process.exit(2)
}
const wf = String(p.workflow || '')
const run = String(p.run || '0')
const node = String(p.node || '')
const svc = String(p.service || '')
const op = String(p.op || '')
const agent = String(p.agent || '')
const involved = String(p.involved || '')
const role = String(p.role || '')
const ctx = Array.isArray(p.context) ? p.context : []
const job = String(p.job || '')
const brief = p.briefing && typeof p.briefing === 'object' ? p.briefing : null
if (!wf || !node) {
  console.error('[service-session] workflow/node 缺失')
  process.exit(2)
}

const tag = `${wf}_${run}_${node}`.replace(/[^A-Za-z0-9._-]/g, '_')
const logDir = '/home/friddle/logs'
mkdirSync(logDir, { recursive: true })
const log = join(logDir, `service-${tag}.log`)
const promptFile = `/home/friddle/.dsh/service-session-${tag}.md`
// #198 上下文注入（2026-11-30 用户令「每一次 agent 执行都用 RAG 装配上下文」）：
// cored spawn 桥随载荷的 contextPack.prompt（六维装配段）作为首段注入——agent 开工即带
// 相关文档锚/docType 概念/规则文档/历史记忆/工具目录。
const cp = p.contextPack && typeof p.contextPack === 'object' ? p.contextPack : null
const cpLines = cp && String(cp.prompt || '').trim() ? [
  '—— 装配上下文（RAG 检索·开工先读，相关以锚为准）——',
  String(cp.prompt),
].join('\n') : ''
const briefLines = brief ? [
  '—— 输入实体（contextPassing 字段的真内容，按此执行勿再探索）——',
  brief.planItem ? `计划项：${JSON.stringify(brief.planItem)}` : '',
  brief.judge ? `批次合判结论：${brief.judge}` : '',
  brief.issue ? `来源 issue 原文：\n${brief.issue}` : '',
  brief.merge ? `交叉汇总：${brief.merge}` : '',
].filter(Boolean).join('\n') : ''
const prompt = [
  cpLines,
  `[service 执行会话] workflow=${wf} run=#${run} node=${node} service=${svc} op=${op}`,
  role ? `permissionRole=${role}（P7 权限随文档——Role/developer-system-ops|deploy-system-ops 同族）` : '',
  agent ? `agent 锚=${agent}（ServiceDesc.instances.agentRefs）` : '',
  involved ? `来源 involved=${involved}（触发锚——Repository/<repo>#<n>=目标 issue；Repository/<repo>=目标仓）` : '',
  job ? `—— 作业定义（ServiceDesc spec.ops[].job 声明面——逐步执行）——\n${job}` : '',
  briefLines,
  ctx.length ? `contextPassing 声明字段：${ctx.join('、')}（真内容见上方输入实体段）` : 'contextPassing：无',
  job
    ? '这是有界执行会话：按上方作业定义逐步执行（工作目录/分支/build/提交都按作业定义来）——不探索工作区其它面/不读日志/不递归自查；做完输出执行结论（做了什么/验证证据/阻塞点）后立即退出（exit 0=完成，宿主据此发布完成信号续行 run）。'
    : '这是有界执行会话：直接按服务声明执行本 op（developer-system=develop/acceptance 语义、deploy-system=deploy/restart 语义）——不要探索工作区/不要读日志/不要递归自查，无实际可执行动作时直接给出执行结论一句话后立即退出（exit 0=完成，宿主据此发布完成信号续行 run）。',
  '分叉判定（2026-11-28 用户裁决「workflow做分叉」）：若本 op 需要判断走向，在结论末行输出标记 [decision:词]（词须在该 workflow 迁移表声明，如 [decision:release] / [decision:skip-release]）——宿主解析后随完成信号回传，引擎查表沿判断边走；不输出=机械 advance 兜底。',
].filter(Boolean).join('\n')
writeFileSync(promptFile, prompt + '\n', 'utf8')

// Exec 进度外显（2026-12-01 用户令「长执行无进度外显→修复」）：30s 心跳线程——读会话日志尾行
// 摘要为 LastAction，POST /v1/sessions/heartbeat（LongTask 声明=有进展不判停滞）；
// /v1/sessions 与 run 抽屉据此展示「执行到哪一步」。会话退出即停线程。
const HB_URL = (process.env.CORE_SYSTEM_ADDR || 'http://127.0.0.1:36711').replace(/\/$/, '') + '/v1/sessions/heartbeat'
let hbTimer = null
function startHeartbeat(sessAnchor, logPath) {
  hbTimer = setInterval(() => {
    try {
      let tail = ''
      try {
        const lines = readFileSync(logPath).toString().split('\n').filter(l => l.trim())
        tail = (lines[lines.length - 1] || '').slice(0, 120)
      } catch {}
      if (!tail) return
      const body = JSON.stringify({
        sessionId: sessAnchor, phase: 'tool-call', lastAction: tail,
        taskName: `wf=${wf} run=${run} op=${op}`, longTask: true, source: 'session',
      })
      fetch(HB_URL, { method: 'POST', headers: { 'Content-Type': 'application/json', ...(authToken ? { authorization: 'Bearer ' + authToken } : {}) }, body }).catch(() => {})
    } catch {}
  }, 30000)
  hbTimer.unref?.()
}
console.error(`[service-session] spawn dsh core-headless wf=${wf} run=${run} node=${node} service=${svc} op=${op} agent=${agent} job=${job ? 'yes' : 'no'} brief=${brief ? 'yes' : 'no'} ctxPack=${cp ? 'yes' : 'no'} log=${log}`)
const logFd = openSync(log, 'a')
// 权限档（2026-11-28 E2E 活体缺口——job 作业需要 shell：git/worktree/go build/commit）：
// 对齐 task-agent-runner.mjs 同契约缺省 danger-full-access（default-dsh-agent/v1 契约显式
// 配置缺省词形）——approval-policy never 下无 permission-mode=全部拒权，会话诚实阻塞。
const permMode = String(p.permissionMode || 'danger-full-access')
// 鉴权 token（T-SEC-01 env-token 模式——写面事件发布必须 Bearer；缺席=零翻转不带 header）。
// 先于心跳线程读（闭包引用）——env-token 一次读入，心跳与完成信号发布共用同值。
let authToken = ''
try { const m = readFileSync('/home/friddle/.dsh/cored.env', 'utf8').match(/^export CORE_SYSTEM_AUTH_TOKEN=(.+)$/m); authToken = (m && m[1] ? m[1] : '').trim() } catch {}
startHeartbeat(`service:wf-${wf}:run-${run}:${node}`, log)
// 2026-12-01 修复：spawnSync 阻塞事件循环——setInterval 心跳永不触发（进度外显失效根因）。
// 改异步 spawn+await：心跳线程在会话执行期间照常拍。
// 2026-12-01 修复（模型故障重试 + 分类，用户令「模型请求没有重试吗？模型crash没有event吗？」）：
// ① 退出码≠0 且日志含模型侧故障词形（400/402/429/5xx/quota/rate limit/ECONNRESET/timeout/
//    model_not_found）→ 退避重试（15s/45s，最多 3 次）；非模型故障（真业务失败）不重试不掩盖；
// ② 重试尽仍失败 → modelFailure 分类随完成信号上抛（引擎 run 投影示「模型故障」非裸 exit1）。
// #312 会话侧车（spawn 前快照）：记录 ~/.dsh/sessions 已有会话目录，退出后找本次新增的
// dsh 会话（session.v4.jsonl.zstd）原样拷到 logs/service-<tag>.session.jsonl.zstd——
// cored 落稿面解码抽 prompt/response transcript（pid 锚会话正文来源）。
// 重试场景=每次 attempt 各起新会话，取 mtime 最新（=最后一次 attempt，与日志/判定词一致）。
const knownSessions = new Set()
try {
  for (const slug of readdirSync('/home/friddle/.dsh/sessions')) {
    for (const id of readdirSync('/home/friddle/.dsh/sessions/' + slug)) knownSessions.add(id)
  }
} catch {}
const MODEL_FAIL_RE = /INVALID_REQUEST|invalid_request_error|HTTP 40[023]|429|402|quota|usage limit|rate limit|insufficient|ECONNRESET|ETIMEDOUT|socket hang up|model_not_found|knows no model/i
let modelFailure = ''
let code = 1
for (let attempt = 1; attempt <= 3; attempt++) {
  const promptFd = openSync(promptFile, 'r')
  code = await new Promise((resolve) => {
    const child = spawn('dsh', ['--profile', 'core-headless', '--permission-mode', permMode, '--approval-policy', 'never', '-'], {
      stdio: [promptFd, logFd, logFd],
    })
    child.on('exit', (c) => resolve(c == null ? 1 : c))
  })
  if (code === 0) { modelFailure = ''; break }
  let tail = ''
  try { tail = readFileSync(log, 'utf8').split("\n").slice(-40).join("\n") } catch {}
  if (!MODEL_FAIL_RE.test(tail)) break
  const m = tail.match(MODEL_FAIL_RE)
  modelFailure = m ? m[0] : "模型故障"
  console.error(`[service-session] 模型故障 attempt=${attempt}/3：${modelFailure}`)
  if (attempt < 3) await new Promise((r) => setTimeout(r, attempt === 1 ? 15000 : 45000))
}
console.error(`[service-session] 会话退出 code=${code}（发布完成信号）`)
if (hbTimer) clearInterval(hbTimer)

// #312 会话侧车拷贝：窗口内新增 dsh 会话目录（多个=取最新并注记歧义；无新增=显式未捕获词形）。
// #331 追平：记录真实 dsh sessionId 与侧车路径，随 ServiceSessionCompleted 回执回传 cored
// 落 SessionLog（只读会话/LLM 透明面板消费）。
let dshSessionId = ''
try {
  const fresh = []
  for (const slug of readdirSync('/home/friddle/.dsh/sessions')) {
    for (const id of readdirSync('/home/friddle/.dsh/sessions/' + slug)) {
      if (knownSessions.has(id)) continue
      const f = '/home/friddle/.dsh/sessions/' + slug + '/' + id + '/session.v4.jsonl.zstd'
      try { fresh.push({ id, f, m: statSync(f).mtimeMs }) } catch {}
    }
  }
  if (fresh.length) {
    fresh.sort((a, b) => b.m - a.m)
    dshSessionId = fresh[0].id
    if (fresh.length > 1) {
      console.error(`[service-session] 会话侧车歧义：窗口内新增 ${fresh.length} 个 dsh 会话，取最新 id=${fresh[0].id}（其余 ${fresh.slice(1).map((x) => x.id).join(',')}）`)
    }
    const sidecar = '/home/friddle/logs/service-' + tag + '.session.jsonl.zstd'
    copyFileSync(fresh[0].f, sidecar)
    console.error(`[service-session] 会话侧车已拷贝 ${fresh[0].f} → ${sidecar}（session=${fresh[0].id}）`)
  } else {
    console.error('[service-session] transcript 未捕获（原因：窗口内无新增 dsh 会话目录——会话未持久化或 sessions 根缺席）')
  }
} catch (e) {
  console.error(`[service-session] transcript 未捕获（原因：侧车拷贝失败 ${String(e && e.message || e)}）`)
}

// 判定词提取（2026-11-28 分叉裁决）：扫会话日志尾 [decision:词] 标记（最后者胜）。
let decision = ''
try {
  const out = readFileSync(log, 'utf8')
  const m = [...out.matchAll(/\[decision:([A-Za-z0-9_-]+)\]/g)]
  if (m.length) decision = m[m.length - 1][1]
} catch {}

const level = code === 0 ? 'info' : 'error'
const body = {
  type: 'ServiceSessionCompleted',
  decision: decision || undefined,
  modelFailure: modelFailure || undefined,
  sessionId: dshSessionId || undefined,
  transcriptPath: dshSessionId ? '/home/friddle/logs/service-' + tag + '.session.jsonl.zstd' : undefined,
  involved: `Workflow/global/${wf}`,
  run: Number(run) || 0,
  level,
  dedupKey: `service-session:${wf}:${run}:${node}:${Date.now()}`,
  subject: { user: 'builtin-user', roles: ['global/admin'] },
}
// #337 回执链防丢（仓内追平保留）：cored 重启/发版轮换端口期间单次 fetch 失败会永久丢失
// 完成信号（run 挂死直至超时闸）。逐次重读 ~/.dsh/cored.addr + 4 次指数退避 + 校验 HTTP 2xx
// + Bearer token（T-SEC-01 写面事件发布必须鉴权——部署版词形保留）。
const retryBackoffsMs = [0, 2000, 5000, 10000]
let delivered = false
for (let i = 0; i < retryBackoffsMs.length; i++) {
  if (retryBackoffsMs[i] > 0) {
    await new Promise((resolve) => setTimeout(resolve, retryBackoffsMs[i]))
  }
  let addr = ''
  try { addr = readFileSync('/home/friddle/.dsh/cored.addr', 'utf8').trim() } catch {}
  if (!addr) {
    console.error(`[service-session] 完成信号发布 attempt=${i + 1}/${retryBackoffsMs.length} 跳过：cored.addr 缺席`)
    continue
  }
  try {
    const res = await fetch(addr.replace(/\/+$/, '') + '/v1/events', {
      method: 'POST',
      headers: { 'content-type': 'application/json', ...(authToken ? { authorization: 'Bearer ' + authToken } : {}) },
      body: JSON.stringify(body),
      signal: AbortSignal.timeout(10000),
    })
    if (res.ok) {
      console.error(`[service-session] 完成信号发布成功 status=${res.status} attempt=${i + 1}/${retryBackoffsMs.length}（type=ServiceSessionCompleted level=${level}）`)
      delivered = true
      break
    }
    console.error(`[service-session] 完成信号发布非 2xx status=${res.status} attempt=${i + 1}/${retryBackoffsMs.length} addr=${addr}`)
  } catch (e) {
    console.error(`[service-session] 完成信号发布失败 attempt=${i + 1}/${retryBackoffsMs.length} addr=${addr}: ${String(e && e.message || e)}`)
  }
}
if (!delivered) {
  console.error(`[service-session] 完成信号最终未送达（${retryBackoffsMs.length} 次尝试尽，run=${run} node=${node}——run 保持挂起，缺口可见）`)
}
process.exit(code === 0 ? 0 : 1)
