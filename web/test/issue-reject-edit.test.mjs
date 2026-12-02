/* issue-reject-edit.test.mjs —— 驳回前可编辑具体内容（2026-12-02 用户令
 * 「拒绝前端要可以编辑具体内容」）。判据：审批屏存在编辑面（textarea + 三动作）、
 * 编辑面读对象正文、保存走草稿通路（不是静默丢弃）。 */
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const read = (p) => readFileSync(new URL('../src/screens/' + p, import.meta.url), 'utf8');

test('驳回前编辑面：textarea + 取消/原样驳回/存草稿并驳回', () => {
  const s = read('approvals.js');
  assert.match(s, /驳回前编辑内容/, '编辑面标题在册');
  assert.match(s, /data-rje-text/, '可编辑 textarea 在册');
  assert.match(s, /data-rje="cancel"/, '取消动作');
  assert.match(s, /data-rje="reject"/, '原样驳回动作');
  assert.match(s, /data-rje="save"/, '存草稿并驳回动作');
});

test('编辑面数据源=对象正文；保存=草稿通路', () => {
  const s = read('approvals.js');
  assert.match(s, /ctx\.api\.object\(kind, scope, name\)/, '读被批对象正文');
  assert.match(s, /ctx\.api\.saveDraft\(/, '编辑内容走草稿保存（可稍后 Apply）');
  assert.match(s, /fieldManager: 'console:approve'/, '草稿 fieldManager 与批准同族');
  assert.match(s, /if \(!grant\) \{/, '驳回路径先开编辑面');
});
