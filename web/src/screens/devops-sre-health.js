/* devops-sre-health.js —— SRE 工作台「体检模型」（纯函数，零 DOM）。
 *
 * 归属：devops 域（systems/devops，pages.devops-sre）。设计口径=个人运维视角：
 * 打开这一页只回答三件事——**这台机器有没有事 / 它跑的东西有没有事 / 我该动哪一下**。
 *
 * 数据面（全部现读，缺一项就显式缺席，不猜不补）：
 *   - /v1/host-metrics       本机 CPU/内存/磁盘/网络/负载/运行时长（builtin-deploy-metric）
 *   - /v1/version            cored 版本 + verifyGate 开关
 *   - /v1/workflows/runs/summary  在跑/挂起/失败计数
 *   - /v1/workflows/runs?source=store&limit=200  近期失败明细（按 workflow 归组）
 *   - /v1/events?level=error&limit=20            需要我看的告警（error/fatal）
 *   - /v1/metrics/query × 6  cored 自观测六指标（service-up/status/runtime/cpu/memory/abnormal）
 *
 * 判定（阈值集中在本文件 THRESHOLDS，页面不再各写一遍）：
 *   磁盘 ≥85 危 / ≥75 警；内存 ≥90 危 / ≥80 警；load1 > 核数×1.5 警；
 *   verifyGate 关=警（跑完≠被验证过）；有 error 级事件=警；近期有失败 run=警。
 * 任一"危"→ 结论 red；否则任一"警"→ amber；读数全缺→ unknown（不显示"一切正常"）。 */

import { recoveryGroups } from './devops-recovery.js';
export { workflowRunRoute } from './devops-recovery.js';

/** 阈值唯一真源（改口径只改这里；页面与测试同读）。 */
export const THRESHOLDS = Object.freeze({
  diskWarn: 75,
  diskBad: 85,
  memWarn: 80,
  memBad: 90,
  loadFactor: 1.5,
  suspendedWarn: 400,
  failsWarn: 1,
  errorEventsWarn: 1,
});

const num = (v) => (typeof v === 'number' && isFinite(v) ? v : null);
const fmtPct = (v) => (v == null ? '—' : (Math.round(v * 10) / 10) + '%');
const fmtGB = (b) => (b == null ? '—' : (Math.round((b / 1073741824) * 10) / 10) + ' GB');

/** 本机读数归一（读面失败/不可用=available:false + 原因，绝不填 0）。 */
export function hostFacts(res) {
  const d = (res && res.ok && res.data) || null;
  if (!d) {
    return {
      available: false,
      error: (res && (res.error || ('HTTP ' + (res.status || '?')))) || '读数缺席',
      statusUnsupported: !!(res && res.status === 501),
    };
  }
  return {
    available: true,
    cpuPercent: num(d.cpuPercent),
    cpuCount: num(d.cpuCount),
    memPercent: num(d.memPercent),
    memUsed: num(d.memUsed),
    memTotal: num(d.memTotal),
    diskPercent: num(d.diskPercent),
    diskUsed: num(d.diskUsedBytes),
    diskTotal: num(d.diskTotalBytes),
    netRate: num(d.netRxRate),
    load1: num(d.loadAvg1),
    uptimeSeconds: num(d.uptimeSecond),
    error: '',
  };
}

/** 运行面归组（summary 给计数，runs 窗口给"最近失败在哪些 workflow"）。 */
export function fleetFacts(summaryRes, runsRes, workflowsRes) {
  const sum = (summaryRes && summaryRes.ok && summaryRes.data) || null;
  const by = (sum && sum.byStatus) || {};
  const list = (runsRes && runsRes.ok && runsRes.data && (runsRes.data.runs || runsRes.data.items)) || [];
  const workflowRows = workflowsRes?.ok && workflowsRes.data?.workflows;
  const workflowIndex = new Map((Array.isArray(workflowRows) ? workflowRows : []).map((workflow) => [workflow.name, workflow]));
  const byWorkflow = (status) => {
    const grouped = new Map();
    for (const run of list) {
      const state = run?.status || run?.state;
      if (state !== status && !(status === 'failed' && state === 'error')) continue;
      const workflow = run.workflow || '(未命名)';
      const runs = grouped.get(workflow) || [];
      runs.push(run);
      grouped.set(workflow, runs);
    }
    return [...grouped]
      .map(([workflow, runs]) => ({
        workflow, count: runs.length, groups: recoveryGroups(runs, status), declaration: workflowIndex.get(workflow),
      }))
      .sort((a, b) => b.count - a.count || a.workflow.localeCompare(b.workflow));
  };
  return {
    available: !!(sum || list.length),
    running: num(by.running) || 0,
    suspended: num(by.suspended) || 0,
    failed: num(by.failed) || 0,
    total: num(sum && sum.total) || 0,
    window: list.length,
    recentFailed: byWorkflow('failed'),
    recentSuspended: byWorkflow('suspended'),
    error: !sum && !list.length ? ((summaryRes && (summaryRes.error || 'summary 缺席')) || 'summary 缺席') : '',
  };
}

