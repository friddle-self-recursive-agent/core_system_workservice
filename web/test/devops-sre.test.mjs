// devops-sre.test.mjs —— devops 工作台首页（SRE 服务监控）重设计验收（2026-12-04 个人维度）。
//
// 设计口径：一屏回答「机器有没有事 / 跑的东西有没有事 / 我该动哪一下」。
// 五块：体检条 → 这台机器（模块挂载）→ 运行面 → 需处置 → 服务自报。
// 反例锚（旧四区退役理由）：不再出现「服务在线 1 / 服务相位 1」两个常数并列、
// runtime 独立空卡、以及把全局审批流水当服务异常。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  renderSreHtml, sreShellHtml, verdictBarHtml, machineZoneHtml, fleetZoneHtml,
  alertsZoneHtml, selfZoneHtml, eventTime,
} from '../src/screens/devops-sre.js';
import { buildHealthModel, THRESHOLDS, durationText } from '../src/screens/devops-sre-health.js';

/* ---------- 夹具 ---------- */

const HOST_OK = {
  ok: true,
  data: {
    cpuPercent: 22.5, cpuCount: 8, loadAvg1: 4.04, loadAvg5: 3, loadAvg15: 2,
    memPercent: 15.5, memUsed: 2748779069, memTotal: 17179869184,
    diskPath: '/', diskPercent: 61.2, diskUsedBytes: 128849018880, diskTotalBytes: 211106232320,
    netRxRate: 20480, netTxRate: 0, netRxBytes: 8000000000, netTxBytes: 41000000000,
    uptimeSecond: 623394,
  },
};
const SUMMARY_OK = { ok: true, data: { total: 256, inflight: 12, byStatus: { running: 12, suspended: 103, failed: 153 } } };
const RUNS_OK = {
  ok: true,
  data: {
    runs: [
      { workflow: 'core-system-developer-loop', run: 1, status: 'failed' },
      { workflow: 'core-system-developer-loop', run: 2, status: 'failed' },
      { workflow: 'daily-page-audit', run: 3, status: 'failed' },
      { workflow: 'gh-issue-trigger', run: 4, status: 'converged' },
    ],
  },
};
const EVENTS_OK = {
  ok: true,
  data: {
    count: 2,
    events: [
      { ts: '2026-12-04T07:38:09.848641584Z', level: 'error', type: 'Escalate', involved: 'Workflow/global/req-x', run: 33868 },
      { ts: '2026-12-04T07:02:45.241196654Z', level: 'error', type: 'Escalate', involved: 'Workflow/global/loop' },
    ],
  },
};
const VERSION_OK = { ok: true, data: { commit: 'a09c0e3', buildTime: '2026-12-04T09:20:03Z', verifyGate: { on: true, target: '/x' } } };

function queriesOf(over = {}) {
  return {
    'service-up': { state: 'ok', status: 200, value: 1 },
    'service-status': { state: 'ok', status: 200, value: 1 },
    'service-runtime': { state: 'ok', status: 200, value: 2500 },
    'service-cpu': { state: 'ok', status: 200, value: 161.9 },
    'service-memory': { state: 'ok', status: 200, value: 1243.7 },
    'service-abnormal': { state: 'ok', status: 200, value: 66 },
    ...over,
  };
}

function modelOf(over = {}) {
  return buildHealthModel({
    queries: over.queries || queriesOf(),
    host: 'host' in over ? over.host : HOST_OK,
    summary: 'summary' in over ? over.summary : SUMMARY_OK,
    runs: 'runs' in over ? over.runs : RUNS_OK,
    events: 'events' in over ? over.events : EVENTS_OK,
    version: 'version' in over ? over.version : VERSION_OK,
  });
}

/* ---------- 结构与结论 ---------- */

