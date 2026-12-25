import { filterBar, filterSearch, filterSelect } from '../render/list-filters.js';
/* 会话归档的纯函数，按运行和节点筛选。 */
import { esc, relAge } from '../core/format.js';
import { docRoute } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { isRawSessionLogObject, parseSessionLog, sessionLogStatusChipHtml } from './session-log-view.js';

/** 从 store 对象列表 + runs.rawSessions 索引 + docCache 组装 raw SessionLog 清单行（纯函数）。 */
export function rawSessionListModel(objs, runs, cachedOf) {
  const byDocName = new Map();
  for (const r of (Array.isArray(runs) ? runs : [])) {
    const runNum = Number(r && r.run) || 0;
    const wf = String((r && r.workflow) || '').trim();
    const list = Array.isArray(r && r.rawSessions) ? r.rawSessions : [];
    for (const rs of list) {
      const name = String((rs && rs.docName) || '').trim();
      if (!name) continue;
      byDocName.set(name, {
        run: runNum,
        workflow: wf,
        node: String((rs && rs.node) || '').trim(),
        phase: String((rs && rs.phase) || '').trim(),
        sessionId: String((rs && rs.sessionId) || '').trim(),
        capturedAt: String((rs && rs.capturedAt) || '').trim(),
        bytes: Number(rs && rs.bytes) || 0,
      });
    }
  }

  const rows = [];
  const seen = new Set();
  const list = (Array.isArray(objs) ? objs : []).filter(isRawSessionLogObject);
  for (const o of list) {
    const name = String(o.name || '').trim();
    const scope = String(o.scope || 'global').trim() || 'global';
    if (!name || seen.has(scope + '|' + name)) continue;
    seen.add(scope + '|' + name);

    const cached = typeof cachedOf === 'function' ? cachedOf(o) : null;
    const parsed = cached && cached.content ? parseSessionLog(cached.content, o) : null;
    const fromRun = byDocName.get(name) || {};

    const run = (parsed && parsed.run) || fromRun.run || 0;
    const workflow = (parsed && parsed.workflow) || fromRun.workflow || '';
    const node = (parsed && parsed.node) || fromRun.node || '';
    const phase = (parsed && parsed.phase) || fromRun.phase || '';
    const status = (parsed && parsed.status) || 'ended';
    const sessionId = (parsed && parsed.sessionId) || fromRun.sessionId || '';
    const capturedAt = (parsed && parsed.capturedAt) || fromRun.capturedAt || '';
    const issue = parsed && parsed.refs && parsed.refs.issue
      ? ((parsed.refs.issue.repo ? parsed.refs.issue.repo + '#' : '#') + String(parsed.refs.issue.number || parsed.refs.issue.key || ''))
      : '';

    rows.push({
      kind: 'SessionLog',
      scope,
      name,
      rv: Number(o.rv) || 0,
      run,
      workflow,
      node,
      phase,
      status,
      sessionId,
      capturedAt,
      bytes: fromRun.bytes || 0,
      issue,
      route: docRoute('SessionLog', scope, name),
    });
  }

  // 若 runs.rawSessions 中存在尚未进对象快照的记录也补齐，避免失明。
  for (const [name, info] of byDocName.entries()) {
    if (seen.has('global|' + name)) continue;
    seen.add('global|' + name);
    rows.push({
      kind: 'SessionLog',
      scope: 'global',
      name,
      rv: 0,
      run: info.run,
      workflow: info.workflow,
      node: info.node,
      phase: info.phase,
      status: 'ended',
      sessionId: info.sessionId,
      capturedAt: info.capturedAt,
      bytes: info.bytes || 0,
      issue: '',
      route: docRoute('SessionLog', 'global', name),
    });
  }

  return rows.sort((a, b) => (b.run - a.run) || (a.capturedAt < b.capturedAt ? 1 : a.capturedAt > b.capturedAt ? -1 : a.name.localeCompare(b.name)));
}

