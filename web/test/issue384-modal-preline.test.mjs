/* issue384-modal-preline.test.mjs —— #384 五段人读格式写入规则面（R-UX-15）后的三处落地验收：
 * ① confirmModal body 容器恒 white-space:pre-line（一切确认弹窗按行分段——本例「批准（= Apply）」弹窗丢失点）；
 * ② 批准确认弹窗 body=单行事实行 + 五段摘要整块（每段【标签】独立成行、段间 \n\n 空行、附注段明示可忽略）；
 * ③ draftLastSaveNoteOf 回执词形整块透传（\n\n 保留，不折一行）；
 * ④ 规则面锚：core_design rule/rule_ux.md 在册 R-UX-15 条款（#384 用户令「分行要写入 rule」）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const WEB = fileURLToPath(new URL('../', import.meta.url));
const src = (p) => readFileSync(WEB + p, 'utf8');

const SIX = '【结论】提议批准\n\n【改什么】补条款\n\n【为什么】因修复 issue #331\n\n' +
  '【证据】build/vet 绿\n\n【技术附注】（可忽略）机器留痕\n\n【待你操作】批准 / 驳回 / 改后批准。';
const ANCHORS = ['【结论】', '【改什么】', '【为什么】', '【证据】', '【技术附注】', '【待你操作】'];

test('#384 confirmModal body 容器恒 white-space:pre-line——多段文案按行分段不折叠', () => {
  const m = src('src/screens/modal.js');
  assert.match(m, /chat-modal-body"><div class="small" style="line-height:1\.6;white-space:pre-line">/,
    'confirmModal body 容器须 pre-line（esc 后换行仍是文本节点，由 CSS 还原为分行）');
});

test('#384 批准（= Apply）确认弹窗：五段摘要整块进弹窗+段间 \\n\\n+附注段明示可忽略', () => {
  const ap = src('src/screens/approvals.js');
  const i0 = ap.indexOf('const remarkRes = await remarkConfirmModal({');
  assert.ok(i0 > 0, '批准确认弹窗调用点在册');
  const body = ap.slice(i0, ap.indexOf('});', i0));
  assert.match(body, /lastSave/, '弹窗正文须携带五段人读摘要（lastSave）');
  assert.match(body, /line-height:1\.55">'/, '摘要块独立容器（pre-line 由 confirmModal 统一提供）');
  assert.match(body, /无改动说明/, '摘要缺席=诚实词形（不编造五段）');
  // 事实行（对象/rv/版本对齐）不再与五段摘要连排进同一句
  assert.match(body, /class="small faint"/, '单行事实收进事实行（faint 次级词形——R-UX-11 权重与信息价值同向）');
});

test('#384 draftLastSaveNoteOf 回执词形整块透传：\\n\\n 保留不折叠', async () => {
  const { draftLastSaveNoteOf } = await import('../src/screens/approvals.js');
  const note = draftLastSaveNoteOf({ summary: SIX, fieldManager: 'console:revise' });
  assert.match(note, /^摘要：【结论】/);
  assert.ok(note.includes('\n\n【待你操作】'), '末段词形须段间空行接续——整块透传');
  for (const a of ANCHORS) assert.ok(note.includes(a), '段词形完整：' + a);
  assert.ok(note.endsWith('（fieldManager=console:revise）'), 'metadata 收尾（来源词形）');
});

test('#384 六段词形无单 \\n 连排回归（生成面 #364 锚在册）', () => {
  const go = readFileSync(WEB + '../internal/lessongap/lessongap.go', 'utf8');
  assert.match(go, /Join\(segs, "\\n\\n"\)/, 'RenderProposalSummary 段集统一 \\n\\n Join 在册');
});

/* 规则面锚（R-UX-15 条款）不在此测——规则正文住 core_design 仓（core_system=gitlink，
 * worktree 快照不随本仓 commit 翻新），跨仓断言在 gitlink bump 前必红；
 * 规则落地锚=core_design agent/issue-384（#327 规则落 core_design 同例）。 */
