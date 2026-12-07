#!/usr/bin/env node
// R-DOC-6 / R-CTX-7 元数据侧车生成器：为每篇 .md 生成 <name>.md.metadatainfo
// （缺则补，默认不覆盖；支持结构化触发元数据 labels 词形——core/trigger-run /
// core/trigger-event / core/trigger-issue / core/trigger-kind / core/lesson-repeat）。
//
// 用法：
//   node lint/gen-metadatainfo.mjs [repo-root] [--force] [--update-labels]
//     [--from-git] [--commit <rev>] [--file <rel>] [--files <a,b>]
//     [--trigger-run <n>] [--trigger-event <id>] [--trigger-issue <ref>]
//     [--trigger-kind <kind>] [--lesson-repeat <n>] [--label <k=v>]...
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { pathToFileURL } from 'node:url'

const SKIP_DIRS = new Set(['.git', 'node_modules', '.playwright-mcp', 'shots', 'worktrees'])

// R-CTX-7 / #335/#336 结构化触发元数据 labels 闭合词形（与 docrepo/provenance.go 同源）。
export const TRIGGER_LABEL_RULES = {
  'core/trigger-run': { re: /^[0-9]{1,18}$/, hint: '须纯数字 run 序号' },
  'core/trigger-event': { re: /^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/, hint: '字母数字起，容 _ . : -' },
  'core/trigger-issue': { re: /^[A-Za-z0-9][A-Za-z0-9_./:#-]{0,191}$/, hint: '字母数字起，容 / . # - :' },
  'core/trigger-kind': { re: /^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$/, hint: '字母数字起，容 _ . : -' },
  'core/lesson-repeat': { re: /^[1-9][0-9]{0,5}$/, hint: '须正整数重复计数' }
}

const GENERIC_LABEL_KEY_RE = /^[A-Za-z0-9][A-Za-z0-9_./-]{0,127}$/

const SPECIAL = {
  'principles.md': { tags: [['principles', 'domain'], ['constitution', 'domain']], importance: 100 },
  'goal.md': { tags: [['goal', 'domain']], importance: 100 },
  'desc.md': { tags: [['desc', 'domain']], importance: 90 },
  'architecture.md': { tags: [['architecture', 'domain']], importance: 90 },
  'open-questions.md': { tags: [['open-questions', 'doc']], importance: 70 },
  'bug.md': { tags: [['bug', 'doc'], ['acceptance', 'doc'], ['architecture', 'domain']], importance: 92 },
  'README.md': { tags: [['index', 'doc']], importance: 60 },

  'rule/rule.md': { tags: [['rule', 'doc'], ['index', 'doc']], importance: 98 },
  'rule/rule_doc.md': { tags: [['doc', 'domain'], ['rule', 'doc']], importance: 95 },
  'rule/rule_eng.md': { tags: [['engineering', 'domain'], ['rule', 'doc']], importance: 95 },
  'rule/rule_ux.md': { tags: [['ux', 'domain'], ['console', 'surface'], ['rule', 'doc']], importance: 98 },
  'rule/rule_ctx.md': { tags: [['context', 'domain'], ['rule', 'doc']], importance: 95 },
  'rule/rule_pub.md': { tags: [['public-repo', 'domain'], ['rule', 'doc']], importance: 90 },
  'rule/rule_type.md': { tags: [['rule', 'doc'], ['checker', 'mech']], importance: 90 },

  'concepts/README.md': { tags: [['index', 'doc'], ['concept', 'doc']], importance: 80 },
  'concepts/attention.md': { tags: [['attention', 'domain'], ['console', 'surface'], ['report', 'surface']], importance: 95 },
  'acceptance/README.md': { tags: [['acceptance', 'doc'], ['index', 'doc']], importance: 60 },
  'acceptance/bugs/bug.md': { tags: [['bug', 'doc'], ['acceptance', 'doc'], ['verify', 'lifecycle']], importance: 92 },
  'acceptance/console/console-ui.md': { tags: [['console', 'surface'], ['ux', 'domain'], ['acceptance', 'doc']], importance: 95 },
  'runtime/console-adoption.md': { tags: [['console', 'surface'], ['adoption', 'lifecycle'], ['runtime', 'doc']], importance: 85 },
  'runtime/context-rag.md': { tags: [['context', 'domain'], ['runtime', 'doc']], importance: 85 },
  'runtime/cored-bridge.md': { tags: [['bridge', 'mech'], ['runtime', 'doc']], importance: 80 },
  'runtime/acceptance.md': { tags: [['acceptance', 'doc'], ['runtime', 'doc']], importance: 70 },
  'feasibility.md': { tags: [['feasibility', 'doc']], importance: 70 }
}

const FOLDER = [
  ['concepts/', 82, 'domain', 'concept'],
  ['rule/', 95, 'doc', 'rule'],
  ['requirements/', 30, 'doc', 'requirement'],
  ['doctypes/', 80, 'domain', 'doctype'],
  ['systems/', 75, 'domain', 'system'],
  ['runtime/', 75, 'mech', 'runtime'],
  ['acceptance/', 70, 'doc', 'acceptance'],
  ['mvp/', 50, 'doc', 'mvp'],
  ['impl/', 60, 'mech', 'impl'],
  ['examples/', 40, 'doc', 'example']
]

function unquote(v) {
  const s = String(v ?? '').trim()
  if ((s.startsWith('"') && s.endsWith('"')) || (s.startsWith("'") && s.endsWith("'")) || (s.startsWith('`') && s.endsWith('`'))) {
    return s.slice(1, -1).trim()
  }
  return s
}

function escapeYAMLQuoted(v) {
  return String(v).replace(/\\/g, '\\\\').replace(/"/g, '\\"')
}

// validateTriggerLabels 校验 labels 词形；越词返回错误数组（空=合法）。
export function validateTriggerLabels(labels) {
  const errs = []
  for (const [rawK, rawV] of Object.entries(labels || {})) {
    const k = String(rawK || '').trim()
    const v = String(rawV ?? '').trim()
    if (!k || !v) continue
    if (!GENERIC_LABEL_KEY_RE.test(k)) {
      errs.push(`label 键词形非法: ${JSON.stringify(k)}`)
      continue
    }
    if (/[\r\n]/.test(v)) {
      errs.push(`${k} 值含换行符`)
      continue
    }
    const rule = TRIGGER_LABEL_RULES[k]
    if (rule && !rule.re.test(v)) {
      errs.push(`${k} 词形非法（${rule.hint}）: ${JSON.stringify(v)}`)
    }
  }
  return errs
}

// parseSidecarLabels 读现有侧车 labels: 块（与 repository.ParseSidecarLabels 同口径）。
export function parseSidecarLabels(content) {
  const out = {}
  let inLabels = false
  for (const ln of String(content || '').split('\n')) {
    const t = ln.trim()
    if (t === 'labels:' || t.startsWith('labels:')) {
      const rest = t.slice('labels:'.length).trim()
      if (rest.startsWith('{') && rest.endsWith('}')) {
        parseFlowPairs(rest.slice(1, -1), out)
        inLabels = false
      } else {
        inLabels = true
      }
      continue
    }
    if (!inLabels) continue
    if (t === '' || t.startsWith('#')) continue
    if (!ln.startsWith(' ') && !ln.startsWith('\t') && !t.startsWith('-')) {
      inLabels = false
      continue
    }
    const item = t.startsWith('- ') ? t.slice(2).trim() : t
    const idx = item.indexOf(':')
    if (idx <= 0) continue
    const k = item.slice(0, idx).trim()
    const v = unquote(item.slice(idx + 1))
    if (k && v) out[k] = v
  }
  return out
}

function parseFlowPairs(inner, out) {
  for (const seg of inner.split(',')) {
    const idx = seg.indexOf(':')
    if (idx <= 0) continue
    const k = unquote(seg.slice(0, idx))
    const v = unquote(seg.slice(idx + 1))
    if (k && v) out[k] = v
  }
}

// parseProvenanceComment 提取 `<!-- provenance: core/trigger-run=28477;... -->`（与 #335 同口径）。
function parseProvenanceComment(text, out) {
  const re = /<!--\s*provenance:\s*([^>]+?)\s*-->/gi
  let m
  while ((m = re.exec(text)) !== null) {
    for (const part of m[1].split(/[;\s]+/)) {
      const eq = part.indexOf('=')
      if (eq <= 0) continue
      const k = part.slice(0, eq).trim()
      const v = unquote(part.slice(eq + 1))
      if (k in TRIGGER_LABEL_RULES && v) out[k] = v
    }
  }
}

// parseTriggerLabelsFromFrontmatter 从 .md 头部 YAML frontmatter（labels / metadata.labels）
// 与 provenance 注释头提取结构化触发标签。
export function parseTriggerLabelsFromFrontmatter(mdContent) {
  const out = {}
  const text = String(mdContent || '')
  parseProvenanceComment(text, out)
  if (!text.startsWith('---')) return out
  const lines = text.split('\n')
  if (lines[0].trim() !== '---') return out
  let closeIdx = -1
  for (let i = 1; i < lines.length; i++) {
    if (lines[i].trim() === '---') { closeIdx = i; break }
  }
  if (closeIdx < 0) return out
  const fmLines = lines.slice(1, closeIdx)
  let inMeta = false
  let labelsIndent = -1
  for (const ln of fmLines) {
    const trimmed = ln.trim()
    if (!trimmed || trimmed.startsWith('#')) continue
    const indent = ln.length - ln.trimStart().length
    if (labelsIndent >= 0) {
      if (indent > labelsIndent || (indent === labelsIndent && trimmed.startsWith('- '))) {
        const item = trimmed.startsWith('- ') ? trimmed.slice(2).trim() : trimmed
        const idx = item.indexOf(':')
        if (idx > 0) {
          const k = unquote(item.slice(0, idx))
          const v = unquote(item.slice(idx + 1))
          if (k in TRIGGER_LABEL_RULES && v) out[k] = v
        }
        continue
      }
      labelsIndent = -1
    }
    if (indent === 0) {
      inMeta = trimmed === 'metadata:'
      if (trimmed === 'labels:' || trimmed.startsWith('labels:')) {
        const rest = trimmed.slice('labels:'.length).trim()
        if (rest.startsWith('{') && rest.endsWith('}')) {
          const tmp = {}
          parseFlowPairs(rest.slice(1, -1), tmp)
          for (const [k, v] of Object.entries(tmp)) {
            if (k in TRIGGER_LABEL_RULES) out[k] = v
          }
        } else {
          labelsIndent = indent
        }
      }
      continue
    }
    if (inMeta && (trimmed === 'labels:' || trimmed.startsWith('labels:'))) {
      const rest = trimmed.slice('labels:'.length).trim()
      if (rest.startsWith('{') && rest.endsWith('}')) {
        const tmp = {}
        parseFlowPairs(rest.slice(1, -1), tmp)
        for (const [k, v] of Object.entries(tmp)) {
          if (k in TRIGGER_LABEL_RULES) out[k] = v
        }
      } else {
        labelsIndent = indent
      }
    }
  }
  return out
}

// parseTriggerLabelsFromCommitMsg 从 git commit 信息提取结构化触发元数据（支持 trailer
// `core/trigger-run: 28477` 与行内 `core/trigger-run=28477` / provenance 注释）。
export function parseTriggerLabelsFromCommitMsg(msg) {
  const out = {}
  const text = String(msg || '')
  parseProvenanceComment(text, out)
  for (const ln of text.split('\n')) {
    const t = ln.trim()
    if (!t) continue
    const trailer = t.match(/^(core\/(?:trigger-run|trigger-event|trigger-issue|trigger-kind|lesson-repeat))\s*:\s*(.+)$/i)
    if (trailer) {
      const k = trailer[1].toLowerCase()
      const v = unquote(trailer[2])
      if (v) out[k] = v
      continue
    }
    const inlineRe = /\b(core\/(?:trigger-run|trigger-event|trigger-issue|trigger-kind|lesson-repeat))=([^\s,;]+)/gi
    let m
    while ((m = inlineRe.exec(t)) !== null) {
      const k = m[1].toLowerCase()
      const v = unquote(m[2])
      if (v) out[k] = v
    }
  }
  return out
}

function readGitCommitMsg(repoRoot, relPath, commitRef) {
  try {
    const args = ['-C', repoRoot, 'log', '-1', '--format=%B']
    if (commitRef) args.push(commitRef)
    else args.push('--', relPath)
    return execFileSync('git', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] })
  } catch {
    return ''
  }
}

// mergeSidecarLabels 侧车 labels: 块手术（纯函数，与 repository.MergeSidecarLabels 同口径）：
// 同键同值幂等、同键异值就地更新、新键按键序落块；无块则插在 importance: 行前。
export function mergeSidecarLabels(content, labels) {
  const entries = Object.entries(labels || {})
    .map(([k, v]) => [String(k).trim(), String(v ?? '').trim()])
    .filter(([k, v]) => k && v)
    .sort(([a], [b]) => a.localeCompare(b))
  if (entries.length === 0) return { content, changed: false }

  const existing = parseSidecarLabels(content)
  const merged = { ...existing }
  let changed = false
  for (const [k, v] of entries) {
    if (merged[k] !== v) {
      merged[k] = v
      changed = true
    }
  }
  if (!changed) return { content, changed: false }

  const sortedMerged = Object.entries(merged).sort(([a], [b]) => a.localeCompare(b))
  const block = ['labels:', ...sortedMerged.map(([k, v]) => `  - ${k}: "${escapeYAMLQuoted(v)}"`)]

  const lines = String(content || '').split('\n')
  let start = -1
  let end = -1
  for (let i = 0; i < lines.length; i++) {
    const t = lines[i].trim()
    if (t === 'labels:' || t.startsWith('labels:')) {
      start = i
      end = i
      if (!t.includes('{')) {
        for (let j = i + 1; j < lines.length; j++) {
          const jt = lines[j].trim()
          if (jt === '' || jt.startsWith('#')) { end = j; continue }
          if (lines[j].startsWith(' ') || lines[j].startsWith('\t') || jt.startsWith('- ')) {
            end = j
            continue
          }
          break
        }
      }
      break
    }
  }
  let outLines
  if (start >= 0) {
    outLines = [...lines.slice(0, start), ...block, ...lines.slice(end + 1)]
  } else {
    const impIdx = lines.findIndex((ln) => ln.trim().startsWith('importance:'))
    if (impIdx >= 0) {
      outLines = [...lines.slice(0, impIdx), ...block, ...lines.slice(impIdx)]
    } else {
      const trimmedTail = lines.length > 0 && lines[lines.length - 1] === '' ? lines.slice(0, -1) : lines
      outLines = [...trimmedTail, ...block, '']
    }
  }
  let out = outLines.join('\n')
  if (!out.endsWith('\n')) out += '\n'
  return { content: out, changed: true }
}

function walk(dir, out = []) {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    if (ent.name.startsWith('.') && ent.name !== '.') continue
    if (SKIP_DIRS.has(ent.name) || ent.name === 'friddle_decision.md') continue
    const p = path.join(dir, ent.name)
    if (ent.isDirectory()) walk(p, out)
    else if (ent.isFile() && ent.name.endsWith('.md')) out.push(p)
  }
  return out
}

