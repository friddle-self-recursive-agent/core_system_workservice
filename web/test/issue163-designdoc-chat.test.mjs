import { consoleDom, modalShown, shownToast } from './helpers/console-dom.mjs'
/* issue163-designdoc-chat.test.mjs —— #163 设计文档工作台「修改文档」主通路：
 * 屏头显眼主按钮（非 ghost）+ 复用 doc-chat.js 原地对话（锚=repo/path）+ 文档提取/提示纯函数
 * + 注入 applyModified 走 /v1/design-docs/apply（baseSha 乐观锁、SystemChannel 由后端必发）
 * + onApplied 触发本屏 HEAD 现读刷新；chatfaces 缺席诚实降级沿用既有形态。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { designDocActionsHtml } from '../src/screens/misc.js'
import { buildDocEditPrompt, extractDocBlock } from '../src/screens/doc-chat.js'

const SRC = fileURLToPath(new URL('../src/screens/', import.meta.url))

test('#163 屏头「修改文档」=显眼主按钮（btn-primary 非 ghost），未选档不出入口', () => {
  const html = designDocActionsHtml({ repo: 'core_design', path: 'rule/rule_ux.md' })
  assert.match(html, /class="btn btn-primary sm"/, '主按钮非 ghost')
  assert.ok(!/btn-ghost/.test(html), '零 ghost')
  assert.match(html, /data-dd-chatfix/, '原地对话锚在场')
  assert.match(html, /修改文档/)
  assert.match(html, /data-dd-history[^>]*>查看历史/)
  const readOnly = designDocActionsHtml({ repo: 'core_design', path: 'rule/a.md', readOnly: true })
  assert.match(readOnly, /data-dd-history/)
  assert.doesNotMatch(readOnly, /data-dd-chatfix/)
  assert.equal(designDocActionsHtml(null), '', '未选档=空（无文档可改不造入口）')
  assert.equal(designDocActionsHtml({ repo: 'x' }), '', 'path 缺席=空')
})

test('#163 buildDocEditPrompt：自带当前全文+意图+代码块输出要求（文档面非 YAML 口径）', () => {
  const p = buildDocEditPrompt({ kind: 'DesignDoc', scope: 'core_design', name: 'a.md' }, '# 旧标题\n', '改标题')
  assert.match(p, /core_design\/a\.md/, 'repo/path 锚在场')
  assert.match(p, /修改意图：改标题/)
  assert.match(p, /```\n# 旧标题/, '当前全文在场')
  assert.match(p, /完整文档全文.*代码块/, '输出要求在场')
  assert.ok(!/YAML 声明/.test(p), '')
})

test('#163 extractDocBlock：取最后一个非空代码块；无块=空串诚实', () => {
  const reply = '说明在前。\n```\n# 第一段\n```\n中间。\n```md\n# 最终文档\n正文。\n```\n尾。'
  assert.equal(extractDocBlock(reply), '# 最终文档\n正文。')
  assert.equal(extractDocBlock('没有代码块'), '')
  assert.equal(extractDocBlock('```\n   \n```'), '')
})

test('#163→2026-12-04 接线：按钮进三栏详情页，对话管线/文档写面迁到 designdoc-edit', () => {
  // 设计文档工作台（动作条/读面装配）已从 misc.js 拆到 design-doc-reader.js。
  const misc = readFileSync(SRC + 'design-doc-reader.js', 'utf8')
  const dc = readFileSync(SRC + 'doc-chat.js', 'utf8')
  const edit = readFileSync(SRC + 'designdoc-edit.js', 'utf8')
  const main = readFileSync(SRC.replace('screens/', '') + 'main.js', 'utf8')
  assert.match(misc, /actions\.innerHTML = designDocActionsHtml\(\{ \.\.\.data, repo, path, readOnly: data\.readOnly === true, disabled: data\.disabled === true \}\)/, '正文读取成功后按只读与停用状态挂修改按钮')
  assert.match(misc, /bindDesignDocChat\(el, ctx, \{ repo, path \}\)/, '按钮有绑定')
  assert.match(misc, /designdoc\/' \+ encodeURIComponent\(sel\.repo\)[\s\S]{0,120}\+ '\/edit'/, '按钮导航到修改详情页（不再弹窗）')
  assert.ok(!/openDocChat\(\{/.test(misc), '工作台不再原地开对话面板')
  assert.match(main, /\.route\('designdoc\/:repo\/:path\/edit', lazyScreen\('designdocEdit'\)\)/, '详情页路由已注册')
  assert.match(edit, /openDocChat\(\{[\s\S]*?mount: mid/, '中栏复用 doc-chat 管线')
  assert.match(edit, /buildPrompt: buildDocEditPrompt[\s\S]*?extractApply: extractDocBlock[\s\S]*?applyModified:/, '注入文档口径')
  assert.match(edit, /v1\/design-docs\/apply/, '写面=design-docs/apply')
  assert.match(edit, /baseSha/, 'baseSha 乐观锁在场')
  assert.match(edit, /onApplied:/, 'Apply 后左右两栏 HEAD 现读刷新')
  assert.match(edit, /hydrateRelevance\(/, '右栏相关性现读')
  assert.match(dc, /chatfaces\.js 缺席/, 'chatfaces 缺席诚实降级形态保留')
  assert.match(dc, /core-faces\.js/, '#279 通路回落 core 内置会话面（宿主缺席不再恒「未注入」）')
  assert.match(dc, /host\.send === 'function' && typeof host\.create === 'function'/, '#279 宿主面命中闸=本面板所需最小方法族')
  assert.match(dc, /notice\/error/, '#279 失败回执展示（不静默转圈）')
  assert.match(dc, /o\.applyModified/, 'doc-chat 允许注入设计文档写面')
  assert.match(dc, /mounted/, 'doc-chat 支持挂载到指定容器（非 modal）')
})

const flush = () => new Promise((r) => setTimeout(r, 0))

test('#163 原地对话 Apply 全链：注入 buildPrompt/extractApply/applyModified → diff → 人审 Apply → onApplied', async (t) => {
  const { openDocChat } = await import('../src/screens/doc-chat.js')
  const { window, app } = consoleDom(t)
  let sent = ''
  window.__CC = { chatFaces: {
    create: async () => ({ status: 200, data: { sessionId: 'session-dd' } }),
    send: async (_sid, text) => { sent = text; return { status: 200 } },
    transcript: async () => ({ status: 200, data: { events: [
      { type: 'user/message', seq: 1, data: { source: { kind: 'user' }, content: [{ type: 'text', text: '改标题' }] } },
      { type: 'assistant/message', seq: 2, data: { message: { content: [{ type: 'text', text: '好的\n```md\n# 新标题\n```' }] } } },
    ] } }),
    state: async () => ({ status: 200, data: { running: false } }),
    stop: async () => ({}),
  } }
  let applied = null
  let refreshed = null
  let refreshedSha = null
  let modal = null
  try {
    openDocChat({
      title: '修改文档', refKey: 'designdoc|core_design|a.md',
      ref: { kind: 'DesignDoc', scope: 'core_design', name: 'a.md' },
      current: '# 旧标题\n', ctx: {},
      buildPrompt: buildDocEditPrompt, extractApply: extractDocBlock,
      applyModified: async (m) => { applied = m; return { ok: true, data: { sha: 'abcdef123456' } } },
      onApplied: (m, sha) => { refreshed = m; refreshedSha = sha },
    })
    modal = app.children[0]
    await modalShown(modal)
    const node = modal.querySelector('.chat-modal-body').children[0]
    node.querySelector('[data-dc-text]').value = '改标题'
    node.querySelector('[data-dc-send]').click()
    await flush()
    assert.match(sent, /请修改设计文档 core_design\/a\.md/, '首条自带 repo/path 锚与全文')
    assert.match(sent, /# 旧标题/, '当前全文在首条消息里')
    node.querySelector('[data-dc-preview]').click()
    const applyBtn = node.querySelector('[data-dc-diff]').querySelector('[data-dc-apply]')
    assert.ok(applyBtn, '提取文档块后出人审 Apply')
    applyBtn.click()
    await flush()
    assert.equal(applied, '# 新标题', 'Apply 经注入的设计文档写面（非对象 api.apply）')
    assert.equal(refreshed, '# 新标题', 'onApplied 触发本屏 HEAD 现读')
    assert.equal(refreshedSha, 'abcdef123456', '回执 sha 交给 onApplied 换锁基准（同面板续跑不撞 409）')
    const msg = node.querySelector('[data-dc-msg]')
    assert.match(msg.textContent, /sha=abcdef12/, '回执显示 HEAD sha（设计文档口径）')
    await shownToast(app)
  } finally {
    if (modal) {
      const x = modal.querySelector('[data-cc-modal-x]')
      if (x) x.click()
      await flush()
    }
  }
})
