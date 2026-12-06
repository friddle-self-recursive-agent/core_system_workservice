/* issue257-code-ref.test.mjs —— #257 代码路径 ref 不再落「未在文档库中找到」死胡同：
 * 后缀识别 → 仓候选 → blob 链（chips.repoUrl 单一口径）→ 出口卡必有可点动作。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { looksLikeCodePath, codeReposOf, codeRefBlobUrl, codeRefHintHtml } from '../src/screens/ref-detail.js'

test('#257 looksLikeCodePath：代码后缀=代码文件，文档路径不算', () => {
  assert.equal(looksLikeCodePath('connectors/magpie/install.go'), true)
  assert.equal(looksLikeCodePath('web/src/main.js'), true)
  assert.equal(looksLikeCodePath('a/b/Session.tsx'), true)
  assert.equal(looksLikeCodePath('docs/rule.md'), false, 'md 属文档面')
  assert.equal(looksLikeCodePath('design/rule'), false, '无后缀不算代码')
  assert.equal(looksLikeCodePath(''), false)
  assert.equal(looksLikeCodePath('a b/c.go'), false, '带空白不是路径')
})

test('#257 codeReposOf：前缀只排序，不臆断归属；注入名优先', () => {
  const svc = codeReposOf('connectors/magpie/install.go')
  assert.equal(svc[0], 'core_system_workservice', 'connectors/ 前缀=服务仓优先')
  const plug = codeReposOf('plugin/src/index.ts')
  assert.equal(plug[0], 'core_system_dsh_plugin')
  assert.ok(new Set(svc).size === svc.length, '候选去重')
  assert.ok(svc.length <= 4, '候选封顶 4')
  assert.deepEqual(codeReposOf('x.go', ['myrepo']), ['myrepo'], '部署注入仓名优先于公开家族')
})

test('#257 codeRefBlobUrl：org/仓名口径走 chips.repoUrl，非法=空串', () => {
  const u = codeRefBlobUrl('core_system_workservice', 'connectors/magpie/install.go')
  assert.match(u, /^https:\/\/github\.com\/[^/]+\/core_system_workservice\/blob\/main\/connectors\/magpie\/install\.go$/)
  assert.equal(codeRefBlobUrl('', 'a.go'), '')
  assert.equal(codeRefBlobUrl('core_system_workservice', ''), '')
  assert.match(codeRefBlobUrl('x', 'a b.go'), /%20/, '路径段编码，不拼坏 URL')
})

test('#257 codeRefHintHtml：三个出口齐全，且不再出现文档库死胡同文案', () => {
  const html = codeRefHintHtml('connectors/magpie/install.go')
  assert.match(html, /blob\/main\/connectors\/magpie\/install\.go/, '候选仓 blob 直达')
  assert.match(html, /data-cc-copy-path="connectors\/magpie\/install\.go"/, '复制路径出口')
  assert.match(html, /github\.com\/search/, '搜同名文件出口')
  assert.match(html, /代码文件/, '身份说明=代码文件不是文档')
  assert.doesNotMatch(html, /未在文档库中找到/, '死胡同文案退场')
})

test('#257 codeRefTreeUrl：文件所在目录一跳（根文件=仓树根）', async () => {
  const { codeRefTreeUrl } = await import('../src/screens/ref-detail.js')
  const u = codeRefTreeUrl('core_system_workservice', 'connectors/magpie/install.go')
  assert.match(u, /^https:\/\/github\.com\/[^/]+\/core_system_workservice\/tree\/main\/connectors\/magpie$/)
  assert.match(codeRefTreeUrl('core_system_workservice', 'main.go'), /\/tree\/main$/, '根文件回落仓树根')
  assert.equal(codeRefTreeUrl('', 'a.go'), '')
})

test('#257 出口卡标身份（repo@path）并给「查看所在目录」', () => {
  const html = codeRefHintHtml('connectors/magpie/install.go')
  assert.match(html, /core_system_workservice@connectors\/magpie\/install\.go/, '顶部身份=repo@path')
  assert.match(html, /tree\/main\/connectors\/magpie/, '查看所在目录可点')
  assert.match(html, /查看所在目录/)
})

test('#257 chip 区分文/码：代码文件带「码」、文档带「文」、对象 ref 不冒充', async () => {
  const { refsStripHtml } = await import('../src/screens/chat-refs.js')
  const html = refsStripHtml({
    docs: [{ type: 'obj', kind: 'Doc', scope: 'global', name: 'rule', label: 'Doc/global/rule' }],
    files: [
      { type: 'file', path: 'connectors/magpie/install.go', label: 'connectors/magpie/install.go' },
      { type: 'file', path: 'design/rule.md', label: 'design/rule.md' },
    ],
  })
  assert.match(html, /chat-ref-kind code[^>]*>码</, '代码 chip 有「码」徽')
  assert.match(html, /chat-ref-kind doc[^>]*>文</, '文档 chip 有「文」徽')
  /* #292：对象 ref 加人话类型徽（chat-ref-kind obj，Doc→文档）——文/码徽仍只属文件。 */
  assert.equal((html.match(/chat-ref-kind/g) || []).length, 3, '对象 ref=人话类型徽（不冒充文/码）')
  assert.match(html, /chat-ref-kind obj[^>]*>文档</, '对象类型徽出人话')
})