test('五块齐备且顺序固定：体检条 → 这台机器 → 运行面 → 需处置 → 服务自报', () => {
  const html = renderSreHtml(modelOf());
  const order = [
    html.indexOf('data-sre-verdict'),
    html.indexOf('这台机器'),
    html.indexOf('工作流状态'),
    html.indexOf('需要处置'),
    html.indexOf('服务自报'),
  ];
  assert.ok(order.every((i) => i >= 0), '五块都在册');
  assert.deepEqual([...order].sort((a, b) => a - b), order, '顺序固定');
  assert.doesNotMatch(html, /SRE 服务监控/, '标题只由壳层渲染');
  assert.match(sreShellHtml(), /这台机器和它跑的服务/);
  assert.doesNotMatch(html, /data-go="approvals"|eventPub|ApprovalGranted/, '前端不自造审批');
  assert.doesNotMatch(html, /服务在线 1|服务相位 1/, '旧四区常数并列退役');
  assert.doesNotMatch(html, /已运行时长 0 最新值|avg|last/, '旧聚合词不展示');
});

test('体检结论：磁盘/内存/负载/失败/告警各自成项，危 > 警 > 正常', () => {
  const ok = modelOf({ host: { ok: true, data: { ...HOST_OK.data, diskPercent: 40, memPercent: 40 } }, runs: { ok: true, data: { runs: [] } }, events: { ok: true, data: { events: [] } } });
  assert.equal(ok.verdict.level, 'ok');
  assert.match(verdictBarHtml(ok), /一切正常/);

  const warn = modelOf(); // 有失败 run + 有 error 事件
  assert.equal(warn.verdict.level, 'warn');
  assert.match(verdictBarHtml(warn), /需处置/);

  const bad = modelOf({ host: { ok: true, data: { ...HOST_OK.data, diskPercent: THRESHOLDS.diskBad + 1 } } });
  assert.equal(bad.verdict.level, 'bad');
  assert.match(verdictBarHtml(bad), /危急/);
  assert.ok(bad.checks.some((c) => c.key === 'disk' && c.level === 'bad'));
});

test('读数全缺=unknown（不显示一切正常）；非 Linux 显式不可用', () => {
  /* 全缺=unknown：连运行面/事件都读不到时，页面不许说「一切正常」。 */
  const unknown = modelOf({
    host: { ok: false, status: 501, error: 'unsupported' },
    summary: { ok: false, error: 'x' }, runs: { ok: false, error: 'x' }, events: { ok: false, error: 'x' },
  });
  assert.equal(unknown.verdict.level, 'unknown');
  assert.match(verdictBarHtml(unknown), /无法判定/);
  assert.match(String(unknown.checks.find((c) => c.key === 'host').detail), /unsupported/);

  /* 本机读数缺但运行面有事：结论仍是「需处置」，同时把「读数不可用」列进同一行。 */
  const mixed = modelOf({ host: { ok: false, status: 501, error: 'unsupported' } });
  assert.equal(mixed.verdict.level, 'warn');
  assert.ok(mixed.verdict.items.some((c) => c.key === 'host'), '未知项不被吞掉');
  assert.ok(mixed.checks.some((c) => c.key === 'host' && c.level === 'unknown'));
});

test('版本元数据中的旧本地审计开关不参与服务健康判定', () => {
  const baseline = modelOf({ version: { ok: true, data: { commit: 'x' } } });
  for (const on of [true, false]) {
    const m = modelOf({ version: { ok: true, data: { commit: 'x', verifyGate: { on } } } });
    assert.deepEqual(m.checks, baseline.checks);
    assert.equal(verdictBarHtml(m), verdictBarHtml(baseline));
  }
});

/* ---------- 各块 ---------- */

test('这台机器=模块挂载位（本页不自己画读数）', () => {
  const html = machineZoneHtml();
  assert.match(html, /data-host-metrics/, '挂载 builtin-deploy-metric 的块');
  assert.match(html, /本机资源现读…/, '未读数前是现读…');
  assert.doesNotMatch(html, /cpuPercent|memPercent/, '本页不持有读数口径');
});