export function metaFor(relPath) {
  const base = path.basename(relPath, '.md')
  const special = SPECIAL[relPath]
  if (special) return special
  const stem = base.toLowerCase().replace(/[^a-z0-9\u4e00-\u9fa5._-]+/g, '-').replace(/^-+|-+$/g, '') || 'doc'
  let importance = 60, tagType = 'doc', folderTag = null
  for (const [prefix, imp, type, tag] of FOLDER) {
    if (relPath.startsWith(prefix)) { importance = imp; tagType = type; folderTag = tag; break }
  }
  if (base === 'README') return { tags: [[stem, 'doc'], ['index', 'doc']], importance: Math.min(importance, 60) }
  const tags = [[stem, tagType]]
  if (folderTag && folderTag !== stem) tags.push([folderTag, 'doc'])
  return { tags, importance }
}

export function render(meta, labels = {}) {
  const lines = ['# 元数据侧车（R-DOC-6）：正文以同名 .md 为准；导出/GitHub 镜像保留', 'tags:']
  for (const [tag, type] of meta.tags) lines.push(`  - {tag: ${tag}, tag_type: ${type}}`)
  const sortedLabels = Object.entries(labels || {})
    .map(([k, v]) => [String(k).trim(), String(v ?? '').trim()])
    .filter(([k, v]) => k && v)
    .sort(([a], [b]) => a.localeCompare(b))
  if (sortedLabels.length > 0) {
    lines.push('labels:')
    for (const [k, v] of sortedLabels) lines.push(`  - ${k}: "${escapeYAMLQuoted(v)}"`)
  }
  lines.push(`importance: ${meta.importance}`, '')
  return lines.join('\n')
}

