// deploy-metric.test.mjs —— builtin-deploy-metric 的前端实现面（模块自持）。
//
// 归属：本模块的读数/单位/成态由本文件验收；挂载方（devops-sre）只验「挂载位在资源区」。
// 依据：core_system/systems/builtin/deploy-metric（pages.host-metric mount=devops-sre
// zone=resource）+ R-ENG-12（功能拆解按模块归属）。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  hostMetricBlockHtml, hostMetricCellsHtml, hostMetricErrorHtml,
  HOST_METRIC_PATH, HOST_METRIC_REFRESH_MS,
} from '../src/screens/deploy-metric.js';

test('块骨架：未读数前显「现读…」，不填 0', () => {
  const html = hostMetricBlockHtml();
  assert.match(html, /data-host-metrics/, '挂载容器在册');
  assert.match(html, /本机资源现读…/);
  assert.doesNotMatch(html, />0%</, '不画假 0 冒充机器空闲');
});

test('读数四格带单位：CPU 一位小数 / 内存 used-total / 网速 / 时长不裸秒', () => {
  const cells = hostMetricCellsHtml({
    cpuPercent: 12.34, cpuCount: 8, loadAvg1: 1.51,
    memPercent: 17.06, memUsed: 2931474432, memTotal: 17179869184,
    netRxRate: 6666.23, netTxRate: 0, netRxBytes: 8101660323, netTxBytes: 41268998702,
    uptimeSecond: 623394.02,
    diskPath: '/', diskTotalBytes: 211106232320, diskUsedBytes: 128849018880, diskPercent: 61.04,
  });
  assert.match(cells, /12\.3%/, 'CPU 取整到一位小数');
  assert.match(cells, /8 核 · load 1\.51/);
  assert.match(cells, /17\.1%/);
  assert.match(cells, /2\.7 GB \/ 16 GB/, '内存 used/total 带单位');
  assert.match(cells, /↓ 6\.5 KB\/s/);
  assert.match(cells, /7 天 5 小时/, '运行时长可读，不是裸秒');
  assert.match(cells, /61%/, '磁盘占用在册（个人最常被撑爆的一项）');
  assert.match(cells, /120 GB \/ 196\.6 GB/, '磁盘 used/total 带单位');
  assert.doesNotMatch(cells, /GB · \//, '根分区不显示裸 /');
  assert.doesNotMatch(cells, /300\.046|277636/, '原始浮点不直接上屏');
});

test('读失败/不可用各自成态：501 说不可用，其余报 HTTP 码且转义', () => {
  assert.match(hostMetricErrorHtml({ status: 501 }), /本机指标不可用/);
  assert.match(hostMetricErrorHtml({ status: 501 }), /仅支持 Linux/);
  const bad = hostMetricErrorHtml({ status: 500, error: '<img src=x>' });
  assert.match(bad, /读取失败 HTTP 500/);
  assert.match(bad, /&lt;img src=x&gt;/);
  assert.doesNotMatch(bad, /<img/);
});

test('读面地址与刷新周期=声明口径（GET /v1/host-metrics，10 秒）', () => {
  assert.equal(HOST_METRIC_PATH, 'v1/host-metrics');
  assert.equal(HOST_METRIC_REFRESH_MS, 10000);
});
