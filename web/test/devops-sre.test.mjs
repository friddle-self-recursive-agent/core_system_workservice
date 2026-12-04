// devops-sre.test.mjs —— 阶段 4：SRE 页面四区 HTML 断言（纯函数，零 DOM）。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  renderSreHtml, sreShellHtml, overviewZoneHtml, runtimeZoneHtml,
  abnormalZoneHtml, resourceZoneHtml, eventRowsHtml,
  hostMetricsCellsHtml, hostMetricsErrorHtml, sampleValueText, eventTimeText,
} from '../src/screens/devops-sre.js';
import { SRE_METRICS, buildSreViewModel } from '../src/screens/devops-sre-status.js';

function vmOf(overrides = {}) {
  const queries = {};
  SRE_METRICS.forEach((s) => {
    queries[s.id] = { state: 'ok', status: 200, value: s.id === 'service-status' ? 0 : 1 };
  });
  const base = buildSreViewModel({ ok: true, data: { metrics: [], total: 0 } }, {});
  base.queries = { ...queries, ...(overrides.queries || {}) };
  base.phase = overrides.phase != null ? overrides.phase : 'Running';
  base.phaseRaw = overrides.phaseRaw != null ? overrides.phaseRaw : 'Running';
  base.catalog = overrides.catalog || base.catalog;
  return base;
}

const miss = { state: 'empty', status: 404, value: null };
const err = { state: 'error', status: 500, value: null, error: 'boom' };

test('四区齐备且顺序固定：总览 / runtime / 异常告警 / 资源占用；标题只在壳层一次', () => {
  const html = renderSreHtml(vmOf());
  assert.deepEqual(
    [...html.matchAll(/data-sre-zone="([^"]+)"/g)].map((m) => m[1]),
    ['overview', 'runtime', 'abnormal', 'resource'],
  );
  assert.match(html, /运行状态总览/);
  assert.match(html, /异常告警/);
  assert.match(html, /资源占用/);
  assert.match(sreShellHtml(), /SRE 服务监控/, '标题由壳层渲染');
  assert.doesNotMatch(html, /SRE 服务监控|dh-title/, '屏内不再重复渲染标题');
  assert.doesNotMatch(html, /data-go="approvals"|eventPub|ApprovalGranted/, '前端不自造审批');
});

test('相位直取 k8s phase：显示原始值，不翻译成「正常」；四色只区分不改值', () => {
  for (const phase of ['Running', 'Pending', 'Failed', 'Unknown']) {
    const html = overviewZoneHtml(vmOf({ phase, phaseRaw: phase }));
    assert.match(html, new RegExp('class="chip [a-z]+ tiny">' + phase + '</span>'));
    assert.doesNotMatch(html, />正常</);
  }
});

test('无数据时诚实空态：chip 保留，解释性纪律文案不上屏', () => {
  const vm = vmOf();
  SRE_METRICS.forEach((s) => { vm.queries[s.id] = miss; });
  vm.phase = '';
  vm.phaseRaw = '';
  const html = renderSreHtml(vm);
  assert.match(html, /暂无运行相位/);
  assert.doesNotMatch(html, /没有数据不代表/);
  assert.equal((html.match(/暂无样本/g) || []).length, 6, '六指标逐项空态');
  assert.doesNotMatch(html, /没有异常样本不代表没有异常/);
  assert.doesNotMatch(html, />Running</, '空态不显示相位');
  assert.doesNotMatch(html, /数据面可见/, '实现说明不上屏');
});

test('数值样本不是相位：不转成运行态、不铺解释句', () => {
  const vm = vmOf({ phase: '', phaseRaw: '1' });
  vm.queries['service-status'] = { state: 'ok', status: 200, value: 1 };
  const html = overviewZoneHtml(vm);
  assert.match(html, /暂无运行相位/);
  assert.doesNotMatch(html, />Running</);
  assert.doesNotMatch(html, /上报值不是运行相位|没有数据不代表/);
});