/** 告警归一。 */
export function alertFacts(res) {
  const rows = (res && res.ok && res.data && (res.data.events || res.data.items)) || [];
  return {
    available: !!(res && res.ok),
    rows: rows.slice(0, 6).map((e) => ({
      ts: String((e && e.ts) || ''),
      level: String((e && e.level) || ''),
      type: String((e && e.type) || ''),
      involved: String((e && e.involved) || ''),
      run: e?.run,
      eventId: String(e?.eventId || ''),
    })),
    count: num(res && res.ok && res.data && res.data.count) || rows.length,
    error: res && res.ok ? '' : ((res && (res.error || ('HTTP ' + (res.status || '?')))) || '事件读面不可用'),
  };
}

/** 体检项（顺序即屏上顺序：先机器、再运行面、再治理开关）。 */
export function healthChecks(model) {
  const checks = [];
  const h = model.host;
  if (!h.available) {
    checks.push({
      key: 'host', level: 'unknown',
      label: h.statusUnsupported ? '本机读数不可用（非 Linux）' : '本机读数不可用',
      detail: h.error,
    });
  } else {
    if (h.diskPercent != null) {
      const lv = h.diskPercent >= THRESHOLDS.diskBad ? 'bad'
        : h.diskPercent >= THRESHOLDS.diskWarn ? 'warn' : 'ok';
      checks.push({
        key: 'disk', level: lv, label: '磁盘 ' + fmtPct(h.diskPercent),
        detail: fmtGB(h.diskUsed) + ' / ' + fmtGB(h.diskTotal) + '（日志/DB/镜像都在这里）',
      });
    }
    if (h.memPercent != null) {
      const lv = h.memPercent >= THRESHOLDS.memBad ? 'bad'
        : h.memPercent >= THRESHOLDS.memWarn ? 'warn' : 'ok';
      checks.push({
        key: 'mem', level: lv, label: '内存 ' + fmtPct(h.memPercent),
        detail: fmtGB(h.memUsed) + ' / ' + fmtGB(h.memTotal),
      });
    }
    if (h.load1 != null && h.cpuCount) {
      const lv = h.load1 > h.cpuCount * THRESHOLDS.loadFactor ? 'warn' : 'ok';
      checks.push({ key: 'load', level: lv, label: '负载 ' + h.load1, detail: h.cpuCount + ' 核' });
    }
  }
  const f = model.fleet;
  if (f.available) {
    if (f.recentFailed.length) {
      checks.push({
        key: 'runs-failed', level: 'warn',
        label: '近期失败 run ' + f.recentFailed.reduce((a, x) => a + x.count, 0) + ' 条',
        detail: f.recentFailed.map((x) => x.workflow + '×' + x.count).join('、'),
      });
    }
    if (f.suspended > THRESHOLDS.suspendedWarn) {
      checks.push({
        key: 'runs-suspended', level: 'warn',
        label: '挂起 run ' + f.suspended + ' 条',
        detail: '超过 ' + THRESHOLDS.suspendedWarn + ' 条——多为等审批或超时未收口',
      });
    }
  }
  const a = model.alerts;
  if (a.available && a.rows.length >= THRESHOLDS.errorEventsWarn) {
    checks.push({
      key: 'alerts', level: 'warn', label: 'error 级事件 ' + a.rows.length + ' 条',
      detail: a.rows.slice(0, 3).map((r) => r.type).join('、'),
    });
  }
  if (model.meta.verifyGateOn === false) {
    checks.push({
      key: 'verify-gate', level: 'warn', label: 'verify gate 关着',
      detail: '跑完≠被验证过：任何改动都能标完成',
    });
  }
  return checks;
}