/** 按 run 号 / 节点名 / 关键词过滤 raw SessionLog 清单（纯函数，#333 验收③）。 */
export function filterRawSessionRows(rows, filter) {
  const f = filter || {};
  const runQ = String(f.run == null ? '' : f.run).trim().replace(/^#/, '');
  const nodeQ = String(f.node == null ? '' : f.node).trim().toLowerCase();
  const q = String(f.q == null ? '' : f.q).trim().toLowerCase();
  return (Array.isArray(rows) ? rows : []).filter((r) => {
    if (runQ) {
      const rn = r.run > 0 ? String(r.run) : '';
      if (!rn || !rn.includes(runQ)) return false;
    }
    if (nodeQ) {
      const nd = String(r.node || '').toLowerCase();
      if (!nd || !nd.includes(nodeQ)) return false;
    }
    if (q) {
      const hay = [r.name, r.workflow, r.node, r.phase, r.issue, r.run > 0 ? String(r.run) : ''].join(' ').toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });
}

/** 渲染「会话」页内的 raw SessionLog 列表与 run/节点过滤栏（纯函数，#333 ⑤）。 */
export function rawSessionListHtml(rows, filter, allNodes, page) {
  const f = filter || {};
  const list = Array.isArray(rows) ? rows : [];
  const nodes = Array.isArray(allNodes) ? allNodes : Array.from(new Set(list.map((r) => r.node).filter(Boolean))).sort();
  const body = page?.message
    ? '<div class="small faint" role="status">' + esc(page.message) + '</div>'
    : list.length
    ? list.slice(0, 120).map((r) =>
      '<div class="chat-li sesslog-li" data-raw-sess-item="' + esc(r.name) + '" data-go="' + esc(r.route) + '" role="link" tabindex="0">' +
      '<span class="chat-li-main">' +
      '<span class="chat-li-title">' + esc(r.node || r.name) +
      (r.run > 0 ? ' <span class="chip acc tiny mono">run #' + r.run + '</span>' : '') +
      (r.phase ? ' <span class="chip mute tiny">' + esc(r.phase) + '</span>' : '') +
      (r.issue ? ' <span class="chip mute tiny mono">' + esc(r.issue) + '</span>' : '') +
      '</span>' +
      '<span class="chat-li-sum mono">' + esc((r.workflow ? r.workflow + ' · ' : '') + r.name) + '</span>' +
      '</span>' +
      '<span class="chat-li-side">' + sessionLogStatusChipHtml(r.status) +
      (r.capturedAt ? '<span class="chat-li-time">' + esc(relAge(r.capturedAt) || '') + '</span>' : '') +
      '</span></div>'
    ).join('')
    : '<div class="small faint py-3 px-1"  data-raw-sess-empty>' +
      esc((f.run || f.node || f.q) ? tr('当前 run / 节点过滤条件下无执行会话记录。') : tr('暂无执行会话记录（SessionLog）。')) + '</div>';

  return '<section class="sesslog-list-sec" data-raw-sess-section>' +
    '<div class="sesslog-list-head">' +
    '<h2 class="sesslog-list-h">' + esc(tr('执行会话记录（SessionLog）')) + '</h2>' +
    '<span class="chip mute tiny">' + (Number.isFinite(page?.count) ? page.count : list.length) + '</span>' +
    '</div>' +
    filterBar({ attrs: 'data-raw-sess-filters', submit: page ? tr('搜索') : '' },
      filterSearch({ label: tr('按 run 号过滤'), attrs: 'data-raw-sess-filter-run', name: 'run', value: f.run }),
      page ? filterSearch({ label: tr('按节点过滤'), attrs: 'data-raw-sess-filter-node', name: 'node', value: f.node })
        : filterSelect({ label: tr('按节点过滤'), attrs: 'data-raw-sess-filter-node', value: f.node, options: nodes, all: tr('全部节点') }),
      filterSearch({ label: tr('关键词过滤'), attrs: 'data-raw-sess-filter-q', value: f.q,
        placeholder: tr(page ? '名称或节点关键词' : '关键词（工作流/名称/issue）') })) +
    '<div class="sesslog-list-rows" data-raw-sess-rows>' + body + '</div>' +
    (page?.pager || '') +
    '</section>';
}
