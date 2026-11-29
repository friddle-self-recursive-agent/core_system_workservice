// frontmatter 拆分测试（scheme-chips 渲染器已退役，对应测试随死导出删除）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { splitFrontmatter } from '../src/render/md.js'

test('splitFrontmatter：拆 --- 头与正文，缺头/未闭合不误拆', () => {
  assert.deepEqual(splitFrontmatter('---\nname: goal\n---\n# 正文'), { fm: 'name: goal', body: '# 正文' })
  assert.deepEqual(splitFrontmatter('# 无头'), { fm: '', body: '# 无头' })
  assert.deepEqual(splitFrontmatter('---\nname: x\n未闭合'), { fm: '', body: '---\nname: x\n未闭合' })
})
