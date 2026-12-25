/* issue477-approvals-ledger-tab.test.mjs —— #477 审批中心已决独立 tab + 分页 + 词过滤验收：
 * ① 词 tab 纯函数：ledgerWords 闭合集 / ledgerWordOf 归一（Proposal→提案、DesignDoc→设计文档、
 *    Workflow/run→run 批、其余→判定）/ ledgerWordFilterRows 过滤与闭合集外回落；
 * ② 已决独立 tab：tab 条含「已决记录」第三 tab + data-ap-panel=ledger 面板（待批面板零已决行混入）；
 * ③ 分页：已决面板保留 LEDGER_PAGE_SIZE=20 翻页器（已有 #180 分页逻辑随 tab 迁移）；
 * ④ 徽标同源：判定动作后 invalidatePendingCounts+refreshPendingInbox 强刷（apRerender 在册）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const WEB = fileURLToPath(new URL('../', import.meta.url));
const src = (p) => readFileSync(WEB + p, 'utf8');

test('#477 ledgerWords 闭合集 + ledgerWordOf 归一（纯函数）', async () => {
  const m = await import('../src/screens/approvals.js');
  assert.deepEqual(m.ledgerWords(), ['', '文档审批', '权限', '智能体提问', '工作流决策', '其他']);
  assert.equal(m.ledgerWordOf({ auth: true, workflow: 'global/wf1' }), '权限', '#515 授权行归「权限」词');
  assert.equal(m.ledgerWordOf({ obj: 'Proposal/global/a' }), '文档审批');
  assert.equal(m.ledgerWordOf({ obj: 'DesignDoc/core/x.md' }), '文档审批');
  assert.equal(m.ledgerWordOf({ obj: 'AgentAuthReq/global/q' }), '智能体提问', '智能体提问分型（2026-12-17 用户令）');
  assert.equal(m.ledgerWordOf({ obj: 'Role/global/r', reasonRef: 'inneragent-approval-run1' }), '权限');
  assert.equal(m.ledgerWordOf({ obj: 'Workflow/global/wf1' }), '工作流决策');
  assert.equal(m.ledgerWordOf({ obj: 'Connector/global/c', reasonRef: 'console:approve-resume:3' }), '工作流决策');
  assert.equal(m.ledgerWordOf({ obj: 'Task/global/t', fieldManager: 'judge:auto' }), '其他');
  assert.equal(m.ledgerWordOf(null), '其他', '缺席兜底闭合集（不发明新词）');
});

test('#477 ledgerWordFilterRows：词筛命中 + 闭合集外/空=全部', async () => {
  const m = await import('../src/screens/approvals.js');
  const rows = [
    { obj: 'Proposal/global/a' },
    { obj: 'Proposal/global/b' },
    { obj: 'DesignDoc/core/x.md' },
    { obj: 'Workflow/global/wf' },
    { obj: 'Task/global/t' },
  ];
  assert.equal(m.ledgerWordFilterRows(rows, '文档审批').length, 3);
  assert.equal(m.ledgerWordFilterRows(rows, '权限').length, 0);
  assert.equal(m.ledgerWordFilterRows(rows, '工作流决策').length, 1);
  assert.equal(m.ledgerWordFilterRows(rows, '其他').length, 1);
  assert.equal(m.ledgerWordFilterRows(rows, '').length, 5);
  assert.equal(m.ledgerWordFilterRows(rows, '不存在的词').length, 5, '闭合集外=全部（不发明第六词）');
});

test('#477 已决独立 tab：第三 tab + ledger 面板 + 待批面板零已决槽', () => {
  const ap = src('src/screens/approvals.js');
  assert.match(ap, /data-ap-tab="ledger"/, '已决 tab 按钮在册');
  assert.match(ap, /data-ap-panel="ledger"/, 'ledger 独立面板在册');
  assert.ok(!/approvalPanel \+[\s\S]{0,400}data-ap-ledger[\s\S]{0,200}ap-grid/.test(ap.slice(ap.indexOf('const approvalPanel'))), '待批面板不再内嵌已决槽');
  assert.match(ap, /ledgerTotal/, '已决 tab 徽标计数（hydrateLedger 全集回填）');
  assert.match(ap, /select\('word','全部类型'/, '已决记录可以按类型筛选');
});

test('#477 分页保持：已决面板 20/页 + 上一页/下一页', () => {
  const ap = src('src/screens/approvals.js');
  assert.match(ap, /export const LEDGER_PAGE_SIZE = 20/, '页大小 20（#180 既有逻辑随 tab 迁移）');
  assert.match(ap, /data-ap-page="prev"/, '上一页在册');
  assert.match(ap, /data-ap-page="next"/, '下一页在册');
});

test('#477 徽标同源强刷：apRerender 失效缓存现读 inbox', () => {
  const ap = src('src/screens/approvals.js');
  assert.match(ap, /import \{ invalidatePendingCounts, refreshPendingInbox \}/, 'pending-counts 单源函数在册');
  assert.match(ap, /invalidatePendingCounts\(\);[\s\S]*?void refreshPendingInbox.*\.then/, '判定动作后徽标强刷在册（apRerender）');
});

test('#508 both empty ledger hints use the shared centered state', async () => {
  const { ledgerEmptyHtml } = await import('../src/screens/approvals.js');
  assert.match(ledgerEmptyHtml(), /^<div class="empty">.*已决记录按时刻倒序.*暂无已决记录.*<\/div>$/);
});
