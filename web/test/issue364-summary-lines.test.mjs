/* issue364-summary-lines.test.mjs —— #364 五段人读提案「无结构性换行」回归验收：
 * ① 审批详情草稿「改动说明」六段 \n\n 原样进 HTML 且容器 white-space:pre-line（不折叠成一坨）；
 * ② 提案「提案说明」同口径（审批卡/详情同一消费面）；
 * ③ 审批卡 diff 注脚（draft.summary 消费点）同样按换行保留渲染；
 * ④ 段词形完整——不因截断丢掉末尾【待你操作】。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { detailThreeBlocksHtml } from '../src/screens/approval-detail.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const WEB = fileURLToPath(new URL('../', import.meta.url));
const src = (p) => readFileSync(WEB + p, 'utf8');

const SIX = '【结论】提议批准\n\n【改什么】补条款\n\n【为什么】因修复 issue #331\n\n' +
  '【证据】build/vet 绿\n\n【技术附注】（可忽略）机器留痕\n\n【待你操作】批准 / 驳回 / 改后批准。';
const ANCHORS = ['【结论】', '【改什么】', '【为什么】', '【证据】', '【技术附注】', '【待你操作】'];

test('#364 审批详情草稿「改动说明」：段间 \\n\\n 保留 + pre-line 渲染，六段各自成行', () => {
  const h = detailThreeBlocksHtml({
    kind: 'draft', key: 'draft|Workflow|global|wf',
    draft: { kind: 'Workflow', scope: 'global', name: 'wf', summary: SIX },
  });
  assert.match(h, /white-space:pre-line/, '摘要容器须 pre-line 保留换行（否则 HTML 折叠成一行）');
  for (const a of ANCHORS) assert.ok(h.includes(a), '段词形完整不截断：' + a);
  assert.ok(h.includes('【结论】提议批准\n\n【改什么】'), '段间 \\n\\n 原样进 HTML，未被折叠为单空格');
});

test('#364 审批详情提案「提案说明」同口径：pre-line + 段间空行', () => {
  const h = detailThreeBlocksHtml({
    kind: 'proposal', key: 'proposal|global|p1',
    proposal: { name: 'p1', scope: 'global', summary: SIX },
  });
  assert.match(h, /white-space:pre-line/);
  assert.ok(h.includes('【结论】提议批准\n\n【改什么】'));
});

test('#364 审批卡 diff 注脚（draft.summary 消费点）按换行保留渲染', () => {
  const ap = src('src/screens/approvals.js');
  assert.match(ap, /saveNote \? '<div class="small faint"[^']*white-space:pre-line/,
    '复议/提案留痕注脚不得把 summary 的 \\n 折叠掉');
});

test('#364 摘要上屏面源码锚：审批详情两处说明都走 summaryLineOf（pre-line）', () => {
  const d = src('src/screens/approval-detail.js');
  assert.match(d, /function summaryLineOf\(/, '多行人读摘要统一助手在册');
  assert.match(d, /white-space:pre-line/, '助手内 pre-line 保留段界');
  assert.match(d, /改动说明'\), d\.summary/, '草稿说明走多行助手（非 esc/trunc 单行）');
  assert.match(d, /提案说明'\), p\.summary/, '提案说明走多行助手');
});
