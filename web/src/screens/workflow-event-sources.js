/* Event production is observed through the registry and one run trace.
 * Never schedule jobs or invoke connectors while reading this page. */
import { esc, fmtAbs } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chip, chipGo } from '../render/chips.js';
import { wfEnabledOf } from './workflow-manage.js';

const collector = 'sybran-upstream-collect';
const scope = 'sybran-resources';
const drivers = new Map([
  ['connectops-elk', 'ELK'], ['connectops-kubernetes', 'Kubernetes'],
  ['connectops-grafana', 'Grafana'], ['connectops-clickhouse', 'ClickHouse'],
]);
const list = x => Array.isArray(x) ? x : [];
const positive = n => Number.isSafeInteger(n) && n > 0;
const count = n => Number.isSafeInteger(n) && n >= 0;
const txt = s => esc(tr(s));
const link = (name, run) => 'wf/' + encodeURIComponent(name) + '/r/' + run;
const sourceRoute = (run, name) => 'workflows?tab=sources&producer=' + encodeURIComponent(name) + '&sample=' + run;

function parse(raw) {
  try { return typeof raw === 'string' ? JSON.parse(raw) : raw; } catch { return null; }
}

// Old schedules predate spec.eventSource. Only the bound monitor has implicit
// publication semantics. A declared source must point to actual inspect nodes.
export function producerNodes(w) {
  const s = w?.spec;
  if (!s?.agent || !s.triggers?.timer?.interval) return [];
  const declaration = s.eventSource;
  if (declaration == null) {
    if (w.name !== collector || w.primaryScope !== scope) return [];
  } else if (declaration.mode !== 'scheduled-script' || declaration.type !== 'MetricThreshold') return [];
  return list(s.phases).filter(n => n?.unit === 'connectops' && n.op === 'inspect' &&
    drivers.has(n.connector) && n.name && (!declaration || list(declaration.nodes).includes(n.name)));
}

function results(trace) {
  const map = new Map();
  for (const a of list(trace?.artifacts ?? trace?.run?.nodeArtifacts)) {
    if (a?.kind !== 'NodeResult' || a.role !== 'result') continue;
    const r = parse(a.summary);
    if (r?.summary && typeof r.summary === 'object') map.set(a.node, r);
  }
  return map;
}

function eventIds(r) {
  return list(r?.events).filter(id => typeof id === 'string' && /^evt-MetricThreshold-[\w.-]+$/.test(id));
}

function eventLinks(ids) {
  return ids.map(id => chipGo('Event · ' + id.slice(-7), 'event/' + encodeURIComponent(id), 'acc', true, id)).join(' ');
}

function sampleLabel(key, s) {
  const parts = [];
  const gaps = [];
  if (s?.status !== 'ok') gaps.push(s?.status === 'missing-log-table' ? tr('未找到日志表') : s?.status || tr('无回执'));
  if (s?.partial || s?.truncated) gaps.push(tr('采样不完整'));
  if (s?.failedStreams) gaps.push(s.failedStreams + tr(' 个日志流读取失败'));
  if (s?.metrics === 'forbidden') gaps.push(tr('无指标读取权限'));
  if (s?.metrics === 'unavailable') gaps.push(tr('指标不可用'));
  if (key === 'kubernetes-bi' && s?.coverage && s.coverage !== '*') gaps.push(tr('仅覆盖 ') + s.coverage);
  for (const [field, label] of [['logs', '条日志'], ['errorMatches', '条错误匹配'], ['filtered', '条已过滤'],
    ['pods', '个 Pod'], ['metrics', '个指标样本'], ['lines', '行容器日志'], ['firing', '条活跃告警'], ['actionable', '条可处理']]) {
    if (count(s?.[field]) && !(key === 'kubernetes-test' && field === 'lines')) parts.push(s[field].toLocaleString() + ' ' + tr(label));
  }
  return {
    gap: !!gaps.length, readable: s?.status === 'ok',
    html: `<div class="evs-sample"><b>${esc(key.split('-').slice(1).join('-'))}</b>${esc(parts.join(' · '))}
      ${gaps.length ? chip(gaps.join(' · '), 'warn') : ''}</div>`,
  };
}

export function sourceRows(nodes, trace) {
  const byNode = results(trace);
  return nodes.map(node => {
    const r = byNode.get(node.name);
    const p = r?.production;
    const samples = Object.entries(r?.summary || {}).filter(([key]) =>
      key.startsWith(node.connector.slice('connectops-'.length) + '-')).map(([key, value]) => sampleLabel(key, value));
    const items = list(r?.items);
    const ids = eventIds(r);
    const ready = samples.some(s => s.readable);
    const valid = !p || (p.node === node.name && p.workflow === trace.run.workflow && p.eventType === 'MetricThreshold'
      && [p.candidates, p.suppressed, p.published].every(count) && p.candidates === p.published + p.suppressed);
    const measured = ready && valid;
    const suppressed = count(r?.suppressed) ? r.suppressed : 0;
    return {
      node, samples, items, ids: valid ? ids : [], production: valid ? p : null, measured,
      gap: !measured || samples.some(s => s.gap),
      candidates: measured ? (p?.candidates ?? Math.max(items.length, ids.length + suppressed)) : null,
      suppressed: measured ? (p?.suppressed ?? suppressed) : null,
      published: measured ? (p?.published ?? ids.length) : null,
      limited: !p && ids.length >= 25,
      reason: !valid ? tr('回执不匹配') : r ? tr('采集不可用') :
        ['converged', 'failed'].includes(trace?.run?.status) ? tr('无节点回执') : tr('等待回执'),
    };
  });
}

