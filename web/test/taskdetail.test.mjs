/* taskdetail.test.mjs —— issue #2 任务详情细粒度进度锚 + issue #9 tasks.js 人话文案：
 * 进度字段只从既有 Task.status.lastAction/lastError 解析，running 心跳时间戳刷新可见；
 * 详情 DOM 真出「日志尾行/错误码/最近执行心跳」，缺席不编造。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { progressOf, taskProgressRows, render } from '../src/screens/tasks.js';

// 心跳时间用相对「现读时刻」的动态戳（固定历史戳会随日期漂移，只剩同一个「1d 前」——测试自身失效）。
const HB_NOW = new Date(Date.now() - 5 * 60 * 1000).toISOString();
const HB_OLD = new Date(Date.now() - 65 * 60 * 1000).toISOString();
const ACTION = 'runner 心跳[' + HB_NOW + '] attempt=1/3 · 日志尾行：STEP 7 error code=700 · 错误码：700';

test('#2 progressOf：runner 心跳 three tags 解析（尾行/错误码/心跳时间），缺席诚实为空', () => {
  const p = progressOf({ status: { phase: 'running', lastAction: ACTION, lastError: '' } });
  assert.equal(p.heartbeatAt, HB_NOW);
  assert.equal(p.logTail, 'STEP 7 error code=700');
  assert.equal(p.errorCode, '700');

  const failed = progressOf({ status: { phase: 'failed', lastAction: 'headless 退出回收：failed · 日志尾行：boom · 错误码：502(code=0/empty)', lastError: '错误码：502(code=0/empty)；网关瞬态 502' } });
  assert.equal(failed.errorCode, '502(code=0/empty)');
  assert.equal(failed.logTail, 'boom');

  const plain = progressOf({ status: { phase: 'running', lastAction: '拉起中（spawn）', lastError: '' } });
  assert.deepEqual(plain, { heartbeatAt: '', logTail: '', errorCode: '' });
});

test('#2 taskProgressRows：running 无心跳的是「尚未收到执行心跳」而非编造时刻', () => {
  const rows = taskProgressRows({ status: { phase: 'running', lastAction: '拉起中（spawn）' } });
  assert.deepEqual(rows.map((r) => r[0]), ['最近执行心跳']);
  assert.match(rows[0][1], /尚未收到执行心跳/);

  const recentAction = (iso) => 'runner 心跳[' + iso + '] attempt=1/3 · 日志尾行：STEP 7 error code=700 · 错误码：700';
  const hbRows = taskProgressRows({ status: { phase: 'running', lastAction: recentAction(HB_NOW) } });
  assert.deepEqual(hbRows.map((r) => r[0]), ['日志尾行', '错误码', '最近执行心跳']);
  assert.match(hbRows[0][1], /STEP 7 error code=700/);
  assert.match(hbRows[1][1], /700/);
  // 相对当前时刻锚定两拍（固定旧日期会随时间流逝同判「Nd 前」——测试自身的时间炸弹）。
  const old = taskProgressRows({ status: { phase: 'running', lastAction: recentAction(HB_OLD) } })[2][1];
  assert.notEqual(hbRows[2][1], old, '心跳时间随执行推进刷新（相对时刻不同）');
});

test('#2 任务详情真出日志尾行/错误码/心跳（非纯函数假象——render 落 DOM）', () => {
  const t = {
    scope: 'self-recursive-core', name: 'detail-probe',
    spec: { title: '详情探针' },
    status: { phase: 'running', lastAction: ACTION, lastError: '' },
  };
  const el = {
    innerHTML: '', isConnected: true,
    querySelectorAll: () => [], querySelector: () => null,
  };
  render(el, {
    params: { id: 'self-recursive-core/detail-probe' },
    store: { tasks: () => [t], sessions: () => [] },
    api: {},
  });
  assert.match(el.innerHTML, /日志尾行/);
  assert.match(el.innerHTML, /STEP 7 error code=700/);
  assert.match(el.innerHTML, /错误码/);
  assert.match(el.innerHTML, /最近执行心跳/);
});

test('#9 tasks.js 两处取消注记改人话（归档器），不留「调度器归档面消费」', () => {
  const src = readFileSync(new URL('../src/screens/tasks.js', import.meta.url), 'utf8');
  assert.equal(src.includes('调度器归档面消费'), false);
  assert.ok((src.match(/归档器处理/g) || []).length >= 2);
});