/** 结论词形（屏头唯一结论；危 > 警 > 未知 > 正常）。 */
export function healthVerdict(checks) {
  const bad = checks.filter((c) => c.level === 'bad');
  const warn = checks.filter((c) => c.level === 'warn');
  const unknown = checks.filter((c) => c.level === 'unknown');
  /* 未知项也要进结论行（读数缺席本身就是要知道的事），但不改变等级：危>警>未知>正常。 */
  if (bad.length) return { level: 'bad', text: bad.length + ' 项危急', items: bad.concat(warn, unknown) };
  if (warn.length) return { level: 'warn', text: warn.length + ' 项需处置', items: warn.concat(unknown) };
  if (unknown.length && unknown.length === checks.length) {
    return { level: 'unknown', text: '读数缺席，无法判定', items: unknown };
  }
  return { level: 'ok', text: '一切正常', items: [] };
}

/** 自报六指标（cored 自观测探针）：值 + 单位 + 口径说明，不再把数字裸放。 */
export function selfFacts(queries) {
  const q = queries || {};
  const val = (id) => {
    const r = q[id];
    if (!r || r.state !== 'ok') return null;
    return num(r.value);
  };
  const uptime = val('service-runtime');
  const cpu = val('service-cpu');
  const mem = val('service-memory');
  const abnormal = val('service-abnormal');
  const up = val('service-up');
  const status = q['service-status'];
  return [
    { id: 'service-up', label: 'cored 在线', value: up == null ? '—' : '✓', detail: '自观测探针', level: up == null ? 'unknown' : 'ok' },
    {
      id: 'service-status', label: '服务相位',
      value: statusIsPhase(status) ? String(status.value) : '—',
      detail: statusIsPhase(status) ? 'k8s 相位格式' : '本机部署没有 k8s 相位上报',
      level: statusIsPhase(status) ? 'ok' : 'unknown',
    },
    { id: 'service-runtime', label: '已运行', value: uptime == null ? '—' : durationText(uptime), detail: '自 cored 启动起', level: uptime == null ? 'unknown' : 'ok' },
    { id: 'service-cpu', label: 'cored CPU', value: cpu == null ? '—' : fmtPct(cpu), detail: '进程自启动平均占用', level: cpu == null ? 'unknown' : 'ok' },
    { id: 'service-memory', label: 'cored 内存', value: mem == null ? '—' : (Math.round(mem * 10) / 10) + ' MiB', detail: '常驻集 RSS', level: mem == null ? 'unknown' : 'ok' },
    { id: 'service-abnormal', label: '异常计数', value: abnormal == null ? '—' : String(Math.round(abnormal)), detail: 'warn+ 事件条数', level: abnormal == null ? 'unknown' : 'ok' },
  ];
}

function statusIsPhase(q) {
  return !!(q && q.state === 'ok' && typeof q.value === 'string' && /^[A-Z][A-Za-z]+$/.test(q.value));
}

/** 秒 → 「N 天 H 小时 / H 小时 M 分」。 */
export function durationText(sec) {
  const s = num(sec);
  if (s == null) return '—';
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  if (d > 0) return d + ' 天 ' + h + ' 小时';
  const m = Math.floor((s % 3600) / 60);
  return h > 0 ? h + ' 小时 ' + m + ' 分' : m + ' 分';
}

/** 总模型（页面只渲染它，不再各自拼判定）。 */
export function buildHealthModel(input) {
  const src = input || {};
  const queries = src.queries || {};
  const host = hostFacts(src.host);
  const fleet = fleetFacts(src.summary, src.runs, src.workflows);
  const alerts = alertFacts(src.events);
  const runs = src.runs?.ok && (src.runs.data?.runs || src.runs.data?.items);
  const workflowByRun = new Map((Array.isArray(runs) ? runs : []).map((run) => [String(run.run ?? run.no), run.workflow]));
  for (const alert of alerts.rows) alert.workflow = workflowByRun.get(String(alert.run));
  const vres = src.version;
  const v = (vres && vres.ok && vres.data) || {};
  const meta = {
    commit: String(v.commit || v.shortCommit || ''),
    buildTime: String(v.buildTime || ''),
    verifyGateOn: v.verifyGate ? v.verifyGate.on !== false : null,
    versionError: vres && vres.ok ? '' : ((vres && (vres.error || ('HTTP ' + (vres.status || '?'))))) || '',
  };
  const model = { host, fleet, alerts, meta, self: selfFacts(queries) };
  model.checks = healthChecks(model);
  model.verdict = healthVerdict(model.checks);
  return model;
}
