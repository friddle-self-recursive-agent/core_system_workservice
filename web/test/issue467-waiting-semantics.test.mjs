/* issue467-waiting-semantics.test.mjs —— #467「等人」口径合并验收：
 * 等人=等我这方动作——审批等待恰是等人的主体。任务中心「等人（任务+审批）」组计数=
 * 任务等人 + inbox approvals.pending（单源 pendingCountOf，与侧栏徽标/审批中心同源）；
 * 组内附「审批等待 N 件——去审批中心处理」行；两处不再「等人 0 / 待处理 10」劈叉。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { setLocale } from '../src/core/i18n.js';
import { pendingCountOf } from '../src/core/pending-counts.js';

setLocale('zh');
const WEB = fileURLToPath(new URL('../', import.meta.url));
const src = (p) => readFileSync(WEB + p, 'utf8');

test('#467 pendingCountOf 单源：approvals.pending 优先，classes 回退，缺席=0', () => {
  assert.equal(pendingCountOf({ approvals: { pending: 10 } }), 10);
  assert.equal(pendingCountOf({ classes: { ApprovalNeeded: 7 } }), 7);
  assert.equal(pendingCountOf(null), 0);
  assert.equal(pendingCountOf({ approvals: { pending: -3 } }), 0);
});

test('#467 任务中心等人组并入审批等待（源码锚）', () => {
  const m = src('src/screens/tasks.js');
  assert.match(m, /import \{ pendingCountOf \} from '\.\.\/core\/pending-counts\.js'/, '单源函数在册');
  assert.match(m, /const apPending = pendingCountOf\(inboxAll\)/, '等人组计数取审批等待单源');
  assert.match(m, /等人（任务\+审批）/, '组名显式口径（人话）');
  assert.match(m, /rows\.length \+ apPending/, '合并计数=任务等人+审批等待');
  assert.ok(m.includes("审批等待 ') + apPending"), '组内审批等待行在册');
  assert.ok(m.includes("'approvals'"), '行深链=审批中心');
});
