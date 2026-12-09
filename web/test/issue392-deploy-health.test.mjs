// issue392-deploy-health.test.mjs —— #392 deploy 视图健康探针读面接线回归：
// GET /v1/service/health 载荷归一（healthViewOf）三态：全绿=ok、缺实例/超窗=blocked、
// 读面缺席=unverified（不冒充常绿——deploy_status.js hydrateReads 消费同函数）。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { healthViewOf } from '../src/screens/deploy_status.js';

test('healthViewOf: 全部声明系统有实例且心跳新鲜 = ok', () => {
  const hv = healthViewOf({ ok: true, data: { systems: [
    { service: 'developer-system', declared: true, healthy: true, why: '实例心跳在新鲜窗口内', instances: [{ name: 'developer-system', fresh: true }] },
    { service: 'deploy-system', declared: true, healthy: true, instances: [{ name: 'deploy-system', fresh: true }] },
  ] } });
  assert.equal(hv.state, 'ok');
  assert.equal(hv.systems.length, 2);
  assert.match(hv.systems[0], /developer-system ✓/);
});

test('healthViewOf: 无实例/心跳超窗 = blocked 且因由随行', () => {
  const hv = healthViewOf({ ok: true, data: { systems: [
    { service: 'developer-system', healthy: true, instances: [{ fresh: true }] },
    { service: 'ghost-system', healthy: false, why: '还没有实例（声明在，现实面无 ServiceInstance——#392 接线前旧账）' },
  ] } });
  assert.equal(hv.state, 'blocked');
  assert.match(hv.why, /ghost-system/);
  assert.match(hv.why, /1\/2/);
});

test('healthViewOf: 读面缺席/读失败 = unverified（绝不判完成）', () => {
  for (const res of [null, { ok: false, status: 503 }, {}]) {
    const hv = healthViewOf(res);
    assert.equal(hv.state, 'unverified');
    assert.equal(hv.systems.length, 0);
  }
});