function rowHtml(row) {
  const { node, samples, ids, items, limited, measured } = row;
  const findings = items.filter(f => f?.service && f.rule).map(f =>
    `<li>${esc([f.environment, f.namespace, f.service].join('/'))} · ${esc(f.rule)} × ${esc(f.count)}</li>`).join('');
  const more = findings ? `<details><summary>${txt('查看命中样本')} (${items.length})</summary><ul>${findings}</ul></details>` : '';
  const evidence = samples.map(s => s.html).join('') || esc(row.reason);
  return `<tr><th scope="row">${esc(drivers.get(node.connector))}<small>${esc(node.name)}</small></th>
    <td>${evidence}${more}</td>
    <td>${measured ? row.candidates + (limited ? '+' : '') : '—'}</td>
    <td>${measured ? row.suppressed : '—'}</td>
    <td>${!measured ? esc(row.reason) : ids.length ? eventLinks(ids) +
      (limited || row.published > ids.length ? `<small>${txt('仅列出前 ')}${ids.length}${txt(' 条')}</small>` : '') :
      txt(row.published ? '无事件引用' : row.suppressed ? '已去重' : '未命中')}</td></tr>`;
}

function cadence(timer) {
  const raw = String(timer.interval);
  const m = /^(\d+)([smh])$/.exec(raw);
  return m ? tr('每 ') + m[1] + ' ' + tr(({ s: '秒', m: '分钟', h: '小时' })[m[2]]) : raw;
}

export function sourceTraceHtml(w, trace) {
  const run = trace?.run;
  if (!positive(run?.run) || run.workflow !== w.name || (run.workflowScope && run.workflowScope !== w.primaryScope)) {
    return `<p>${txt('采集运行与当前工作流不匹配。')}</p>`;
  }
  const rows = sourceRows(producerNodes(w), trace);
  const receipts = rows.filter(r => r.measured);
  const gaps = rows.filter(r => r.gap).length;
  const sum = key => receipts.length ? receipts.reduce((a, r) => a + r[key], 0) : '—';
  const suffix = rows.some(r => r.limited) ? '+' : '';
  const script = rows.find(r => r.production)?.production;
  const recovered = list(run.history).find(h => h.on === 'connectops-retry' && h.actor === 'system:restart');
  const timer = w.spec.triggers.timer;
  const interval = wfEnabledOf(w) && timer.enabled !== false ? cadence(timer) : tr('已停用');
  const actor = String(script?.agent || run.agent || w.spec.agent).split('/').pop();
  const step = (n, title, main, sub) => `<li><span>${n}</span><b>${txt(title)}</b><strong>${esc(main)}</strong><small>${esc(sub)}</small></li>`;
  return `<div class="evs-meta">${chipGo(tr('采集运行') + ' #' + run.run, link(w.name, run.run), 'acc')}
    ${run.startedAt ? esc(fmtAbs(run.startedAt)) : ''} ${gaps ? chip(gaps + tr(' 个节点覆盖不完整'), 'warn') : chip(tr('采集完整'), 'ok')}</div>
    ${recovered ? chip(tr('重启后重新采集') + ' · ' + recovered.to + ' · ' + fmtAbs(recovered.at), 'warn') : ''}
    <ol class="evs-pipeline">
      ${step(1, '定时触发', interval, run.type || tr('未记录触发方式'))}
      ${step(2, 'Agent 执行脚本', actor, script ? script.script + ' · ' + script.revision : tr('collect.py · 历史版本未记录'))}
      ${step(3, '分析与去重', sum('candidates') + suffix + tr(' 条候选'), sum('suppressed') + tr(' 条重复') + (script ? ' · ' + script.dedupSeconds / 60 + tr(' 分钟窗口') : ''))}
      ${step(4, '生成 Event', sum('published') + suffix + tr(' 条已发布'), 'MetricThreshold')}
    </ol>
    <div class="ovx-auto"><table class="evs-grid"><thead><tr>${['来源节点','采集与过滤','候选','重复','生成的事件'].map(s => '<th>' + txt(s) + '</th>').join('')}</tr></thead>
    <tbody>${rows.map(rowHtml).join('')}</tbody></table></div>
    <p class="evs-help">${gaps ? txt('仅统计可读取的来源。') : ''}${suffix ? txt('旧记录最多保留 25 条事件引用，+ 表示下限。') : ''}${txt('打开事件可查看触发的下游工作流。')}</p>`;
}

