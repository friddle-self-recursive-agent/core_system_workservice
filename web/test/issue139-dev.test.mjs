/* issue139-dev.test.mjs —— #139 dev 工作台机械回归：
 * ① dev 工作台 NAV level + dev-overview 侧栏/路由接线（对齐 #116 形态）；
 * ② dev-status 读面纯函数（归一/诚实空态/零值是样本）；
 * ③ dev-overview 四区渲染（流水线/build 闸/产物版本/待审交付 + 空态纪律）；
 * ④ EN 译在场。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  DEV_SCOPE, DEV_ROUTE, PAGE_DECL, DEV_METRICS, DEV_METRIC_IDS,
  metricsQueryUrl, metricsListUrl, normalizeMetricsList, normalizeQueryResult,
  gateReadOf, activeRunsOf, devSessionsOf, pendingDeliveriesOf, versionOf,
  buildDevViewModel,
} from '../src/screens/dev-status.js';
import {
  renderDevHtml, devShellHtml, pipelineZoneHtml, buildZoneHtml,
  versionZoneHtml, deliverZoneHtml,
} from '../src/screens/dev-overview.js';

const root = new URL('../../', import.meta.url);
const read = (p) => readFileSync(new URL(p, root), 'utf8');

test('#139 dev 工作台 level 声明 + dev-overview 侧栏入口', () => {
  const main = read('web/src/main.js');
  assert.match(main, /level: 'dev', label: 'dev 工作台'/);
  assert.match(main, /home: 'dev-overview'/);
  assert.match(main, /\[DEV_ROUTE, 'dev 工作台', '⌨'\]/);
});

test('#139 dev-overview 路由接线（模块新交付，hash 路由可达）', () => {
  const main = read('web/src/main.js');
  assert.match(main, /import \* as devOverview from '\.\/screens\/dev-overview\.js'/);
  assert.match(main, /import \{ DEV_ROUTE \} from '\.\/screens\/dev-status\.js'/);
  assert.match(main, /\.route\(DEV_ROUTE, screenOf\(devOverview\.render\)\)/);
  const status = read('web/src/screens/dev-status.js');
  assert.match(status, /export const DEV_ROUTE = 'dev-overview'/);
  assert.match(status, /export const DEV_SCOPE = 'developer'/);
  assert.match(status, /defaultOn: true/);
});

test('#139 读面归一：404=empty 不补零；数值 0 是真实样本；失败=error', () => {
  assert.equal(normalizeQueryResult({ ok: false, status: 404 }).state, 'empty');
  const zero = normalizeQueryResult({ ok: true, data: { value: 0 } });
  assert.equal(zero.state, 'ok');
  assert.equal(zero.value, 0);
  assert.equal(normalizeQueryResult({ ok: true, data: {} }).state, 'empty');
  assert.equal(normalizeQueryResult({ ok: false, status: 500, error: 'boom' }).state, 'error');
  const list = normalizeMetricsList({ ok: true, data: { metrics: [{ name: 'build-gate.last', samples: 3 }], total: 1 } });
  assert.equal(list.byName['build-gate.last'], 3);
  assert.equal(normalizeMetricsList({ ok: false, status: 503 }).state, 'error');
});

test('#139 build 闸判读：last 期望 pass(1)；计数期望 0；读地址 scope=developer', () => {
  const okRead = gateReadOf(DEV_METRICS[0], { ok: true, data: { value: 1 } });
  assert.equal(okRead.verdict, 'ok');
  const offRead = gateReadOf(DEV_METRICS[0], { ok: true, data: { value: 0 } });
  assert.equal(offRead.verdict, 'warn');
  const failZero = gateReadOf(DEV_METRICS[1], { ok: true, data: { value: 0 } });
  assert.equal(failZero.verdict, 'ok');
  assert.equal(metricsQueryUrl(DEV_METRICS[0]), 'v1/metrics/query?scope=developer&metric=build-gate.last&agg=last');
  assert.equal(metricsListUrl(), 'v1/metrics?scope=developer');
  assert.deepEqual(DEV_METRIC_IDS, ['build-gate.last', 'build-gate.fail', 'push-receipt.last', 'delivery-verdict.last']);
});

test('#139 视图模型：run/会话/交付/版本各自成态，互不补值', () => {
  const vm = buildDevViewModel({
    listRes: { ok: true, data: { metrics: [], total: 0 } },
    queryResults: {},
    versionRes: { ok: true, data: { injected: false, note: '版本未注入' } },
    runs: { recent: [{ run: 1, status: 'running' }, { run: 2, status: 'converged' }] },
    sessions: [{ sessionId: 's-1', state: 'live' }, null],
    deliveries: { deliveries: [{ delivery: 'd1', status: 'accepted' }, { delivery: 'd2', status: 'sent' }] },
  });
  assert.equal(vm.runs.length, 1);
  assert.equal(vm.runs[0].run, 1);
  assert.equal(vm.sessions.length, 1);
  assert.equal(vm.deliveries.length, 1);
  assert.equal(vm.version.state, 'empty');
  assert.equal(vm.queries['build-gate.last'].state, 'empty');
  assert.equal(versionOf({ ok: true, data: { injected: true, version: 'v0.1.2', shortCommit: 'abc1234' } }).version, 'v0.1.2');
});

test('#139 四区齐备且顺序固定：流水线 / build 闸 / 产物版本 / 待审交付', () => {
  const vm = buildDevViewModel({
    listRes: { ok: true, data: { metrics: [], total: 0 } },
    queryResults: {},
    versionRes: null,
    runs: [], sessions: [], deliveries: null,
  });
  const html = renderDevHtml(vm);
  assert.deepEqual(
    [...html.matchAll(/data-dev-zone="([^"]+)"/g)].map((m) => m[1]),
    ['pipeline', 'build', 'version', 'deliver'],
  );
  assert.match(html, /dev 工作台/);
  assert.match(html, /开发流水线/);
  assert.match(html, /build 闸/);
  assert.match(html, /产物版本/);
  assert.match(html, /待审交付/);
});

test('#139 诚实空态：零计数不冒充健康、零实现纪律文案上屏（#138 口径）', () => {
  const vm = buildDevViewModel({
    listRes: { ok: true, data: { metrics: [], total: 0 } },
    queryResults: {},
    versionRes: null,
    runs: [], sessions: [], deliveries: null,
  });
  const html = renderDevHtml(vm);
  assert.match(html, /没有在途 run 或会话/);
  assert.match(html, /零计数不代表流水线健康/);
  assert.match(html, /版本未注入/);
  assert.match(html, /没有待审交付/);
  assert.match(html, /不代表交付闸无事发生/);
  assert.equal((html.match(/暂无样本/g) || []).length, 3, 'build 闸三指标逐项空态');
  assert.doesNotMatch(html, /data-go="approvals"|eventPub|ApprovalGranted/, '前端不自造审批');
  const errVm = buildDevViewModel({
    listRes: { ok: false, status: 503 },
    queryResults: Object.fromEntries(DEV_METRICS.map((m) => [m.id, { ok: false, status: 500, error: 'x' }])),
    versionRes: null, runs: [], sessions: [], deliveries: null,
  });
  assert.equal((renderDevHtml(errVm).match(/读取失败/g) || []).length, 3, '失败态逐项显示不成正常');
});

test('#139 区函数独立可用 + 骨架先行', () => {
  const vm = buildDevViewModel({
    listRes: { ok: true, data: { metrics: [], total: 0 } },
    queryResults: {}, versionRes: null,
    runs: [{ run: 7, status: 'suspended', workflow: 'gh-issue-trigger', involved: 'Repository/global/core_system_workservice#139' }],
    sessions: [{ sessionId: 'abc', state: 'suspected-stall' }],
    deliveries: { deliveries: [{ delivery: 'x', status: 'accepted', route: 'owner-workflow' }] },
  });
  assert.match(pipelineZoneHtml(vm), /data-dev-run="7"/);
  assert.match(pipelineZoneHtml(vm), /data-dev-session="abc"/);
  assert.match(deliverZoneHtml(vm), /data-dev-delivery="x"/);
  assert.match(buildZoneHtml(vm), /data-dev-zone="build"/);
  assert.match(versionZoneHtml(vm), /data-dev-zone="version"/);
  assert.match(devShellHtml(), /data-dev-body/);
  assert.match(devShellHtml(), /skel-row/);
});

test('#139 声明面与 D 仓 system.yaml 对账（domains/pages/metrics 机读在册）', () => {
  /* D 仓对账锚：同工作区兄弟仓缺席=skip（不把环境差异冒充声明漂移——dev_gate_lint 同款）。 */
  const yamlPath = '../../../../../core_design/systems/builtin/developer-system/system.yaml';
  let yaml;
  try {
    yaml = read(yamlPath);
  } catch (e) {
    yaml = null;
    console.log('#139 D 仓 system.yaml 不在本工作区，跳过对账锚（%s）', e.message);
  }
  if (yaml) {
    assert.match(yaml, /domains: \[dev\]/);
    assert.match(yaml, /\{id: dev-overview, kind: native, section: dev, title: dev 工作台, selfControlled: true, defaultOn: true\}/);
    for (const m of DEV_METRIC_IDS) assert.ok(yaml.includes(m), 'system.yaml 缺指标 ' + m);
    const contract = read('../../../../../core_design/systems/builtin/developer-system/docs/dev-page-contract.md');
    assert.match(contract, /dev-overview/);
    assert.match(contract, /scope=developer/);
  }
});

test('#139 新增词形有 EN 译（缺译回退语义不破坏）', () => {
  const en = JSON.parse(read('web/src/core/locales/en.json'));
  for (const k of ['dev 工作台', '开发流水线', 'build 闸', '产物版本', '待审交付', '达标', '未达标', '版本未注入']) {
    assert.ok(typeof en[k] === 'string' && en[k].length > 0, k + ' 应有 EN 译');
  }
});
