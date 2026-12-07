// gen_metadatainfo_336.test.mjs —— #336 待修 2：gen-metadatainfo.mjs 与 metadatainfo.sh
// 结构化触发元数据 labels（core/trigger-run / trigger-event / trigger-issue / trigger-kind /
// lesson-repeat）的提取、生成、幂等合并、git commit 抽取与非法词形拒绝测试。
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import {
  mergeSidecarLabels,
  parseSidecarLabels,
  parseTriggerLabelsFromCommitMsg,
  parseTriggerLabelsFromFrontmatter,
  runCLI,
  validateTriggerLabels
} from './gen-metadatainfo.mjs'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const LINT_SH = path.join(__dirname, 'metadatainfo.sh')

test('parseTriggerLabelsFromFrontmatter 支持 metadata.labels / 顶层 labels / 注释头', () => {
  const md1 = [
    '---',
    'name: rule-ctx',
    'metadata:',
    '  labels:',
    '    core/trigger-run: "28886"',
    '    core/trigger-kind: rule-gap',
    '    core/lesson-repeat: "3"',
    '---',
    '# 正文'
  ].join('\n')
  assert.deepEqual(parseTriggerLabelsFromFrontmatter(md1), {
    'core/trigger-run': '28886',
    'core/trigger-kind': 'rule-gap',
    'core/lesson-repeat': '3'
  })

  const md2 = [
    '---',
    'labels:',
    '  - core/trigger-issue: "Repository/global/core_system_workservice#336"',
    '  - core/trigger-event: "evt-901"',
    '---',
    '<!-- provenance: core/trigger-run=28477 -->',
    '# 正文'
  ].join('\n')
  assert.deepEqual(parseTriggerLabelsFromFrontmatter(md2), {
    'core/trigger-run': '28477',
    'core/trigger-issue': 'Repository/global/core_system_workservice#336',
    'core/trigger-event': 'evt-901'
  })
})

test('parseTriggerLabelsFromCommitMsg 提取 git trailers 与行内词形', () => {
  const msg = [
    'docs(rule): 补齐 R-CTX-7 记忆插入纪律',
    '',
    'core/trigger-run: 28886',
    'core/trigger-event: evt-336',
    'core/trigger-issue: Repository/global/core_system_workservice#336',
    'core/trigger-kind: rule-gap',
    'core/lesson-repeat: 2'
  ].join('\n')
  assert.deepEqual(parseTriggerLabelsFromCommitMsg(msg), {
    'core/trigger-run': '28886',
    'core/trigger-event': 'evt-336',
    'core/trigger-issue': 'Repository/global/core_system_workservice#336',
    'core/trigger-kind': 'rule-gap',
    'core/lesson-repeat': '2'
  })
})

test('validateTriggerLabels 拒绝非法词形', () => {
  assert.equal(validateTriggerLabels({
    'core/trigger-run': '28886',
    'core/trigger-event': 'evt-1',
    'core/trigger-issue': 'Repository/global/core_system_workservice#336',
    'core/trigger-kind': 'rule-gap',
    'core/lesson-repeat': '2'
  }).length, 0)

  assert.ok(validateTriggerLabels({ 'core/trigger-run': 'abc' }).length > 0)
  assert.ok(validateTriggerLabels({ 'core/lesson-repeat': '0' }).length > 0)
  assert.ok(validateTriggerLabels({ 'core/trigger-event': 'bad event with space' }).length > 0)
})

test('mergeSidecarLabels 保留手写 tags/importance 并幂等合并 labels', () => {
  const orig = [
    '# 元数据侧车（R-DOC-6）',
    'tags:',
    '  - {tag: custom-curated, tag_type: domain}',
    'importance: 95',
    ''
  ].join('\n')
  const r1 = mergeSidecarLabels(orig, {
    'core/trigger-run': '28886',
    'core/trigger-issue': 'Repository/global/core_system_workservice#336'
  })
  assert.equal(r1.changed, true)
  assert.match(r1.content, /custom-curated/)
  assert.match(r1.content, /importance: 95/)
  assert.deepEqual(parseSidecarLabels(r1.content), {
    'core/trigger-run': '28886',
    'core/trigger-issue': 'Repository/global/core_system_workservice#336'
  })
  // 二次同值合并严格幂等
  const r2 = mergeSidecarLabels(r1.content, { 'core/trigger-run': '28886' })
  assert.equal(r2.changed, false)
  assert.equal(r2.content, r1.content)
})

test('端到端：--from-git 提取提交触发元数据写侧车并通过 metadatainfo.sh 校验', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'meta-336-'))
  try {
    fs.mkdirSync(path.join(dir, 'rule'), { recursive: true })
    const doc = path.join(dir, 'rule', 'rule_ctx.md')
    fs.writeFileSync(doc, '# R-CTX\n\n测试正文\n')
    execFileSync('git', ['init', '-q'], { cwd: dir })
    execFileSync('git', ['config', 'user.email', 'test@example.com'], { cwd: dir })
    execFileSync('git', ['config', 'user.name', 'Test'], { cwd: dir })
    execFileSync('git', ['add', 'rule/rule_ctx.md'], { cwd: dir })
    execFileSync('git', ['commit', '-q', '-m',
      'docs(ctx): 更新规则\n\ncore/trigger-run: 28886\ncore/trigger-issue: Repository/global/core_system_workservice#336\ncore/trigger-kind: rule-gap\ncore/lesson-repeat: 2'
    ], { cwd: dir })

    const res = runCLI([dir, '--from-git', '--file', 'rule/rule_ctx.md'])
    assert.equal(res.created, 1)
    const sidecarPath = `${doc}.metadatainfo`
    const sidecar = fs.readFileSync(sidecarPath, 'utf8')
    assert.deepEqual(parseSidecarLabels(sidecar), {
      'core/trigger-run': '28886',
      'core/trigger-issue': 'Repository/global/core_system_workservice#336',
      'core/trigger-kind': 'rule-gap',
      'core/lesson-repeat': '2'
    })

    // 侧车入 git 后 metadatainfo.sh 通过
    execFileSync('git', ['add', 'rule/rule_ctx.md.metadatainfo'], { cwd: dir })
    execFileSync('bash', [LINT_SH, dir], { stdio: 'pipe' })

    // --update-labels 覆盖单键且不丢其余键与手写 tags
    const res2 = runCLI([dir, '--update-labels', '--file', 'rule/rule_ctx.md', '--lesson-repeat', '3'])
    assert.equal(res2.updated, 1)
    assert.equal(parseSidecarLabels(fs.readFileSync(sidecarPath, 'utf8'))['core/lesson-repeat'], '3')
    assert.equal(parseSidecarLabels(fs.readFileSync(sidecarPath, 'utf8'))['core/trigger-run'], '28886')

    // 写入非法 core/trigger-run 时 metadatainfo.sh 必须失败
    fs.writeFileSync(sidecarPath, sidecar.replace('"28886"', '"not-a-number"'))
    assert.throws(() => execFileSync('bash', [LINT_SH, dir], { stdio: 'pipe' }))
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})