export function eventSourceHtml(ev) {
  if (ev?.type !== 'MetricThreshold' || ev.source !== 'connector' || ev.involved !== 'WorkService/global/sybran-monitor') return '';
  const note = parse(ev.note);
  if (!positive(note?.sampleRun) || !drivers.has(note.connector) || (note.sampleWorkflow && note.sampleWorkflow !== collector)) return '';
  const node = note.sampleNode || note.connector.slice('connectops-'.length);
  return `<div class="card ev-md"><div class="card-h"><span class="h-title">${txt('事件来源')}</span></div>
    <div class="card-b">${chipGo(tr('采集运行') + ' #' + note.sampleRun, link(collector, note.sampleRun), 'acc')}
    ${esc(node)} · ${esc(drivers.get(note.connector))} · ${chipGo(tr('查看事件生成过程'), sourceRoute(note.sampleRun, collector))}</div></div>`;
}

export function runProductionHtml(run, trace) {
  if (!positive(run?.run)) return '';
  const registered = run.workflow === collector && run.workflowScope === scope;
  const receipts = [...results(trace || { run }).values()].filter(r =>
    r.production?.workflow === run.workflow || (registered && eventIds(r).length));
  if (!registered && !receipts.length) return '';
  return `<div class="evs-meta">${chipGo(tr('查看事件生成过程'), sourceRoute(run.run, run.workflow), 'acc')}
    ${eventLinks([...new Set(receipts.flatMap(eventIds))])}</div>`;
}

// Registry, run list and trace are loaded separately. Drop stale results after
// navigation or when the operator picks another run mid-request.
export function eventSourcePanel(slot, ctx, state, syncUrl) {
  let generation = 0;
  let loaded = false;
  const view = async (refresh = false) => {
    if (!slot || ctx.signal?.aborted) return;
    slot.hidden = state.tab !== 'sources';
    if (slot.hidden) { generation++; loaded = false; return; }
    if (!refresh && loaded) return;
    const ticket = ++generation;
    const current = () => generation === ticket && !ctx.signal?.aborted && slot.isConnected;
    if (!state.producers) {
      slot.textContent = tr(state.registryError ? '工作流清单暂不可读，请刷新重试。' : '正在读取工作流定义…');
      return;
    }
    loaded = true;
    const candidates = state.producers.filter(w => producerNodes(w).length);
    const w = state.producer ? candidates.find(w => w.name === state.producer) : candidates[0];
    if (!w) {
      slot.textContent = tr(state.producer ? '未找到对应的事件生成工作流。' : '暂无定时生成事件的工作流。');
      return;
    }
    const title = w.title || w.spec.title || w.name;
    slot.innerHTML = `<section class="evs"><header class="evs-bar">
      <h2>${esc(title)}</h2>${chipGo(tr('工作流详情'), 'wf/' + encodeURIComponent(w.name))}
      ${candidates.length > 1 ? `<select class="inp" aria-label="${txt('来源工作流')}" data-evs-wf>${candidates.map(row =>
        `<option value="${esc(row.name)}"${row === w ? ' selected' : ''}>${esc(row.title || row.name)}</option>`).join('')}</select>` : ''}
      <select class="inp" data-evs-run aria-label="${txt('选择采集运行')}" disabled></select>
      <button type="button" class="btn btn-ghost sm" data-evs-refresh>${txt('刷新')}</button>
      </header><div data-evs-body aria-live="polite">${txt('正在读取采集运行…')}</div></section>`;
    const picker = slot.querySelector('[data-evs-run]');
    const body = slot.querySelector('[data-evs-body]');
    const choose = (producer, sample) => {
      state.producer = producer;
      state.sample = sample;
      syncUrl();
      void view(true);
    };
    slot.querySelector('[data-evs-refresh]').onclick = () => void view(true);
    slot.querySelector('[data-evs-wf]')?.addEventListener('change', e => choose(e.target.value, 0));
    picker.onchange = () => choose(w.name, Number(picker.value));
    try {
      const page = await ctx.api.workflowRunsPage({ workflow: w.name, limit: 10 });
      if (!current()) return;
      const rows = list(page?.data?.runs).filter(r => r.workflow === w.name && positive(r.run)).sort((a, b) => b.run - a.run);
      const pinned = positive(state.sample);
      if (!page?.ok && !pinned) throw new Error();
      if (pinned && !rows.some(r => r.run === state.sample)) rows.unshift({ run: state.sample });
      const selected = pinned ? state.sample : rows[0]?.run;
      if (!selected) { body.textContent = tr('还没有采集运行。'); return; }
      picker.innerHTML = `<option value="0">${txt('最新运行')}</option>` + rows.map(r =>
        `<option value="${r.run}"${pinned && r.run === selected ? ' selected' : ''}>#${r.run}${r.startedAt ? ' · ' + esc(fmtAbs(r.startedAt)) : ''}</option>`).join('');
      picker.disabled = false;
      const result = await ctx.api.workflowRunTrace(selected);
      if (!current()) return;
      if (!result?.ok || result.data?.run?.run !== selected) throw new Error();
      body.innerHTML = sourceTraceHtml(w, result.data);
    } catch {
      if (current()) body.textContent = tr('无法读取采集记录，请刷新重试。');
    }
  };
  return view;
}