test('运行面：三计数 + 近期失败按 workflow 归组（窗口内空态诚实）', () => {
  const html = fleetZoneHtml(modelOf());
  assert.match(html, /在跑/);
  assert.match(html, />12</);
  assert.match(html, />103</);
  assert.match(html, />153</);
  assert.match(html, /core-system-developer-loop/);
  assert.match(html, /×2/, '同 workflow 归组成一条');
  assert.match(html, /daily-page-audit/);

  const empty = fleetZoneHtml(modelOf({ summary: { ok: true, data: {} }, runs: { ok: true, data: { runs: [] } } }));
  assert.match(empty, /窗口内没有失败运行记录（空 ≠ 从来没有失败）/);

  const down = fleetZoneHtml(modelOf({ summary: { ok: false, error: 'boom' }, runs: { ok: false, error: 'boom' } }));
  assert.match(down, /工作流状态读取失败/);
});

test('需处置区只放 error 级事件：本地时刻 + 原始 ISO 可追溯；空态不自称"没有异常"', () => {
  const html = alertsZoneHtml(modelOf());
  assert.match(html, /title="2026-12-04T07:38:09.848641584Z"/);
  assert.match(html, /Escalate/);
  assert.ok(html.includes('href="#/wf/req-x/r/33868"'));
  assert.ok(html.includes('href="#/wf/loop"'));
  assert.doesNotMatch(html, />2026-12-04T07:38:09/, '屏上不是 UTC 原文');

  const empty = alertsZoneHtml(modelOf({ events: { ok: true, data: { events: [] } } }));
  assert.match(empty, /最近没有 error\/fatal 级事件/);
  assert.match(empty, /warn 级与审批流水不在此列/);

  const broken = alertsZoneHtml(modelOf({ events: { ok: false, status: 503, error: 'boom' } }));
  assert.match(broken, /暂时无法读取事件/);
});

test('服务自报：六指标带单位与口径说明；相位非 phase 形态=未上报', () => {
  const html = selfZoneHtml(modelOf());
  assert.match(html, /cored 在线/);
  assert.match(html, /41 分/, '运行时长可读（2500s）');
  assert.match(html, /161\.9%/, 'CPU 带百分号');
  assert.match(html, /1243\.7 MiB/, '内存带单位');
  assert.match(html, /没有 k8s 相位上报/, 'value=1 不是 k8s phase 形态：显式说没上报，');
  assert.match(html, /30 秒一拍/);
  assert.match(html, /空不是正常，是没接/, '第三方服务缺生产者要明说');

  const noSamples = selfZoneHtml(modelOf({ queries: { 'service-cpu': { state: 'empty', status: 404, value: null } } }));
  assert.match(noSamples, /未上报/);
});

test('转义：事件字段与失败 workflow 名里的标签不展示', () => {
  const m = modelOf({
    events: { ok: true, data: { events: [{ ts: 't', level: 'error', type: '<svg onload=1>', involved: '<img src=x>' }] } },
    runs: { ok: true, data: { runs: [{ workflow: '<b>x</b>', status: 'failed' }] } },
  });
  const html = renderSreHtml(m);
  assert.match(html, /&lt;svg onload=1&gt;/);
  assert.match(html, /&lt;img src=x&gt;/);
  assert.match(html, /&lt;b&gt;x&lt;\/b&gt;/);
  assert.doesNotMatch(html, /<svg|<img|<b>x<\/b>/);
});

test('durationText：天/小时/分三档，无读数=—', () => {
  assert.equal(durationText(90061), '1 天 1 小时');
  assert.equal(durationText(7200), '2 小时 0 分');
  assert.equal(durationText(90), '1 分');
  assert.equal(durationText(null), '—');
  assert.equal(eventTime('不是时间'), '不是时间');
});
