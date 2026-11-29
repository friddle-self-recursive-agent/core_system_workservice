/* docface.test.mjs —— issue #35 会话详情页「文档修改」清单三面可见（界面面机械锚）。
 * 归一（normalizeDocEdits：面缺席/行数/草稿/审批态）、渲染（docEditsHtml：文件路径+变更摘要+
 * 时间+状态 chip+注入转义）、英文词条（i18n-en 追加不重排）。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { normalizeDocEdits, docEditsHtml } from '../src/screens/chat.js'

const LOAD = {
  sessionId: 'session-8b71065f',
  involved: 'Session/cored/session-8b71065f',
  count: 3,
  items: [
    {
      ts: '2026-11-29T08:00:00Z', eventId: 'ev-1', type: 'SessionDocEdited',
      involved: 'Session/cored/session-8b71065f',
      dedupKey: 'sessiondoc:session-8b71065f:core_design/rule/rule_ux.md:abcd1234:edit:0→12',
      repo: 'core_design', path: 'rule/rule_ux.md', resource: 'DesignDoc/core_design/rule/rule_ux.md',
      hash: 'abcd1234', action: 'edit', oldLines: 0, newLines: 12,
      summary: '新增 R-UX-11 节：文档修改清单', status: 'review',
      draft: { present: true, summary: '新增 R-UX-11 节：文档修改清单', fieldManager: 'session:docface:session-8b71065f', updatedAt: '2026-11-29T08:00:01Z' },
      appliedAt: null,
    },
    {
      ts: '2026-11-29T08:01:00Z', eventId: 'ev-2', type: 'SessionDocEdited',
      involved: 'Session/cored/session-8b71065f',
      dedupKey: 'sessiondoc:session-8b71065f:core_design/rule/rule.md:efgh5678:edit:30→31',
      repo: 'core_design', path: 'rule/rule.md', resource: 'DesignDoc/core_design/rule/rule.md',
      hash: 'efgh5678', action: 'edit', oldLines: 30, newLines: 31,
      summary: '目录行补 R-UX-11', status: 'applied', draft: null,
      appliedAt: '2026-11-29T08:05:00Z',
    },
    {
      ts: '2026-11-29T08:02:00Z', eventId: 'ev-3', type: 'SessionDocEdited',
      involved: 'Session/cored/session-8b71065f',
      dedupKey: 'sessiondoc:session-8b71065f:workspace/notes.md:9999aaaa:create:0→4',
      repo: '', path: 'notes.md', resource: '', hash: '9999aaaa', action: 'create',
      oldLines: 0, newLines: 4, summary: null, status: 'untracked', draft: null, appliedAt: null,
    },
  ],
}

test('#35 normalizeDocEdits：事件/草稿/Apply 三态现读（缺席不冒充空）', () => {
  const m = normalizeDocEdits(LOAD, 'session-8b71065f')
  assert.equal(m.present, true)
  assert.equal(m.count, 3)
  assert.equal(m.items.length, 3)
  assert.deepEqual(m.items.map((x) => x.status), ['review', 'applied', 'untracked'])
  assert.equal(m.items[0].path, 'rule/rule_ux.md')
  assert.equal(m.items[0].delta, '0→12')
  assert.equal(m.items[0].draftPresent, true)
  assert.equal(m.items[0].summary, '新增 R-UX-11 节：文档修改清单')
  assert.equal(m.items[1].appliedAt, '2026-11-29T08:05:00Z')
  assert.equal(m.items[2].repo, '')
  assert.equal(normalizeDocEdits({ error: 'x' }, 's1').present, false)
  assert.equal(normalizeDocEdits(null, 's1').items.length, 0)
})

test('#35 docEditsHtml：文件路径+变更摘要+状态 chip+深链；注入转义', () => {
  const html = docEditsHtml(normalizeDocEdits(LOAD, 'session-8b71065f'))
  assert.match(html, /文档修改/)
  assert.match(html, /rule\/rule_ux\.md/)
  assert.match(html, /新增 R-UX-11 节：文档修改清单/)
  assert.match(html, /草稿待审/)
  assert.match(html, /已生效/)
  assert.match(html, /仅留痕/)
  assert.match(html, /data-go="#\/designdoc\/core_design\/rule\/rule_ux\.md"/)
  assert.match(html, /0→12/)
  assert.match(html, /工作树有改动未回填/), '未回填醒目提示在场'
  // 注入：恶意路径/摘要不裸插标签
  const evil = normalizeDocEdits({ count: 1, items: [{ path: '<img src=x onerror=alert(1)>', status: 'review', summary: '<script>bad()</script>', repo: '' }] }, 's')
  const evilHtml = docEditsHtml(evil)
  assert.ok(!evilHtml.includes('<img') && !evilHtml.includes('<script>'), 'HTML 注入被转义')
  assert.ok(evilHtml.includes('&lt;img'), '转义字面量在场')
})

test('#35 空态/面缺席显式词形（不冒充空清单）', () => {
  const empty = docEditsHtml({ present: true, count: 0, items: [] })
  assert.match(empty, /无文档修改记录/)
  const absent = docEditsHtml({ present: false, count: 0, items: [] })
  assert.match(absent, /文档修改暂不可读/)
  assert.match(absent, /面缺席/)
})

test('#35 英文词条追加在 i18n-en.js 尾部（未重排既有行）', () => {
  const p = fileURLToPath(new URL('../src/core/i18n-en.js', import.meta.url))
  const src = readFileSync(p, 'utf8')
  for (const zh of ['文档修改', '草稿待审', '已生效', '仅留痕', '无文档修改记录。']) {
    assert.ok(src.includes('["' + zh + '",'), zh + ' 英文词条在场')
  }
  assert.ok(src.indexOf('["文档修改",') > src.indexOf('["对象现值 spec.status'), '新词条追加在末尾')
})
