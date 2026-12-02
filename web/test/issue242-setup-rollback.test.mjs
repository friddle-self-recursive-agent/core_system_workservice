/* issue242-setup-rollback.test.mjs —— #242 安装失败回滚/可重试的页面判据。
 * 验收锚：① 回滚摘要人话「已回滚 N 项（容器 X / 镜像 Y）」；② 失败页有「重试这一步」与
 * ask 策略的「确认回滚」入口；③ rolled-back 步骤如实透传（不显示成 done）；④ 重试/回滚走
 * 真 HTTP 面 /v1/setup/retry|rollback，不在前端编造状态。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

import { setupModelOf, installRowOf, rollbackSummaryOf } from '../src/screens/setup.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const src = readFileSync(path.join(path.dirname(fileURLToPath(import.meta.url)), '../src/screens/setup.js'), 'utf8');

test('回滚摘要按策略给出人话计数', () => {
  assert.equal(rollbackSummaryOf({ policy: 'auto', containers: 1, images: 1 }),
    '已回滚 2 项（容器 1 / 镜像 1）');
  assert.equal(rollbackSummaryOf({ policy: 'ask', pending: true, retainedContainers: 1, retainedImages: 2 }),
    '等待确认回滚（容器 1 / 镜像 2）');
  assert.equal(rollbackSummaryOf({ policy: 'never', skipped: true, retainedContainers: 2, retainedImages: 0 }),
    '按 rollbackPolicy=never 保留现场（容器 2 / 镜像 0）');
  assert.equal(rollbackSummaryOf(null), '');
});

test('state → 视图模型保留回滚策略/投影/running', () => {
  const m = setupModelOf({
    initialized: true, phase: 'Failed', running: false, rollbackPolicy: 'auto',
    rollback: { policy: 'auto', containers: 1, images: 1, errors: ['x'] },
  });
  assert.equal(m.rollbackPolicy, 'auto');
  assert.equal(m.rollback.containers, 1);
  assert.deepEqual(m.rollback.errors, ['x']);
  assert.equal(m.running, false);
});

test('rolled-back 步骤状态如实透传且失败页有重试/确认回滚入口', () => {
  assert.equal(installRowOf({ id: 'web/up', title: '起服务 web', status: 'rolled-back' }).status, 'rolled-back');
  assert.ok(src.includes('data-act="retry"'), '失败页缺「重试这一步」按钮');
  assert.ok(src.includes('重试这一步'));
  assert.ok(src.includes('data-act="rollback-now"'), 'ask 策略缺「确认回滚」入口');
  assert.ok(src.includes('/v1/setup/retry'), '重试必须走真 HTTP 面');
  assert.ok(src.includes('/v1/setup/rollback'), '确认回滚必须走真 HTTP 面');
  assert.ok(src.includes('data-rb="1"'), '页面缺 rollbackPolicy 显式选择');
  assert.ok(src.includes("rollbackPolicy: WIZ.rollbackPolicy || 'auto'"), '提交安装必须带所选回滚策略（缺省 auto）');
});
