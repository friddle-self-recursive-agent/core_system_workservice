// web_deploy_status.test.mjs —— deploy-system 读面纯函数机械锚（零 DOM）。
// 断言：①op 词形与页面声明逐字对齐；②无证据=unverified 不冒充健康；
// ③失败判据=blocked 并点名；④版本缺席=empty 不补版本号；⑤done 仅在全绿且版本可见时成立。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  DEPLOY_OPS, DEPLOY_PAGE, DEPLOY_VERDICT,
  normalizeHealthResult, normalizeVersionResult, buildDeployViewModel,
} from '../src/screens/web_deploy_status.js';

const okHealth = {
  ok: true,
  data: {
    ok: true,
    channel: 'local',
    checks: [
      { name: 'service-active', ok: true, observed: 'active' },
      { name: 'port-listen', ok: true, observed: '*:43547 LISTEN' },
    ],
  },
};
const okVersion = { ok: true, data: { ok: true, channel: 'local', version: 'dsh 1.2.3\n' } };

test('声明：两个 op 词形与页面声明逐字对齐（仅声明，不冒充已挂路由）', () => {
  assert.deepEqual([...DEPLOY_OPS], ['healthprobe', 'version']);
  assert.equal(DEPLOY_PAGE.id, 'deploy-status');
  assert.equal(DEPLOY_PAGE.section, 'platform');
  assert.deepEqual([...DEPLOY_PAGE.sourceOps], ['healthprobe', 'version']);
  assert.deepEqual([...DEPLOY_VERDICT], ['done', 'blocked', 'unverified']);
});

test('健康归一：全绿带逐条观测；空 checks / 读失败 = unverified 不是全绿', () => {
  const good = normalizeHealthResult(okHealth);
  assert.equal(good.state, 'ok');
  assert.equal(good.ok, true);
  assert.equal(good.channel, 'local');
  assert.equal(good.checks.length, 2);
  assert.deepEqual(good.failed, []);
  assert.equal(good.checks[0].observed, 'active');

  for (const bad of [
    { ok: false, status: 404 },
    { ok: true, data: { ok: true, checks: [] } },
    { ok: true, data: { ok: false, checks: [{ name: 'x', ok: true }] } },
    null,
  ]) {
    const got = normalizeHealthResult(bad);
    assert.equal(got.state === 'ok', false, '无证据绝不判全绿');
    assert.equal(got.checks.length === 0 || got.state === 'blocked', true);
  }
});

test('健康归一：失败判据=blocked 并点名，观测值保留可回查', () => {
  const res = normalizeHealthResult({
    ok: true,
    data: {
      ok: false,
      channel: 'local',
      checks: [
        { name: 'service-active', ok: false, observed: 'inactive', error: '观测不符' },
        { name: 'port-listen', ok: true, observed: '*:43547 LISTEN' },
      ],
    },
  });
  assert.equal(res.state, 'blocked');
  assert.equal(res.ok, false);
  assert.deepEqual(res.failed, ['service-active']);
  assert.equal(res.checks[0].observed, 'inactive');
});

test('版本归一：非空版本才可见；缺席/失败=empty，不补版本号', () => {
  const good = normalizeVersionResult(okVersion);
  assert.equal(good.state, 'ok');
  assert.equal(good.version, 'dsh 1.2.3');
  for (const bad of [
    { ok: true, data: { ok: true, version: '' } },
    { ok: true, data: {} },
    { ok: false, status: 500 },
    null,
  ]) {
    const got = normalizeVersionResult(bad);
    assert.equal(got.version, '');
    assert.equal(got.state === 'ok', false);
  }
});

test('视图裁决：done 仅在全绿∧版本可见；任一失败=blocked；无证据=unverified', () => {
  assert.equal(buildDeployViewModel(okHealth, okVersion).verdict, 'done');
  const blocked = buildDeployViewModel(
    { ok: true, data: { ok: false, checks: [{ name: 'bad', ok: false, observed: 'x' }] } },
    okVersion,
  );
  assert.equal(blocked.verdict, 'blocked');
  assert.deepEqual(blocked.health.failed, ['bad']);
  assert.equal(buildDeployViewModel(okHealth, { ok: false, status: 404 }).verdict, 'unverified');
  assert.equal(buildDeployViewModel({ ok: false, status: 404 }, okVersion).verdict, 'unverified');
  const vm = buildDeployViewModel(okHealth, okVersion);
  assert.equal(vm.channel, 'local');
});