export function parseCLIArgs(argv) {
  const opts = {
    root: '',
    force: false,
    updateLabels: false,
    fromGit: false,
    commit: '',
    files: [],
    labels: {}
  }
  const flagToLabel = {
    '--trigger-run': 'core/trigger-run',
    '--trigger-event': 'core/trigger-event',
    '--trigger-issue': 'core/trigger-issue',
    '--trigger-kind': 'core/trigger-kind',
    '--lesson-repeat': 'core/lesson-repeat'
  }
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i]
    if (a === '--force') { opts.force = true; continue }
    if (a === '--update-labels') { opts.updateLabels = true; continue }
    if (a === '--from-git') { opts.fromGit = true; continue }
    if (a === '--commit') { opts.commit = argv[++i] || ''; opts.fromGit = true; continue }
    if (a.startsWith('--commit=')) { opts.commit = a.slice('--commit='.length); opts.fromGit = true; continue }
    if (a === '--file') { opts.files.push(argv[++i] || ''); continue }
    if (a.startsWith('--file=')) { opts.files.push(a.slice('--file='.length)); continue }
    if (a === '--files') {
      for (const s of (argv[++i] || '').split(',')) if (s.trim()) opts.files.push(s.trim())
      continue
    }
    if (a.startsWith('--files=')) {
      for (const s of a.slice('--files='.length).split(',')) if (s.trim()) opts.files.push(s.trim())
      continue
    }
    if (a === '--label' || a.startsWith('--label=')) {
      const kv = a === '--label' ? (argv[++i] || '') : a.slice('--label='.length)
      const eq = kv.indexOf('=')
      if (eq <= 0) throw new Error(`--label 须为 k=v 词形: ${JSON.stringify(kv)}`)
      opts.labels[kv.slice(0, eq).trim()] = unquote(kv.slice(eq + 1))
      continue
    }
    let matchedFlag = false
    for (const [flag, key] of Object.entries(flagToLabel)) {
      if (a === flag) { opts.labels[key] = argv[++i] || ''; matchedFlag = true; break }
      if (a.startsWith(`${flag}=`)) { opts.labels[key] = a.slice(flag.length + 1); matchedFlag = true; break }
    }
    if (matchedFlag) continue
    if (a.startsWith('-')) throw new Error(`未知参数: ${a}`)
    if (!opts.root) opts.root = a
  }
  opts.root = path.resolve(opts.root || process.cwd())
  return opts
}

