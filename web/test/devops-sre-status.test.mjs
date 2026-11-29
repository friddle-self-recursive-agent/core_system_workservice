// devops-sre-status.test.mjs —— 阶段 5：服务状态声明与读面纯函数（零 DOM）。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  DEV_SCOPE, SRE_ROUTE, PAGE_DECL, K8S_PHASES, SRE_METRICS, SRE_METRIC_IDS,
  k8sPhaseOf, metricsListUrl, metricsQueryUrl, normalizeMetricsList,
  normalizeQueryResult, phaseOfQueryResult, rawPhaseOfQueryResult, buildSreViewModel,
} from '../src/screens/devops-sre-status.js';

test('页面声明与六指标：native/devops/selfControlled/defaultOn 逐字对齐，挂载闸只声明', () => {
  assert.equal(PAGE_DECL.id, 'devops-sre');
  assert.equal(PAGE_DECL.kind, 'native');
  assert.equal(PAGE_DECL.section, 'devops');
  assert.equal(PAGE_DECL.selfControlled, true);
  assert.equal(PAGE_DECL.defaultOn, true);
  assert.equal(PAGE_DECL.mountGate, 'page-mount/BIZ-WF-3');
  assert.equal(SRE_ROUTE, PAGE_DECL.id);
  assert.equal(DEV_SCOPE, 'devops');
  assert.deepEqual([...SRE_METRIC_IDS], [
    'service-up', 'service-status', 'service-runtime',
    'service-abnormal', 'service-cpu', 'service-memory',
  ]);
  assert.deepEqual([...new Set(SRE_METRICS.map((m) => m.zone))], ['overview', 'runtime', 'abnormal', 'resource']);
});

test('k8sPhaseOf：只直读四个原始 phase，其余一律空串（不建状态机、不冒充正常）', () => {
  assert.deepEqual([...K8S_PHASES], ['Running', 'Pending', 'Failed', 'Unknown']);
  for (const p of K8S_PHASES) assert.equal(k8sPhaseOf(p), p);
  assert.equal(k8sPhaseOf(' Running '), 'Running');
  for (const bad of ['healthy', 'running', '正常', 1, null, undefined, {}, '']) {
    assert.equal(k8sPhaseOf(bad), '', '非原始 phase 不转换：' + String(bad));
  }
});

test('读地址：清单/查询均带 scope=devops；查询带 metric+agg，window 缺省不编造', () => {
  assert.equal(metricsListUrl(), 'v1/metrics?scope=devops');
  const spec = SRE_METRICS.find((m) => m.id === 'service-cpu');
  assert.equal(metricsQueryUrl(spec), 'v1/metrics/query?scope=devops&metric=service-cpu&agg=avg');
  assert.equal(metricsQueryUrl('service-up'), 'v1/metrics/query?scope=devops&metric=service-up&agg=last');
  assert.match(metricsQueryUrl({ id: 'a b', agg: 'max', window: '30s' }), /metric=a\+b/);
  assert.match(metricsQueryUrl({ id: 'm', agg: 'sum', window: '30s' }), /window=30s/);
  assert.equal(metricsListUrl('other'), 'v1/metrics?scope=other');
});

test('清单归一：空清单=ok 零项（诚实空），读失败=error 不伪装成空', () => {
  const empty = normalizeMetricsList({ ok: true, data: { metrics: [], total: 0 } });
  assert.equal(empty.state, 'ok');
  assert.equal(empty.total, 0);
  assert.deepEqual(empty.items, []);
  assert.deepEqual(empty.byName, {});
  const hit = normalizeMetricsList({ ok: true, data: { metrics: [{ name: 'service-up', samples: 3 }], total: 1 } });
  assert.equal(hit.byName['service-up'], 3);
  const bad = normalizeMetricsList({ ok: false, status: 503, error: 'boom' });
  assert.equal(bad.state, 'error');
  assert.equal(bad.status, 503);
  assert.deepEqual(bad.byName, {});
});

test('查询归一：404=empty（不冒充零值），数值 0 是真样本，非数值/其他失败分立', () => {
  const miss = normalizeQueryResult({ ok: false, status: 404, error: '无投影结果' });
  assert.equal(miss.state, 'empty');
  assert.equal(miss.value, null);
  const zero = normalizeQueryResult({ ok: true, data: { metric: 'service-up', value: 0 } });
  assert.equal(zero.state, 'ok');
  assert.equal(zero.value, 0, '零是真实读数，不等于无数据');
  assert.equal(normalizeQueryResult({ ok: true, data: { metric: 'm' } }).state, 'empty');
  assert.equal(normalizeQueryResult({ ok: true, data: { value: 'abc' } }).state, 'empty');
  const err = normalizeQueryResult({ ok: false, status: 500, error: 'boom' });
  assert.equal(err.state, 'error');
  assert.equal(err.status, 500);
});

test('服务相位：只取原始 phase 字符串；数值样本不是相位，绝不转成 Running', () => {
  assert.equal(phaseOfQueryResult({ ok: true, data: { phase: 'Pending' } }), 'Pending');
  assert.equal(phaseOfQueryResult({ ok: true, data: { status: 'Failed' } }), 'Failed');
  assert.equal(phaseOfQueryResult({ ok: true, data: { value: 1 } }), '');
  assert.equal(phaseOfQueryResult({ ok: false, status: 404 }), '');
  assert.equal(rawPhaseOfQueryResult({ ok: true, data: { value: 1 } }), '1');
});

test('视图模型：六项各自成态，无数据时全空且无相位；清单失败不污染查询', () => {
  const queries = {};
  SRE_METRIC_IDS.forEach((id) => { queries[id] = { ok: false, status: 404 }; });
  const vm = buildSreViewModel({ ok: true, data: { metrics: [], total: 0 } }, queries);
  assert.equal(vm.phase, '');
  assert.equal(vm.phaseRaw, '');
  assert.equal(vm.catalog.state, 'ok');
  for (const id of SRE_METRIC_IDS) assert.equal(vm.queries[id].state, 'empty', id + ' 诚实空态');

  const withPhase = buildSreViewModel(
    { ok: false, status: 503 },
    { ...queries, 'service-status': { ok: true, data: { phase: 'Running' } } },
  );
  assert.equal(withPhase.phase, 'Running');
  assert.equal(withPhase.catalog.state, 'error');
  assert.equal(withPhase.queries['service-up'].state, 'empty', '清单失败不替查询补值');
});