test('读失败显式报错，失败不显示成正常/空；各区独立', () => {
  const vm = vmOf();
  vm.queries['service-cpu'] = err;
  vm.queries['service-abnormal'] = err;
  vm.catalog = { state: 'error', status: 503, byName: {} };
  const html = renderSreHtml(vm);
  assert.match(html, /读取失败 HTTP 500/, '资源区/异常区显式错误');
  assert.match(html, /指标清单暂不可读（HTTP 503）/);
  assert.doesNotMatch(html, /下面按声明项逐项显示/, '实现说明不上屏');
  assert.match(html, /chip ok tiny">Running</, '其他区不被单项失败拖垮');

  const shell = sreShellHtml();
  assert.match(shell, /data-sre-body/);
  assert.match(shell, /skel-row/, '注水前是骨架不是假数据');
});

test('错误字面注入转义；四区各自只渲染本区指标', () => {
  const vm = vmOf();
  vm.queries['service-cpu'] = { state: 'error', status: 500, error: '<img src=x onerror=alert(1)>' };
  const html = resourceZoneHtml(vm);
  assert.match(html, /&lt;img src=x onerror=alert\(1\)&gt;/);
  assert.doesNotMatch(html, /<img/);
  assert.doesNotMatch(overviewZoneHtml(vm), /phaseRaw|上报值/, '实现细节不上屏');
  assert.doesNotMatch(runtimeZoneHtml(vm), /CPU 占用/, 'runtime 区不串资源指标');
  assert.doesNotMatch(abnormalZoneHtml(vm), /已运行时长/, '异常区不串 runtime');
  assert.match(resourceZoneHtml(vm), /CPU 占用/);
  assert.match(resourceZoneHtml(vm), /内存占用/);
});

test('异常 reason 随样本显示且转义；零样本不显示 reason', () => {
  const vm = vmOf();
  vm.queries['service-abnormal'] = { state: 'ok', status: 200, value: 1, raw: { reason: 'phase-failed' } };
  assert.match(abnormalZoneHtml(vm), /chip warn tiny">phase-failed</);
  assert.doesNotMatch(abnormalZoneHtml(vm), /没有异常样本不代表没有异常/, '异常区不铺纪律说明');
  vm.queries['service-abnormal'] = { state: 'ok', status: 200, value: 1, raw: { reason: '<svg onload=1>' } };
  const injected = abnormalZoneHtml(vm);
  assert.match(injected, /&lt;svg onload=1&gt;/);
  assert.doesNotMatch(injected, /<svg/);
  vm.queries['service-abnormal'] = miss;
  assert.doesNotMatch(abnormalZoneHtml(vm), /phase-failed/);
});

test('异常区事件行：warn+ 真实行上页，时间/类型/等级/involved 转义；空/失败各自成态', () => {
  const vm = vmOf();
  vm.events = {
    state: 'ok', status: 200, total: 2,
    rows: [
      { ts: '2026-11-30T08:01:00Z', type: 'Escalate', level: 'error', involved: 'Workflow/global/w', eventId: 'e1' },
      { ts: '2026-11-30T08:02:00Z', type: 'MetricThreshold', level: 'warn', involved: '', eventId: 'e2' },
    ],
  };
  const html = abnormalZoneHtml(vm);
  assert.match(html, /2026-11-30T08:01:00Z/);
  assert.match(html, /chip warn tiny">error</);
  assert.match(html, /Escalate/);
  assert.match(html, /Workflow\/global\/w/);
  assert.match(html, /MetricThreshold/);
  assert.match(html, /样本缺席/, '诚实空态 chip 不被事件行抹掉');

  vm.events = { state: 'ok', status: 200, rows: [], total: 0 };
  assert.match(abnormalZoneHtml(vm), /没有可读的警告级事件行；空态不等于没有异常/);
  vm.events = { state: 'error', status: 503, error: 'boom', rows: [] };
  assert.match(abnormalZoneHtml(vm), /事件读取失败 HTTP 503/);
  assert.match(abnormalZoneHtml(vm), /boom/);

  vm.events = {
    state: 'ok', status: 200, rows: [
      { ts: 't', type: '<svg onload=1>', level: 'error', involved: '<img src=x>', eventId: 'e' },
    ],
  };
  const injected = abnormalZoneHtml(vm);
  assert.match(injected, /&lt;svg onload=1&gt;/);
  assert.match(injected, /&lt;img src=x&gt;/);
  assert.doesNotMatch(injected, /<svg|<img/);
});

/* ---------- 本机资源（builtin-deploy-metric）挂资源占用区 ---------- */

test('资源占用区含本机资源读面容器：未读数前不画 0', () => {
  const html = resourceZoneHtml(vmOf());
  assert.match(html, /data-host-metrics/, '资源区挂本机资源容器');
  assert.match(html, /本机资源现读…/, '未读数前是「现读…」不是 0');
  assert.doesNotMatch(html, />0%</, '不画假 0 冒充机器空闲');
});

test('本机资源读数四格带单位：CPU 一位小数 / 内存 used-total / 网速 / 时长不裸秒', () => {
  const cells = hostMetricsCellsHtml({
    cpuPercent: 12.34, cpuCount: 8, loadAvg1: 1.51,
    memPercent: 17.06, memUsed: 2931474432, memTotal: 17179869184,
    netRxRate: 6666.23, netTxRate: 0, netRxBytes: 8101660323, netTxBytes: 41268998702,
    uptimeSecond: 623394.02,
  });
  assert.match(cells, /12\.3%/, 'CPU 取整到一位小数');
  assert.match(cells, /8 核 · load 1\.51/);
  assert.match(cells, /17\.1%/);
  assert.match(cells, /2\.7 GB \/ 16 GB/, '内存 used/total 带单位');
  assert.match(cells, /↓ 6\.5 KB\/s/);
  assert.match(cells, /7 天 5 小时/, '运行时长可读，不是裸秒');
  assert.doesNotMatch(cells, /300\.046|277636/, '原始浮点不直接上屏');
});

test('本机资源读失败/不可用各自成态：501 说不可用，其余报 HTTP 码且转义', () => {
  assert.match(hostMetricsErrorHtml({ status: 501 }), /本机指标不可用/);
  assert.match(hostMetricsErrorHtml({ status: 501 }), /仅支持 Linux/);
  const bad = hostMetricsErrorHtml({ status: 500, error: '<img src=x>' });
  assert.match(bad, /读取失败 HTTP 500/);
  assert.match(bad, /&lt;img src=x&gt;/);
  assert.doesNotMatch(bad, /<img/);
});

test('#138 页面正文零实现纪律文案 + 屏头唯一', () => {
  const vm = vmOf();
  SRE_METRICS.forEach((s) => { vm.queries[s.id] = miss; });
  vm.phase = '';
  const rendered = sreShellHtml() + renderSreHtml(vm);
  [
    '页面挂载需人工审核', '没有数据不代表', '没有异常样本不代表', '缺项不补零',
    '数据面可见', '直接显示服务上报的运行相位', '拿不到状态，不能判断服务是否正常',
    '失败不显示成正常',
  ].forEach((w) => assert.ok(!rendered.includes(w), '纪律/功能说明不上屏：' + w));
  assert.equal((sreShellHtml().match(/dh-title/g) || []).length, 1, '壳层标题唯一');
  assert.equal((renderSreHtml(vm).match(/dh-title/g) || []).length, 0, '屏内无第二屏头');
});

/* ---------- 可读性：裸浮点/英文聚合词/UTC 纳秒不上屏（2026-12-04 截图实拍） ---------- */

test('样本值取整到 2 位小数（原始值只进 title）；整数不补小数', () => {
  assert.equal(sampleValueText(1231675.4344583594), '1231675.43');
  assert.equal(sampleValueText(1379.7434895833333), '1379.74');
  assert.equal(sampleValueText(1), '1');
  assert.equal(sampleValueText(null), '—');
  assert.equal(sampleValueText('abc'), 'abc', '不可解析=原样，不编造数字');
  const html = resourceZoneHtml(vmOf());
  assert.doesNotMatch(html, /1231675\.4344583594|1379\.7434895833333/, '裸浮点不上屏');
});

test('聚合词译成中文口径：last/avg 不再是内部术语', () => {
  const vm = vmOf();
  vm.queries['service-cpu'] = { state: 'ok', status: 200, value: 12.5 };
  vm.queries['service-runtime'] = { state: 'ok', status: 200, value: 60.047785081 };
  assert.match(resourceZoneHtml(vm), /均值/);
  assert.doesNotMatch(resourceZoneHtml(vm), />avg</);
  assert.match(runtimeZoneHtml(vm), /60\.05/, '运行时长取整 2 位');
  assert.doesNotMatch(runtimeZoneHtml(vm), />last</);
});

test('事件时刻本地化到 MM-DD HH:mm:ss，原始 ISO 保留在 title', () => {
  assert.match(eventTimeText('2026-11-30T08:01:00Z'), /^\d\d-\d\d \d\d:\d\d:\d\d$/);
  assert.equal(eventTimeText('不是时间'), '不是时间', '不可解析=原样');
  const vm = vmOf();
  vm.events = { state: 'ok', status: 200, rows: [{ ts: '2026-11-30T08:01:00Z', type: 'Escalate', level: 'error', involved: '', eventId: 'e' }] };
  const html = abnormalZoneHtml(vm);
  assert.match(html, /title="2026-11-30T08:01:00Z"/, '原始时刻可追溯');
  assert.doesNotMatch(html, />2026-11-30T08:01:00Z</, '屏上不是 UTC 原文');
});