export function runCLI(argv) {
  const opts = parseCLIArgs(argv)
  const cliErrs = validateTriggerLabels(opts.labels)
  if (cliErrs.length > 0) throw new Error(`触发元数据词形非法: ${cliErrs.join('; ')}`)

  const rel = (p) => path.relative(opts.root, p).split(path.sep).join('/')
  const files = opts.files.length > 0
    ? opts.files.map((f) => path.resolve(opts.root, f)).filter((p) => fs.existsSync(p) && p.endsWith('.md'))
    : walk(opts.root)

  const commitCache = opts.commit ? parseTriggerLabelsFromCommitMsg(readGitCommitMsg(opts.root, '', opts.commit)) : null
  let created = 0, updated = 0, kept = 0

  for (const file of files) {
    const relPath = rel(file)
    const sidecar = `${file}.metadatainfo`
    const exists = fs.existsSync(sidecar)
    const existingRaw = exists ? fs.readFileSync(sidecar, 'utf8') : ''
    const existingLabels = exists ? parseSidecarLabels(existingRaw) : {}

    const mdRaw = fs.readFileSync(file, 'utf8')
    const fmLabels = parseTriggerLabelsFromFrontmatter(mdRaw)
    const gitLabels = opts.fromGit
      ? (commitCache || parseTriggerLabelsFromCommitMsg(readGitCommitMsg(opts.root, relPath, '')))
      : {}
    const mergedLabels = { ...existingLabels, ...gitLabels, ...fmLabels, ...opts.labels }
    const errs = validateTriggerLabels(mergedLabels)
    if (errs.length > 0) throw new Error(`${relPath}: ${errs.join('; ')}`)

    if (exists && !opts.force) {
      if (opts.updateLabels && Object.keys(mergedLabels).length > 0) {
        const { content, changed } = mergeSidecarLabels(existingRaw, mergedLabels)
        if (changed) {
          fs.writeFileSync(sidecar, content)
          updated++
          continue
        }
      }
      kept++
      continue
    }
    fs.writeFileSync(sidecar, render(metaFor(relPath), mergedLabels))
    created++
  }
  return { created, updated, kept, total_md: files.length, root: opts.root }
}

const isMain = process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href
if (isMain) {
  try {
    const res = runCLI(process.argv.slice(2))
    console.log(`metadatainfo: created=${res.created} updated=${res.updated} kept=${res.kept} total_md=${res.total_md} root=${res.root}`)
  } catch (err) {
    console.error(`metadatainfo ERROR: ${err.message}`)
    process.exit(1)
  }
}
