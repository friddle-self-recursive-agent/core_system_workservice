/* issue255-magpie-metric.test.mjs —— #255 LLM 指标页机械验收：
 * ①声明读面归一：docker 部署形态（PascalCase/camelCase）/安装计划；
 * ②metric-query 归一：字段与单位显式，空样本诚实 empty（不伪造 token）；
 * ③install 归一：403=write-disabled 词形可见、502=steps/rollback 保留；
 * ④页面入口：路由/侧栏/API 方法/纯函数 HTML 含建实例与一键安装按钮。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  METRIC_ROUTE, WINDOWS, GROUP_BYS, WRITE_DISABLED_REASON,
  metricQueryUrl, deploymentOf, installPlanOf, normalizeSystem, normalizeMetric, normalizeInstall,
} from '../src/screens/magpie-metric-status.js';
import {
  magpieMetricHtml, deploymentHtml, planHtml, metricHtml, installResultHtml,
} from '../src/screens/magpie-metric.js';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');

test('#255 ①声明读面：docker 形态 + 标准安装步骤 + 声明原文', () => {
  const res = {
    ok: true,
    data: {
      system: 'llm-metric-system', instanceName: 'magpie-metric-system-instance', scope: 'llm-metric',
      desc: 'name: llm-metric-system', instance: 'name: magpie-metric-system-instance',
      deployment: {
        Image: 'magpie:latest', ContainerName: 'magpie', ContainerPort: 3425, HostPort: 3425,
        Volumes: ['magpie-data:/data'], Env: ['MAGPIE_GATEWAY_KEY=secret:magpie-gateway-key'],
        HealthPath: '/health', MetricsPath: '/metrics',
        SecretRefs: ['secret:magpie-gateway-key', 'secret:magpie-web-key'],
      },
      installPlan: [
        { id: 'pull', title: '拉镜像', phase: 'Executing' },
        { id: 'up', title: '起容器', phase: 'Executing' },
        { id: 'health', title: '健康探查 /health', phase: 'Verifying' },
        { id: 'metric', title: '指标自检 metric-query（samples>0）', phase: 'Verifying' },
      ],
    },
  };
  const s = normalizeSystem(res);
  assert.equal(s.state, 'ok');
  assert.equal(s.view.system, 'llm-metric-system');
  assert.equal(s.view.deployment.image, 'magpie:latest');
  assert.equal(s.view.deployment.hostPort, 3425);
  assert.deepEqual(s.view.deployment.secretRefs, ['secret:magpie-gateway-key', 'secret:magpie-web-key']);
  assert.deepEqual(installPlanOf(s.view).map((p) => p.id), ['pull', 'up', 'health', 'metric']);
  const html = magpieMetricHtml(s);
  assert.match(html, /data-cc-magpie-metric="1"/);
  assert.match(html, /data-mm-create/);
  assert.match(html, /data-mm-install/);
  assert.match(html, /data-mm-query-btn/);
  assert.match(html, /magpie-metric-system-instance/);
  assert.match(html, /secret:magpie-gateway-key/);
  assert.equal(normalizeSystem({ ok: false, status: 503, error: '声明准入失败' }).state, 'error');
});

test('#255 ②metric-query：单位显式、空态诚实、窗口词表同源', () => {
  assert.deepEqual(WINDOWS, ['1h', '24h', '7d', '30d']);
  assert.deepEqual(GROUP_BYS, ['provider', 'model', 'status']);
  assert.equal(metricQueryUrl('24h', 'provider'), 'v1/connectops/magpie/metric-query?window=24h&groupBy=provider');
  const ok = normalizeMetric({ ok: true, data: {
    window: '1h', groupBy: 'model', samples: 1,
    totals: { requests: 1, promptTokens: 10, completionTokens: 5, totalTokens: 15, elapsedMs: 100, avgElapsedMs: 100 },
    groups: [{ key: 'm1', requests: 1, totalTokens: 15 }],
    units: { requests: 'count', totalTokens: 'tokens', elapsedMs: 'milliseconds' },
  } });
  assert.equal(ok.state, 'ok');
  assert.equal(ok.metric.totals.totalTokens, 15);
  assert.equal(ok.metric.units.totalTokens, 'tokens');
  assert.match(metricHtml(ok.metric, ok.state, ''), /data-mm-total-tokens/);
  assert.match(metricHtml(ok.metric, ok.state, ''), /data-mm-group="m1"/);

  const empty = normalizeMetric({ ok: true, data: { state: 'empty', samples: 0, totals: {}, groups: [], units: {} } });
  assert.equal(empty.state, 'empty');
  assert.equal(empty.metric.totals.totalTokens, 0);
  assert.match(metricHtml(empty.metric, empty.state, ''), /data-mm-metric="empty"/);
  assert.equal(normalizeMetric({ ok: false, status: 502, error: 'magpie 回 401' }).state, 'error');
});

test('#255 ③install：写面关=403 词形可见；失败保留步骤/回滚', () => {
  assert.match(WRITE_DISABLED_REASON, /writeEnabled=false/);
  const denied = normalizeInstall({ ok: false, status: 403, error: '写面未开启', data: { code: 'write-disabled' } });
  assert.equal(denied.state, 'write-disabled');
  assert.equal(denied.reason, '写面未开启');
  const denyHtml = installResultHtml(denied);
  assert.match(denyHtml, /data-mm-install="write-disabled"/);
  assert.match(denyHtml, /写面关闭/);

  const failed = normalizeInstall({ ok: false, status: 502, error: 'health 失败', data: { install: {
    ok: false, mode: 'docker', error: 'health 失败',
    steps: [
      { id: 'pull', title: '拉镜像', status: 'done', detail: 'ok' },
      { id: 'health', title: '健康探查', status: 'failed', detail: 'HTTP 502' },
    ],
    rollback: [{ id: 'rollback/container', title: '删除本次创建的容器', status: 'done', detail: 'removed' }],
    rolledBack: true,
  } } });
  assert.equal(failed.state, 'error');
  assert.equal(failed.steps.length, 2);
  assert.equal(failed.steps[1].status, 'failed');
  assert.equal(failed.rollback.length, 1);
  const failHtml = installResultHtml(failed);
  assert.match(failHtml, /data-mm-step-status="failed"/);
  assert.match(failHtml, /data-mm-rollback="rollback\/container"/);

  const ok = normalizeInstall({ ok: true, data: { ok: true, mode: 'docker', steps: [{ id: 'metric', title: '指标自检', status: 'done' }] } });
  assert.equal(ok.state, 'ok');
  assert.match(installResultHtml(ok), /data-mm-step="metric"/);
});

test('#255 ④页面入口：路由/侧栏/API/部署与安装 HTML', () => {
  assert.equal(METRIC_ROUTE, 'magpie-metric');
  const main = SRC('../src/main.js');
  assert.match(main, /\.route\('magpie-metric', screenOf\(magpieMetric\.render\)\)/);
  assert.match(main, /\['magpie-metric', 'LLM 指标'/);
  const api = SRC('../src/core/api.js');
  assert.match(api, /metricSystem: \(\) => request\('v1\/metric-system'\)/);
  assert.match(api, /magpieMetric:/);
  assert.match(api, /magpieInstall:/);
  assert.match(api, /data[^\n]*保留结构化回执|失败也保留结构化回执/);

  const d = deploymentOf({ deployment: { Image: 'magpie:latest', HostPort: 3425, ContainerPort: 3425 } });
  assert.equal(d.image, 'magpie:latest');
  assert.match(deploymentHtml({ deployment: d }), /data-mm-deployment="1"/);
  assert.match(planHtml([{ id: 'pull', title: '拉镜像', phase: 'Executing' }]), /data-mm-plan-step="pull"/);
  assert.match(planHtml([]), /安装步骤未声明/);
});
