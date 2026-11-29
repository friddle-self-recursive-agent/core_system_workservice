/* w7lines_split.test.mjs —— #100 分行律 web 侧机械闸：
 * 活体样例（concept-visibility 结果注记一段墙）逐行、幂等、空/单事项零翻转、
 * 引用串逐条、长度兜底、结果注记渲染（pre-wrap + XSS 转义 + 建议分行）、词条在册。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { enEntries, w7SplitLines as splitLines, w7NeedsLineSplit as needsLineSplit, w7ResultNoteHtml as resultNoteHtml } from '../src/core/i18n-en.js';

const LIVE_WALL = 'V 批 22/22 销项完成：core_system_workservice agent/concept-visibility 三提交（495d366 V 批全量 / b177997 merge 57e71a8 S 批 / f349675 index 清理）; 待合并队列落地：web npm test 70 pass 0 fail；Playwright 活体 16/16 pass 0 pageerror；Verify 通过（R-TYPE-3 code=personal-info+max-file-lines+connectops audit unbound 显式、agent=独立 verifier verdict:pass、human=待用户）；V-18 两条路径实测后端-前端直调 403 fail-closed → 后端新增 GET /v1/code-audit/findings 只读投影（snapshot.codeAudit 不冒充）；落地需合并 agent/concept-visibility→main 并重建 cored 后端只读面才生效';

test('活体结果注记：一段墙 → ≥8 行，提交/验证/待办各自成行', () => {
  assert.equal(needsLineSplit(LIVE_WALL), true);
  const got = splitLines(LIVE_WALL);
  const lines = got.split('\n');
  assert.ok(lines.length >= 8, `应拆 ≥8 行，实得 ${lines.length}：
${got}`);
  for (const want of [
    '495d366 V 批全量', 'b177997 merge 57e71a8 S 批', 'f349675 index 清理',
    '待合并队列落地：web npm test 70 pass 0 fail',
    'Playwright 活体 16/16 pass 0 pageerror',
    'agent=独立 verifier verdict:pass', 'human=待用户',
    '落地需合并 agent/concept-visibility→main 并重建 cored 后端只读面才生效',
  ]) {
    assert.ok(lines.includes(want), `缺行 ${want}；实际：\n${got}`);
  }
  for (const frag of ['22/22', 'R-TYPE-3', '403 fail-closed', 'snapshot.codeAudit']) {
    assert.ok(got.includes(frag), `拆分丢词 ${frag}`);
  }
  assert.equal(needsLineSplit(got), false, '拆后不应再判违规');
});

test('幂等 + 空/单事项零翻转 + 分类空行保留', () => {
  for (const raw of ['', '   \n\t ', '只做了一件事。', '待办：合并分支', '红、橙、黄', '第一行\n第二行', LIVE_WALL, '1. 提交：三个\n2. 验证：全绿']) {
    assert.equal(splitLines(splitLines(raw)), splitLines(raw), `非幂等：${raw}`);
  }
  for (const raw of ['', '只做了一件事。', '红、橙、黄']) {
    assert.equal(splitLines(raw), raw, `单事项零翻转失败：${raw}`);
  }
  assert.equal(splitLines('A\n\nB'), 'A\n\nB');
});

test('枚举序号 / 分号 / 引用串 / 长行兜底', () => {
  assert.equal(splitLines('做了三件事：1. 提交修复 2. 跑通测试 3. 写回回评'),
    '做了三件事：\n1. 提交修复\n2. 跑通测试\n3. 写回回评');
  assert.equal(splitLines('提交完成；验证通过；待用户审批'), '提交完成\n验证通过\n待用户审批');
  assert.equal(needsLineSplit('提交完成；验证通过'), false, '规则4：第2个分号才算违规');
  const refs = splitLines('提交（abc1234 修了 A / def5678 修了 B / feed123 修了 C）');
  for (const ref of ['abc1234 修了 A', 'def5678 修了 B', 'feed123 修了 C']) {
    assert.ok(refs.includes(ref), `引用未逐条成行 ${ref}：\n${refs}`);
  }
  const long = '这是一个很长的结果注记，'.repeat(12);
  const got = splitLines(long);
  assert.notEqual(got, long, '超长行应按句读拆行');
  for (const line of got.split('\n')) assert.ok([...line].length <= 120);
});

test('结果注记渲染：逐行 div + pre-wrap + XSS 转义 + 建议分行提示', () => {
  const html = resultNoteHtml('提交完成；验证通过；<img src=x onerror=alert(1)>');
  assert.match(html, /white-space:pre-wrap/);
  assert.match(html, /class="w7-line"/);
  assert.ok(!html.includes('<img'), '原文必须转义');
  assert.ok(html.includes('&lt;img'), '原文字符保真转义');
  assert.ok(html.includes('建议分行'), '墙文本给建议分行提示');
  const clean = resultNoteHtml('只做了一件事。');
  assert.ok(!clean.includes('建议分行'), '已合规文本不打扰');
});

test('#100 词条在 EN 词典尾部（i18n-en.js 单源装载）', () => {
  const dict = new Map(enEntries);
  for (const [k, v] of [
    ['建议分行', 'Suggest line breaks'],
    ['一项一行', 'one item per line'],
    ['已按一行一事展开', 'Expanded to one item per line'],
    ['引用独占一行', 'Keep each reference on its own line'],
  ]) {
    assert.equal(dict.get(k), v);
  }
  // trFn 注入：EN 渲染走 i18n 的 t()，提示词随之切换（中文源词形为缺席回退）。
  const en = resultNoteHtml('提交完成；验证通过；待审批', (k) => dict.get(k) || k);
  assert.ok(en.includes('Suggest line breaks'));
});
