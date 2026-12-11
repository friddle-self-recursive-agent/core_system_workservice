/* tasks.js —— 任务中心 + 任务详情 + 关注报告（词形层从旧 console-tasks.js 语义移植，
 * 代码全部重写为 ESM）。任务状态单一写者=调度器（Task.status）；本模块只做投影：
 *   ① 分组=确定性纯函数 groupTasks()（正在做/等人/卡住/完成/排队——人话词形固定）；
 *   ② 报告=attention（快照聚合）severity 排序 + 证据 ref 路由映射 evidenceRoute()
 *      + 数据可信度注脚
 *   ③ 数据纪律：零前端自建状态；读取失败=显式降级词形（零命中不装假）；
 *   ④ #356 语义分账：会话（session）不是任务——不进任务状态列，本页单独「会话」
 *      栏目（sessionsOf/sessionRowHtml，读 GET /v1/sessions 活性投影）；run 行主标题
 *      取 run 任务名（r.title，runTitleOf——与 run-title.js 同一 #339 口径）。 */

import { paintWhenReady } from '../core/paint.js';
import { pendingCountOf } from '../core/pending-counts.js'; // #467 审批等待单源计数
import { esc, relAge, trunc, timeHtml, safeHref } from '../core/format.js';
import { groupEventRows } from './events.js';
import { confirmModal, toast } from './modal.js';
import { copyLinkBtn } from '../core/trace.js';
import { chip, chipGo, kv, emptyBox, screenHead, involvedRoute, objRoute, sessionTargetOf, repoUrl } from '../render/chips.js';
import { expandBlock } from '../render/refs.js';
import { hydrateLoop } from './welcome.js';
import { t as tr } from '../core/i18n.js';
import { w7SplitLines, w7ResultNoteHtml } from '../core/i18n-en.js';

/* ---------- 相位人话词形（禁 run #N/session id 当主标题——标题取 spec.title/name） ---------- */
const PHASE_VIEW = {
  running: { label: tr('正在做'), chip: 'acc' },
  verifying: { label: tr('验证中'), chip: 'acc' },
  queued: { label: tr('排队中'), chip: 'mute' },
  ready: { label: tr('待启动'), chip: 'mute' },
  pending: { label: tr('等待拉起'), chip: 'mute' },
  blocked: { label: tr('受阻'), chip: 'warn' },
  failed: { label: tr('失败'), chip: 'esc' },
  done: { label: tr('已完成'), chip: 'ok' },
  canceled: { label: tr('已取消'), chip: 'mute' },
};
export function statusOf(t) {
  const s = (t && t.status) || {};
  // 扁平顶层字段兜底（F-05——/v1/tasks 简表与快照 tasks 行是扁平 phase/attempts/…投影，
  // 无 status 包裹）：t.status 缺席键时逐键回退顶层字段——两词形同屏兼容，不编造缺省值。
  const flat = (k) => (s[k] != null ? s[k] : (t ? t[k] : undefined));
  return {
    phase: flat('phase'), attempts: flat('attempts'),
    agentSession: flat('agentSession'), sessionId: flat('sessionId'),
    agent: flat('agent'), lastAction: flat('lastAction'), lastError: flat('lastError'),
    dependsOn: s.dependsOn != null ? s.dependsOn : (t && t.dependsOn),
  };
}
/** #2 细粒度进度解析：runner 在 lastAction 写「日志尾行：… · 错误码：… · 心跳[ISO]」，
 *  lastError 前缀「错误码：…；」。读面只解析既有 status 字段，不自建状态、不编造缺席值。 */
function tagged(text, tag) {
  const parts = String(text || '').split(/\s+·\s+/);
  for (const part of parts) {
    const i = part.indexOf(tag);
    if (i >= 0) return part.slice(i + tag.length).replace(/^[：:\s\[]+/, '').trim();
  }
  return '';
}
export function progressOf(t) {
  const s = statusOf(t);
  const action = String(s.lastAction || '');
  const err = String(s.lastError || '');
  const hb = action.match(/心跳(?:时间)?\s*[\[：:]\s*([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.+-]+(?:Z|[+-][0-9]{2}:[0-9]{2})?)/);
  const tail = tagged(action, '日志尾行') || tagged(err, '日志尾行');
  const codeRaw = tagged(action, '错误码') || tagged(err, '错误码');
  const code = codeRaw.split(/[;；]/)[0].trim();
  return {
    heartbeatAt: hb ? hb[1] : '',
    logTail: tail && tail !== '—' ? tail : '',
    errorCode: code && code !== '无' && code !== '—' ? code : '',
  };
}

/** 任务详情的进度键值行：缺席字段不占位；running 无心跳=诚实空态词形。 */
export function taskProgressRows(t) {
  const p = progressOf(t);
  const s = statusOf(t);
  const rows = [];
  if (p.logTail) rows.push([tr('日志尾行'), esc(p.logTail)]);
  if (p.errorCode) rows.push([tr('错误码'), chip(p.errorCode, 'esc')]);
  if (String(s.phase || '') === 'running' || p.heartbeatAt) {
    rows.push([tr('最近执行心跳'), p.heartbeatAt ? esc(relAge(p.heartbeatAt)) : esc(tr('尚未收到执行心跳'))]);
  }
  return rows;
}

export function specOf(t) { return (t && t.spec) || {}; }

export function phaseChip(t) {
  const phase = String(statusOf(t).phase || '');
  const v = PHASE_VIEW[phase];
  if (!v) return chip(phase || tr('状态未知'), 'mute'); // 未知相位
  return chip(v.label, v.chip);
}

/* ---------- 分组（确定性纯函数——机械直测口径） ----------
 * 正在做=running/verifying；排队=queued/ready 与未知相位；完成=done（canceled 同组徽如实）；
 * blocked/failed 再分：原因命中审批词形=等人，否则=卡住。 */
export function humanWait(t) {
  const s = statusOf(t);
  return /审批|批准|待审|等待人|approval|approve/i.test(String(s.lastError || '') + ' ' + String(s.lastAction || ''));
}
export function groupOf(t) {
  const phase = String(statusOf(t).phase || '');
  if (phase === 'running' || phase === 'verifying') return 'doing';
  if (phase === 'done' || phase === 'canceled') return 'done';
  if (phase === 'blocked' || phase === 'failed') return humanWait(t) ? 'waiting' : 'stuck';
  return 'queued';
}
export const GROUPS = [
  { id: 'doing', label: tr('正在做') },
  { id: 'waiting', label: tr('等人') },
  { id: 'stuck', label: tr('卡住') },
  { id: 'done', label: tr('完成') },
  { id: 'queued', label: tr('排队') },
];
export function groupTasks(tasks) {
  const out = { doing: [], waiting: [], stuck: [], done: [], queued: [] };
  (tasks || []).forEach((t) => { out[groupOf(t)].push(t); });
  return out;
}

/* ---------- 任务标识与深链（taskId='<scope>/<name>'——整段单次编码） ---------- */
export function taskIdOf(t) {
  if (!t) return '';
  if (t.taskId) return String(t.taskId);
  return (t.scope || 'global') + '/' + String(t.name || '');
}
/** 任务详情深链（与 ctx.go('task/'+encodeURIComponent(id)) 同词形；router 侧补 '#/' 前缀）。 */
export function taskHref(t) { return 'task/' + encodeURIComponent(taskIdOf(t)); }
export function taskTitle(t) {
  const spec = specOf(t);
  return String(spec.title || (t && t.title) || (t && t.name) || tr('未命名任务'));
}

/* ---------- #356 run 行任务名（runTitleOf） ----------
 * run 源行的主标题=run 任务名（issue #339——创建时落盘的 r.title）：
 * title 缺席=workflow@target 回退（与 run-title.js runDisplayTitle 同一口径，
 * 本地独立词形避免跨模块改动漂移）；裸 run #N/技术记账名不作主标题。
 * opt-41 反例自证：name 前缀 run<N> 的行 Title 曾用 `run<N> · <wf>` 机械词形——
 * 有 #339 任务名却不上屏，任务名与 run 号两见其人。 */
export function runTitleOf(t) {
  const title = String((t && t.title) || '').trim();
  // 旧代机械记账词形（`run<N> · <wf>`——#184 服务端旧词，存量快照仍可能携带）视同无名，
  // 新代服务端已不产该词形（tasks_union runTitleOfRow）。
  if (title && !/^run\d+ · /.test(title) && title !== String(t && t.name || '')) return title;
  const wf = String((t && t.scope) || '');
  const run = t && t.run != null ? String(t.run) : '';
  return run ? (wf ? wf + '@#' + run : '') : '';
}

/* ---------- #144 最近动作三收口：人话小结 + 结构化账 + 原始回执折叠 ----------
 * 读面只投影 status.lastAction 的既有事实：列表行/详情主视图不泼机器账原文；
 * 结构化账分行分节（提交 sha 可点深链）；全文收进折叠区（只搬词不删词、不编造）。 */

const TASK_SHA_RE = /\b[0-9a-f]{7,40}\b/gi;
const TASK_REPO_RE = /\b(core_system_workservice|core_design|core_system_instance|core_system_dsh_plugin|connectops-mail|common_bussiness_system|connectops-gh)\b/;

/** 一句人话小结（从 status 投影推导——不调 LLM、不暴露提交流水账）。 */
export function lastActionSummary(t) {
  const raw = String(statusOf(t).lastAction || '').trim();
  if (!raw) return tr('暂无进展');
  const done = raw.match(/(\d+)\s*\/\s*(\d+)/);
  const completed = /完成|通过|pass|绿|verdict:pass/i.test(raw);
  if (done && completed) {
    return done[1] + tr(' 项已完成') + (/(?:待|需)合并/.test(raw) ? tr('，待合并分支') : '');
  }
  // 首句人话：括号里是提交/证据明细，长回执才裁掉；短动作原样保真。
  const lead = raw.split(/[；;。\n]|\s+·\s+/)[0].trim();
  const clause = lead.length > 30 ? (lead.split(/[（(]/)[0].trim() || lead) : lead;
  return trunc(clause, 80) || tr('暂无进展');
}

/** 结构化账：逐行抽提交/测试/验收/待办——零命中不占位（不伪造证据）。 */
export function taskLedgerOf(t) {
  const raw = String(statusOf(t).lastAction || '').trim();
  if (!raw) return [];
  const lines = w7SplitLines(raw).split('\n').map((x) => x.trim()).filter(Boolean);
  const commits = [];
  const seen = new Set();
  for (const line of lines) {
    for (const m of line.matchAll(TASK_SHA_RE)) {
      if (seen.has(m[0])) continue;
      seen.add(m[0]);
      commits.push({ sha: m[0], label: trunc(line, 60) });
    }
  }
  const pick = (re) => lines.filter((line) => re.test(line)).map((line) => trunc(line, 90));
  const inText = TASK_REPO_RE.exec(raw);
  const spec = specOf(t);
  const repos = spec.touches && Array.isArray(spec.touches.repos) ? spec.touches.repos : [];
  const repo = inText ? inText[1] : (repos.find((r) => TASK_REPO_RE.test(String(r))) || '');
  return [
    { key: '提交', rows: commits, kind: 'commit', repo },
    { key: '测试', rows: pick(/\b(?:pass|fail|test|pageerror)\b|测试|绿/i), kind: 'text' },
    { key: '验收', rows: pick(/verify|验收|verdict|判定/i), kind: 'text' },
    { key: '待办', rows: pick(/(?:待|需)合并|待办|落地需|待用户|\bTODO\b/i), kind: 'text' },
  ].filter((sec) => sec.rows.length);
}

/** commit sha 深链（只认已知仓；缺仓=纯文本 chip，不编造外链）。 */
export function commitHref(sha, repo) {
  const base = repoUrl(String(repo || '').trim());
  return base ? safeHref(base + '/commit/' + encodeURIComponent(sha)) : '';
}

export function taskLedgerHtml(t) {
  const secs = taskLedgerOf(t);
  if (!secs.length) return '';
  return secs.map((sec) => {
    const rows = sec.rows.map((row) => {
      if (sec.kind !== 'commit') return '<div class="small">' + esc(row) + '</div>';
      const href = commitHref(row.sha, sec.repo);
      const label = row.sha + ' · ' + row.label;
      return href
        ? '<a class="chip mute tiny click lk" href="' + esc(href) + '" target="_blank" rel="noopener noreferrer" title="' + esc(href) + '">' + esc(trunc(label, 72)) + '</a>'
        : chip(trunc(label, 72), 'mute');
    }).join('');
    return '<div class="task-ledger-sec" style="margin-top:6px"><div class="small faint">' + esc(tr(sec.key)) + '</div>' + rows + '</div>';
  }).join('');
}

/* ---------- #144 「相关」区：Task 声明锚 → 可点链接；反向关联由 related 读面补齐 ---------- */

/** 声明锚是否「像引用」：source: manual / agent 这类状态词不是 ref，不该占「相关」卡
 * （2026-12-04 实测：任务页只剩一个 `manual` chip，把真正的关联全遮住了）。 */
export function refLike(ref) {
  const s = String(ref == null ? '' : ref).trim();
  if (!s) return false;
  if (/^(manual|system|human|agent|unknown|none|null|-)$/i.test(s)) return false;
  return s.includes('/') || s.includes('#') || /^https?:\/\//i.test(s);
}

export function taskRefsOf(t) {
  const spec = specOf(t);
  const out = [];
  const seen = new Set();
  const add = (ref) => {
    const r = cleanRef(ref);
    if (!r || seen.has(r) || !refLike(r)) return;
    seen.add(r);
    out.push(r);
  };
  add(spec.sourceRef);
  add(spec.source);
  (Array.isArray(spec.ownerRefs) ? spec.ownerRefs : []).forEach(add);
  const touches = spec.touches || {};
  (Array.isArray(touches.objects) ? touches.objects : []).forEach(add);
  return out;
}

/** 关联 ref → 站内路由（复用 evidenceRoute 同一判据，扩展 wf/designdoc 短锚）。 */
export function taskRefRoute(ref) {
  const r = cleanRef(ref);
  if (!r) return '';
  const direct = evidenceRoute(r);
  if (direct) return direct;
  if (r.startsWith('#/')) return ''; // evidenceRoute 已判未知，不二次猜
  let m = /^(?:wf|workflow)\/([A-Za-z0-9_.-]+)\/r\/(\d+)$/i.exec(r);
  if (m) return 'wf/' + encodeURIComponent(m[1]) + '/r/' + m[2];
  m = /^(?:wf|workflow)\/([A-Za-z0-9_.-]+)$/i.exec(r);
  if (m) return 'wf/' + encodeURIComponent(m[1]);
  m = /^designdoc\/([A-Za-z0-9_.-]+)\/(.+)$/.exec(r);
  if (m) return 'designdoc/' + encodeURIComponent(m[1]) + '/' + encodeURIComponent(m[2]);
  return '';
}

/** issue 锚 → GitHub issue 外链（只认明确仓名或本系统缺省 issue 仓；不猜其它）。 */
export function taskIssueUrl(ref) {
  const r = cleanRef(ref);
  let m = /^(?:(?:Repository|github\.com)\/)?(?:[^/\s]+\/)?([A-Za-z0-9_.-]+)#(\d+)$/.exec(r);
  let repo = '', no = '';
  if (m) { repo = m[1]; no = m[2]; }
  else {
    m = /^issue\/(\d+)$/i.exec(r);
    if (m) { repo = 'core_system_workservice'; no = m[1]; }
  }
  if (!repo || !no) return '';
  const base = repoUrl(repo);
  return base ? safeHref(base + '/issues/' + no) : '';
}

/** 任务「相关」卡骨架：声明锚同步渲染；反向关联（文档/运行/决策）异步注水。 */
export function taskRelatedHtml(t) {
  const refs = taskRefsOf(t);
  const declared = refs.length
    ? '<div style="margin-bottom:8px"><span class="small faint">' + esc(tr('声明引用')) + '</span> ' + refs.map((ref) => {
      // issue 锚先判（形如 Repository/<scope>/<repo>#n，被 evidenceRoute 当三段对象键会断链）。
      const url = taskIssueUrl(ref);
      if (url) return '<a class="chip mute tiny click lk" href="' + esc(url) + '" target="_blank" rel="noopener noreferrer" title="' + esc(url) + '">' + esc(ref) + '</a>';
      const route = taskRefRoute(ref);
      if (route) return chipGo(ref, route, 'mute', true, tr('相关文档'));
      return chip(ref, 'mute'); // 未知词形=纯文本
    }).join(' ') + '</div>'
    : '';
  return declared + '<div data-task-related="' + esc(taskIdOf(t)) + '"><div class="small faint">' +
    esc(tr('正在读取文档 / 运行 / 决策…')) + '</div></div>';
}

/** 计数 chip（三组共用同一词形：标题 + 数字）。 */
function relCount(n) {
  return '<span class="chip mute tiny">' + esc(String(Number(n) || 0)) + '</span>';
}

/** 文档组：正文提到本任务的在册对象（分母/分子如实写；明细截断显式）。 */
export function relDocsHtml(docs) {
  const d = docs || {};
  const matched = Number(d.matched || 0), scanned = Number(d.scanned || 0);
  const items = Array.isArray(d.items) ? d.items : [];
  if (!matched) {
    return '<div style="margin-top:8px"><b>' + esc(tr('文档')) + '</b> ' + relCount(0) +
      '<div class="small faint">' + esc(tr('没有在册对象在正文里提到本任务') +
        (scanned ? tr('（已扫 ') + scanned + tr(' 份在册文档）') : '')) + '</div></div>';
  }
  const chips = items.slice(0, 8).map((it) => chipGo(
    trunc(String(it.kind) + '/' + String(it.name), 46), objRoute(it.kind, it.scope, it.name), 'mute', true, tr('打开对象'))).join(' ');
  const byKind = d.byKind && typeof d.byKind === 'object'
    ? Object.keys(d.byKind).map((k) => k + ' ' + d.byKind[k]).join(' · ') : '';
  const more = matched > Math.min(items.length, 8)
    ? '<div class="small faint">' + esc(tr('明细只列前 ') + Math.min(items.length, 8) + tr(' 条（命中 ') + matched + tr(' 份）') +
      (byKind ? '；' + esc(tr('按类型：')) + esc(byKind) : '')) + '</div>'
    : '';
  return '<div style="margin-top:8px"><b>' + esc(tr('文档')) + '</b> ' + relCount(matched) +
    '<div class="small faint">' + esc(tr('正文提到本任务的在册对象') + '（' + tr('已扫 ') + scanned + tr(' 份）')) + '</div>' +
    '<div style="margin-top:4px">' + chips + '</div>' + more + '</div>';
}

/** 运行组：以本任务为 involved 的运行（全量记录过滤，取最近 N 条）。 */
export function relRunsHtml(runs) {
  const r = runs || {};
  const total = Number(r.total || 0);
  const items = Array.isArray(r.items) ? r.items : [];
  if (!total) {
    return '<div style="margin-top:8px"><b>' + esc(tr('运行')) + '</b> ' + relCount(0) +
      '<div class="small faint">' + esc(tr('没有以本任务为 involved 的运行（全量运行记录已过滤）')) + '</div></div>';
  }
  // 工作流运行（有 workflow 锚）优先：事件受理记录（TaskStateChanged 等）没有相位，
  // 混排会让第一屏全是「未知相位」——不是没有数据，是数据种类不同，分开说。
  const wfRuns = items.filter((x) => x.workflow);
  const eventOnly = Number(r.eventOnly || 0);
  const show = (wfRuns.length ? wfRuns : items).slice(0, 8);
  const chips = show.map((x) => {
    const hit = /fail/i.test(String(x.status));
    if (!x.workflow) {
      return '<span class="chip mute tiny" title="' + esc(tr('事件受理记录（无工作流锚）')) + '">#' +
        esc(String(x.run)) + ' · ' + esc(tr('事件受理')) + '</span>';
    }
    const route = 'wf/' + encodeURIComponent(String(x.workflow)) + '/r/' + encodeURIComponent(String(x.run));
    return chipGo('#' + x.run + ' · ' + (x.phase || tr('相位未投影')), route, hit ? 'esc' : 'mute', true, tr('打开运行'));
  }).join(' ');
  const split = (Number(r.withWorkflow || 0) || eventOnly)
    ? '<div class="small faint">' + esc(tr('其中工作流运行 ') + Number(r.withWorkflow || 0) +
        tr(' 条、事件受理记录 ') + eventOnly + tr(' 条')) + '</div>'
    : '';
  return '<div style="margin-top:8px"><b>' + esc(tr('运行')) + '</b> ' + relCount(total) + split +
    '<div style="margin-top:4px">' + chips + '</div></div>';
}

/** 决策组：以本任务为主体的审批判定（approval 账；granted=已批准 / rejected=已驳回）。 */
export function relDecisionsHtml(decisions) {
  const d = decisions || {};
  const total = Number(d.total || 0);
  const items = Array.isArray(d.items) ? d.items : [];
  if (!total) {
    return '<div style="margin-top:8px"><b>' + esc(tr('决策')) + '</b> ' + relCount(0) +
      '<div class="small faint">' + esc(tr('没有以本任务为主体的审批判定（审批账已查）')) + '</div></div>';
  }
  const chips = items.slice(0, 6).map((a) => {
    const granted = String(a.decision) === 'granted';
    const label = (granted ? tr('已批准') : tr('已驳回')) + ' · ' + String(a.judgedBy || tr('未记主体')) +
      (a.rv ? ' · r' + a.rv : '');
    return chipGo(label, 'approvals', granted ? 'ok' : 'esc', true, tr('打开审批'));
  }).join(' ');
  const more = d.truncated
    ? '<div class="small faint">' + esc(tr('明细只列前 ') + Math.min(items.length, 6) + tr(' 条（审批账共 ') + total + tr(' 条）')) + '</div>'
    : '';
  return '<div style="margin-top:8px"><b>' + esc(tr('决策')) + '</b> ' + relCount(total) +
    '<div style="margin-top:4px">' + chips + '</div>' + more + '</div>';
}

/** 三组总装 + 来源注脚（分母写清：不把「没扫到」当「没有」）。 */
export function relatedGroupsHtml(d) {
  const p = d || {};
  const docs = p.docs || {}, runs = p.runs || {}, decisions = p.decisions || {};
  return '<div style="margin-bottom:2px">' +
      '<span class="small faint">' + esc(tr('关联')) + '</span> ' +
      '<span class="chip mute tiny">' + esc(tr('文档') + ' ' + Number(docs.matched || 0)) + '</span> ' +
      '<span class="chip mute tiny">' + esc(tr('运行') + ' ' + Number(runs.total || 0)) + '</span> ' +
      '<span class="chip mute tiny">' + esc(tr('决策') + ' ' + Number(decisions.total || 0)) + '</span>' +
    '</div>' +
    relDocsHtml(docs) + relRunsHtml(runs) + relDecisionsHtml(decisions) +
    '<div class="small faint" style="margin-top:8px">' +
      esc(tr('来源：在册对象正文检索 · 运行记录 · 审批判定账——空态都带分母，不把「没扫到」当「没有」')) + '</div>';
}

/* ---------- 取消通路（§19.3）：发布 TaskCancelRequested——归档器处理 ---------- */
const cancelReq = new Set(); // 本页会话内已发布取消请求的任务 id（内存反馈态——权威投影仍以快照为准）

/** 可取消判定：status 缺席（状态未知=调度器未写 status 或简表投影——诚实词形）或 phase ∈ queued/pending。 */
function cancellable(t) {
  const phase = String(statusOf(t).phase || '');
  return !phase || phase === 'queued' || phase === 'pending';
}

/** 取消按钮词形（行尾/详情通用）。已发布过=chip 反馈，按钮收起。 */
function cancelBtnHtml(t) {
  const id = taskIdOf(t);
  if (cancelReq.has(id)) return chip(tr('取消请求已发布'), 'warn');
  if (!cancellable(t)) return '';
  return '<button class="btn btn-ghost btn-danger sm" data-task-cancel="' + esc(id) + '">' + esc(tr('取消')) + '</button>';
}

/** 发布 TaskCancelRequested → 成功=行尾 chip + 快照重读（store 权威投影跟进）；失败=toast 显式词形
 * （2026-11-28 弹窗裁决——style.md §3.3：原生 confirm/alert 禁用）。 */
async function requestCancel(el, ctx, t) {
  const name = String((t && t.name) || '');
  const scope = String((t && t.scope) || 'global') || 'global';
  if (!name) { toast(esc(tr('任务缺少 name——无法构造 Task/<scope>/<name> 标识，取消未发布')), 'error'); return; }
  const ok = await confirmModal({
    title: tr('取消任务'),
    body: esc(tr('取消任务 ') + name + tr('？发布 TaskCancelRequested（归档器处理——不保证已在跑的进程立刻终止）')),
    confirmText: tr('取消任务'),
    danger: true,
  });
  if (!ok) return;
  try {
    const r = await ctx.api.eventPub({
      type: 'TaskCancelRequested',
      involved: 'Task/' + scope + '/' + name,
      dedupKey: 'console-cancel-' + name + '-' + Date.now(),
    });
    if (r && r.ok) {
      cancelReq.add(taskIdOf(t));
      ctx.api.snapshot().then((s) => { if (s && s.ok) ctx.store.init(s.data); }).catch(() => { /* 快照重读失败=保留现投影与 chip 反馈 */ });
      if (el.isConnected) render(el, ctx); // 本屏立即重绘——行尾出现「取消请求已发布」
    } else {
      toast(esc(tr('取消请求发布失败：') + String((r && (r.error || r.status)) || tr('网络异常'))), 'error');
    }
  } catch (err) {
    toast(esc(tr('取消请求发布失败：') + String((err && err.message) || err || tr('网络异常'))), 'error');
  }
}

/* ---------- 依赖深链（V-03）：Task/task/<scope>/<name>→task/:id；Workflow/workflow/<scope>/<name>→wf/:name；
 * 两段 <scope>/<name>→task/:id（Task dependsOn 简写）；裸 workflow 名若由 workflow 侧传入走 wf/:name。 */
export function depRoute(d, defaultKind = '') {
  const s = String(d || '').trim();
  if (!s) return '';
  const m = /^(Task|task|Workflow|workflow)\/([^/\s]+)\/([^/\s]+)$/.exec(s);
  if (m) {
    return m[1].toLowerCase() === 'task'
      ? 'task/' + encodeURIComponent(m[2] + '/' + m[3])
      : 'wf/' + encodeURIComponent(m[3]);
  }
  const m2 = /^([A-Za-z0-9_.-]+)\/([A-Za-z0-9_.-]+)$/.exec(s);
  if (m2) {
    if (defaultKind === 'workflow') return 'wf/' + encodeURIComponent(m2[2]);
    return 'task/' + encodeURIComponent(m2[1] + '/' + m2[2]);
  }
  if (defaultKind === 'workflow' && /^[A-Za-z0-9_.-]+$/.test(s)) return 'wf/' + encodeURIComponent(s);
  return '';
}

export function depChips(deps, defaultKind = '') {
  return (deps || []).map((d) => {
    const r = depRoute(d, defaultKind);
    return r ? chipGo(String(d), r, 'mute', true, tr('依赖——点击进详情')) : chip(String(d), 'mute');
  }).join(' ');
}

/** 行主区=真链接（R-UX 链接语义：中键新标签/复制深链/键盘 Tab+Enter/读屏器可达）——
 *  href '#/task/<encoded id>' 与详情路由同词形；动作区（对话 chip/取消按钮）置于 <a> 外，
 *  避免交互元素嵌套。取消按钮仍由 data-task-cancel 局部监听接管。 */
export function taskRow(t) {
  const id = taskIdOf(t);
  const s = statusOf(t);
  const spec = specOf(t);
  const depList = spec.dependsOn || s.dependsOn || [];
  const agent = String(s.agent || spec.agent || '').trim();
  const sess = String(s.agentSession || s.sessionId || '').trim();
  const unknown = !String(s.phase || '');
  // #356：run 源行主标题=run 任务名（#339 title；缺席=workflow@target 回退）——
  // `run<N> · <wf>` 机械词形退役，run 号由 id chip 与次行锚承担（只改词形不删锚）。
  const isRun = String(t && t.source || '') === 'run' || String(t && t.source || '') === 'approval';
  const title = isRun && runTitleOf(t) ? runTitleOf(t) : taskTitle(t);
  return '<div class="task-row">' +
    '<a class="task-main lk" href="#/' + taskHref(t) + '" title="' + esc(tr('进任务详情')) + '">' +
    '<div class="task-title"><b>' + esc(title) + '</b>' + phaseChip(t) +
    chip(id, 'mute') +
    (depList.length ? depChips(depList.slice(0, 3), 'task') + (depList.length > 3 ? chip('+' + (depList.length - 3), 'mute') : '') : '') +
    (agent ? chip(tr('负责 ') + agent, 'mute') : '') + '</div>' +
    '<div class="task-sub small">' + esc(lastActionSummary(t)) +
    (String(s.lastError || '').trim() ? ' ' + chip(trunc(String(s.lastError), 60), 'esc') : '') +
    '</div>' +
    (unknown ? '<div class="task-sub small faint">' + esc(tr('状态未知（可取消或进详情核查）')) + '</div>' : '') +
    '</a>' +
    '<div class="task-acts">' + (sess ? chipGo(tr('对话'), 'session/' + encodeURIComponent(sess), 'mute', true, tr('关联会话')) : '') +
    copyLinkBtn(taskHref(t)) +
    cancelBtnHtml(t) + '</div>' +
    '</div>';
}

/* ---------- #356 会话单独栏目（会话≠任务——不进任务状态列） ----------
 * 用户裁决（2026-12-08 #356 实证）：session（会话）此前被混进任务「完成」等状态列——
 * 完成指的是任务/run 的状态，会话不是任务完成与否的判据。本页把会话单独一个栏目：
 *   - sessionsOf()=store.sessions() 直读投影（零前端自建状态；行=SessionView 活性行）；
 *   - 行态=state 原词（live/long-task/suspected-stall/escalated/healed/ended——
 *     调度器/活性账词形）
 *   - 在册会话行=可点深链（sessionTargetOf——#16 同一判据）；深链按 sessionId 主键去重。
 * 数据缺席（face 未装配=store.sessions() 空）=显式词形，不装「无会话」也不混任务列。 */
export function sessionsOf(store) {
  const rows = (store && typeof store.sessions === 'function' ? store.sessions() : []) || [];
  const seen = new Set();
  return rows.filter((x) => {
    const id = String((x && x.sessionId) || '').trim();
    if (!id || seen.has(id)) return false;
    seen.add(id);
    return true;
  });
}

/** 会话行主标题：taskName 在=任务名优先；缺席=sessionId（会话本就没有自报名）。 */
function sessionTitleOf(x) {
  return String((x && x.taskName) || '').trim() || String((x && x.sessionId) || '');
}

/** 会话行（与任务行同卡片词形：主区真链接 + 状态 chip + 心跳时刻）。
 *  state 词=活性账原词（welcome.js sessStateCls 同色映射）；ended=静默收口。 */
export function sessionRowHtml(x) {
  const sid = String((x && x.sessionId) || '').trim();
  if (!sid) return '';
  const st = String((x && x.state) || '').trim();
  const cls = st === 'escalated' ? 'esc' : (st === 'running' || st === 'live' ? 'acc'
    : (st === 'suspected-stall' ? 'warn' : 'mute'));
  const target = sessionTargetOf(sid);
  const main = target
    ? '<a class="task-main lk" href="#/' + target + '" title="' + esc(tr('进会话详情')) + '">' +
      '<div class="task-title"><b>' + esc(trunc(sessionTitleOf(x), 48)) + '</b>' +
      (st ? chip(st, cls) : '') + '</div>' +
      '<div class="task-sub small">' + esc(trunc(sid, 64)) +
      ((x && x.lastAction) ? ' · ' + esc(trunc(String(x.lastAction), 80)) : '') + '</div>' +
      '</a>'
    : '<div class="task-main"><div class="task-title"><b>' + esc(trunc(sessionTitleOf(x), 48)) + '</b>' +
      (st ? chip(st, cls) : '') + '</div>' +
      '<div class="task-sub small">' + esc(trunc(sid, 64)) + '</div></div>';
  return '<div class="task-row">' + main +
    '<div class="task-acts">' + ((x && x.lastBeat) ? '<span class="small faint mono">' + esc(relAge(x.lastBeat)) + '</span>' : '') + '</div>' +
    '</div>';
}

/** #431 任务中心主面子卡骨架（纯函数）：标题+计数 chip+行区（rows=已装配 HTML 串）。
 *  空=显式空态词形（不装「无」也不空白）。 */
export function taskDimCardHtml(opts) {
  const o = opts || {};
  const n = Number(o.count) || 0;
  const rowsHtml = o.rows || '';
  return '<div class="card"><div class="card-h"><span class="h-title">' + esc(String(o.label || '')) + '</span>' +
    (o.count != null ? chip(String(n) + tr(' 项'), n ? 'acc' : 'mute') : '') +
    (o.headExtra || '') + '</div>' +
    (rowsHtml ? '<div class="card-b">' + rowsHtml + '</div>'
      : '<div class="card-b small faint">' + esc(String(o.empty || tr('暂无。'))) + '</div>') +
    '</div>';
}

/** #431 提案行（与「常用→提案」同源投影 store.proposals()——只做摘要行不复制编辑面）：
 *  行主区=真链接到提案页详情（prop/:name 同词形）；缺席字段不占位。 */
export function proposalRow(p) {
  const x = p || {};
  const name = String(x.name || '').trim();
  const status = String(x.status || '').trim();
  const route = name ? 'prop/' + encodeURIComponent(name) : 'proposals';
  return '<div class="task-row">' +
    '<a class="task-main lk" href="#/' + route + '" title="' + esc(tr('进提案详情')) + '">' +
    '<div class="task-title"><b>' + esc(trunc(String(x.title || name || tr('未命名提案')), 48)) + '</b>' +
    (status ? chip(status, 'mute') : '') + '</div>' +
    (String(x.summary || '').trim() ? '<div class="task-sub small">' + esc(trunc(String(x.summary), 90)) + '</div>' : '') +
    '</a></div>';
}

/** #431 审批待办行（与「Agent 辅助」收件箱同源投影 store.inbox()——行深链回审批页）。
 *  inbox items 行形={class/kind/name/scope/digest/link}；缺席=纯文本行。 */
export function approvalTodoRow(it) {
  const x = it || {};
  const label = String(x.digest || x.title || x.name || '').trim() || tr('未命名待办');
  const route = String(x.link || '').replace(/^#!?\/?/, '');
  const cls = String(x.class || '').trim();
  const main = route
    ? '<a class="task-main lk" href="#/' + esc(route) + '" title="' + esc(tr('进审批待办')) + '">' +
      '<div class="task-title"><b>' + esc(trunc(label, 56)) + '</b>' + (cls ? chip(cls, 'warn') : '') + '</div></a>'
    : '<div class="task-main"><div class="task-title"><b>' + esc(trunc(label, 56)) + '</b>' +
      (cls ? chip(cls, 'warn') : '') + '</div></div>';
  return '<div class="task-row">' + main + '</div>';
}

/** #431 域摘要卡（workflow/会话入口——只给计数+跳转链接，不占主体列表）。
 *  jobs=workflow 运行面计数（store.runs()），sess=会话计数（sessionsOf 同源）。 */
export function domainSummaryCardsHtml(ctx) {
  const store = ctx && ctx.store;
  const runs = (store && typeof store.runs === 'function' ? store.runs() : []) || [];
  const doing = runs.filter((r) => String((r && r.status) || '') === 'running').length;
  const sess = sessionsOf(store).length;
  return '<div class="grid cols-2" style="margin-top:12px">' +
    taskDimCardHtml({
      label: tr('流程运行'), count: runs.length,
      rows: '<div class="task-row"><div class="task-main"><div class="task-title">' +
        chipGo(tr('进行中 ') + doing + tr(' · 共 ') + runs.length + tr(' 次运行'), 'workflows', 'mute', true, tr('进流程运行域')) +
        '</div></div></div>',
      empty: tr('暂无运行记录——workflow 运行面在「流程运行」域页。'),
    }) +
    taskDimCardHtml({
      label: tr('会话'), count: sess,
      rows: '<div class="task-row"><div class="task-main"><div class="task-title">' +
        chipGo(tr('查看会话清单'), 'chatlist', 'mute', true, tr('进会话域页')) +
        '</div></div></div>',
      empty: tr('当前没有在册会话——会话清单在「会话」域页。'),
    }) +
    '</div>';
}

/** 任务中心（分组固定词形——正在做/等人/卡住/完成/排队）。 */
function tasksScreen(el, ctx) {
  // 首帧 store 未注水会画成全 0（与总览 opt-43 同族）——统一走 paintWhenReady。
  return paintWhenReady(el, ctx, () => (ctx.store.tasks() || []), () => tasksScreenPaint(el, ctx));
}

function tasksScreenPaint(el, ctx) {
  // opt-41：引擎为每个 run 起的记账任务（name 以 run 开头）不是用户任务，不进任务中心。
  const store = ctx.store;
  const tasks = (store ? store.tasks() : []).filter((t) => t && !/^run/i.test(String(t.name || '')));
  // #431 任务中心内容重整（用户裁决 #389/#431）：主体=任务/提案/审批待办三维度（与
  // 「常用→提案」「Agent 辅助」同源投影——零双源）；workflow 运行面与会话清单退为
  // 域摘要卡（计数+跳转），列表主体在各域页（#/workflows、#/chatlist）。
  const g = groupTasks(tasks);
  // #467「等人」口径合并：审批等待=等人的主体（用户视角「等人=等我这方动作」）——
  // 等人组计数=任务等人 + 审批等待（inbox approvals.pending 单源，与侧栏徽标/审批中心同源），
  // 组内附审批等待行（点进审批中心）；两处不再「等人 0 / 待处理 10」劈叉。
  const inboxAll = (store && typeof store.inbox === 'function' ? store.inbox() : null);
  const apPending = pendingCountOf(inboxAll);
  const approvalWaitRow = apPending > 0
    ? '<div class="task-row">' + chipGo(tr('审批等待 ') + apPending + tr(' 件——去审批中心处理'), 'approvals', 'warn', true) + '</div>'
    : '';
  const body = GROUPS.map((grp) => {
    const rows = g[grp.id] || [];
    // opt-35：卡住组一次拉起（失败任务批量重投）——单条要点 N 次，批量一个按钮。
    const bulk = (grp.id === 'stuck' && rows.length > 1)
      ? '<button type="button" class="btn btn-ghost sm" data-task-continue-all="' + esc(grp.id) + '">' + esc(tr('全部继续（') + rows.length + tr(' 条）')) + '</button> '
      : '';
    const isWaiting = grp.id === 'waiting';
    const mergedRows = isWaiting ? (rows.map(taskRow).join('') + approvalWaitRow) : rows.map(taskRow).join('');
    return taskDimCardHtml({
      label: isWaiting ? tr('等人（任务+审批）') : grp.label,
      count: isWaiting ? rows.length + apPending : rows.length,
      headExtra: bulk,
      rows: mergedRows || '',
      empty: (isWaiting ? tr('等人') : grp.label) + tr('：暂无。'),
    });
  }).join('');
  // #431 提案维度（「常用→提案」同源 store.proposals()）与审批待办维度（「Agent 辅助」
  // 收件箱同源 store.inbox()）——待批的草稿/需求/派单在这一屏集中可见、可点入各自操作面。
  const props = (store && typeof store.proposals === 'function' ? store.proposals() : []) || [];
  const inbox = (store && typeof store.inbox === 'function' ? store.inbox() : null);
  const inboxItems = (inbox && Array.isArray(inbox.items)) ? inbox.items : [];
  const dims = '<div class="grid cols-2" style="margin-top:12px">' +
    taskDimCardHtml({
      label: tr('提案'), count: props.length,
      rows: props.slice(0, 8).map(proposalRow).join(''),
      empty: tr('暂无提案——改进建议在「提案」页发起与管理。'),
    }) +
    taskDimCardHtml({
      label: tr('审批待办'), count: inboxItems.length,
      rows: inboxItems.slice(0, 8).map(approvalTodoRow).join(''),
      empty: tr('零待办——收件箱为空（或收件箱投影未装配）。'),
    }) +
    '</div>';
  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('任务中心'), tr('交给系统的活：在跑什么、跑完没有、结果在哪'), chipGo(tr('关注报告'), 'report', 'acc', false)) +
    '<div class="grid cols-2">' + body + '</div>' +
    dims +
    // #431：workflow/会话退为域摘要卡（计数+域页链接——列表主体不再挤进任务中心）。
    domainSummaryCardsHtml(ctx) +
    '</div>';

  // 行进详情=行主区真 <a href="#/task/...">（中键/复制深链/键盘/读屏原生可达）——
  // 无需 JS 行点击绑定；行内 data-go chip 由全仓委托接管，取消按钮由下方局部监听接管。

  // 取消按钮：stopPropagation——不触发行进详情；发布 TaskCancelRequested（§19.3 取消通路）
  const byId = new Map(tasks.map((x) => [taskIdOf(x), x]));
  el.querySelectorAll('[data-task-cancel]').forEach((btn) => {
    btn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const t = byId.get(btn.dataset.taskCancel);
      if (t) requestCancel(el, ctx, t);
    });
  });
}

/* ---------- 最近动作结构化卡（2026-11-28 用户裁定「最近动作没有结构化。暂时为空」）----------
 * 生命周期时间行：类型+相位词（TaskStateChanged dedupKey=task:<id>:<phase>——taskId 不含
 * ':'，lastIndexOf 取尾段即相位词；其余类型无相位词）+级别点+时刻。 */
function taskPhaseOf(e) {
  const dk = String((e && e.dedupKey) || '');
  if (!/^task:/.test(dk)) return '';
  return dk.slice(dk.lastIndexOf(':') + 1);
}
export { taskPhaseOf };

function taskEvRow(e) {
  const phase = taskPhaseOf(e);
  const pv = PHASE_VIEW[phase];
  const ts = e && (e.ts || e.at || e.time);
  return '<div class="mini-row">' +
    '<span class="w-ev-dot" data-level="' + esc(String(e && e.level || 'info')) + '"></span>' +
    '<div class="mr-main"><div>' + esc(String(e && e.type || tr('未命名事件'))) +
      (pv ? ' ' + chip(pv.label, pv.chip) : (phase ? ' ' + chip(phase, 'mute') : '')) + '</div>' +
      '<div class="mr-sub small mono">' + esc(trunc(String((e && e.dedupKey) || (e && e.eventId) || ''), 64)) + '</div></div>' +
    '<span class="w-ev-time mono" title="' + esc(String(ts || '')) + '">' + esc(relAge(ts) || '—') + '</span>' +
    '</div>';
}

/** 生命周期时间线现读（GET /v1/events?involved=Task/<id>——归档权威直查，非快照 50 行窗；
 * 失败/空=显式词形不装内容）。 */
/** 反向关联异步注水（一次读面取四组；旧后端缺面=显式错误词形，不假装空）。 */
async function hydrateTaskRelated(box, ctx, t) {
  if (!box) return;
  const id = taskIdOf(t);
  const cut = String(id).indexOf('/');
  const scope = cut > 0 ? String(id).slice(0, cut) : 'global';
  const name = cut > 0 ? String(id).slice(cut + 1) : String(id);
  let r;
  try {
    r = await ctx.api.related('Task', scope, name);
  } catch (err) {
    r = { ok: false, error: String((err && err.message) || err || tr('网络异常')) };
  }
  if (!box.isConnected) return; // 已切屏=弃投，不覆写他屏
  if (!r || !r.ok) {
    box.innerHTML = '<div class="small faint">' + esc(tr('反向关联读取失败：')) +
      esc(String((r && r.error) || tr('读面缺席'))) + '</div>';
    return;
  }
  box.innerHTML = relatedGroupsHtml(r.data);
}

async function hydrateTaskTimeline(box, ctx, id) {
  const r = await ctx.api.events(60, { involved: 'Task/' + id });
  if (!box.isConnected) return; // 已切屏=弃投（不覆写他屏 DOM）
  if (!r || !r.ok) {
    box.innerHTML = '<div class="small faint">' + esc(tr('时间线拉取失败：')) +
      esc(String((r && (r.error || r.status)) || tr('网络异常'))) + '</div>';
    return;
  }
  const d = (r && r.data) || {};
  const rows = Array.isArray(d) ? d : (Array.isArray(d.events) ? d.events : []);
  box.innerHTML = rows.length
    ? rows.map(taskEvRow).join('')
    : '<div class="small faint">' + esc(tr('归档窗内暂无本任务事件。')) + '</div>';
}

/** 任务详情。 */
/* continueTask 继续一个失败任务（=重投一次）：按现有正文重新 apply（rv 递增），调度器下一拍重派。
 * 与 CLI `corectl task continue <scope>/<name>` 同语义；不改 status（status 是系统写面）。 */
async function continueTask(ctx, id, btn) {
  const cut = String(id || '').indexOf('/');
  const scope = cut > 0 ? String(id).slice(0, cut) : 'global';
  const name = cut > 0 ? String(id).slice(cut + 1) : String(id || '');
  const label = btn.textContent;
  btn.disabled = true;
  btn.textContent = tr('重投中…');
  try {
    if (!ctx || !ctx.api || typeof ctx.api.object !== 'function') throw new Error(tr('读面缺席'));
    const r = await ctx.api.object('Task', scope, name);
    const data = (r && r.data) || {};
    const content = String(data.content || '');
    if (!content.trim()) throw new Error(tr('任务正文为空，无法重投'));
    const rv = Number(data.resourceVersion || data.rv || 0);
    // 同内容重投=no-op（rv 不变，调度器看不到）——必须复位 status 才算「重新拉起」。
    // opt-34：重投要可审计——保留上次失败原因与触发入口，写进 continueLog。
    const prevErr = (() => {
      const m = /^\s*(?:lastError|error|lastReason):\s*"?([^"\n]*)"?\s*$/m.exec(content);
      return m ? String(m[1]).slice(0, 120) : '（未记录）';
    })();
    const entry = '    - "' + new Date().toISOString() + ' by console:task-continue 重投；上次失败：' + prevErr.replace(/"/g, "'") + '"';
    const withLog = /^\s*continueLog:\s*$/m.test(content)
      ? content.replace(/^(\s*continueLog:\s*)$/m, '$1\n' + entry)
      : content.replace(/\s*$/, '') + '\n  continueLog:\n' + entry + '\n';
    const reset = withLog
      .replace(/^(\s*)phase:\s*"?[a-zA-Z]+"?\s*$/m, '$1phase: ready')
      .replace(/^(\s*)attempts:\s*\d+\s*$/m, '$1attempts: 0');
    if (reset === content) throw new Error(tr('状态里没有可复位的 phase/attempts'));
    const w = await ctx.api.apply({ kind: 'Task', scope, name, resourceVersion: rv, content: reset,
      fieldManager: 'console:task-continue', reasonRef: 'task-continue:' + scope + '/' + name });
    if (!w || !w.ok) throw new Error((w && w.error) || tr('重投失败'));
    btn.textContent = tr('已重投（等调度器下一拍）');
  } catch (e) {
    btn.disabled = false;
    btn.textContent = (e && e.message) ? String(e.message).slice(0, 40) : tr('重投失败');
    setTimeout(() => { btn.disabled = false; btn.textContent = label; }, 4000);
  }
}

function taskDetailScreen(el, ctx, id) {
  const tasks = ctx.store.tasks();
  const t = tasks.find((x) => taskIdOf(x) === String(id));
  // 首绘早于快照就绪（直接打开深链/刷新）：此前会一次渲染成「任务不在册」且不再重绘——
  // 真实数据在册却显示空白。等快照到齐再画一次，订阅只消费一帧（不常驻重渲染）。
  if (!t && !ctx.store.isReady) {
    el.innerHTML = '<div class="view-inner">' +
      screenHead(tr('任务详情'), 'id=' + String(id)) +
      '<div class="card"><div class="card-b"><div class="small faint">' +
      esc(tr('正在读取任务（首次直链进入要等快照就绪）…')) + '</div></div></div></div>';
    const unsub = ctx.store.subscribe(() => {
      unsub();
      if (el.isConnected) taskDetailScreen(el, ctx, id);
    });
    return;
  }
  // 2026-12-03 用户令「可以有按钮和cli能够继续。或者解决问题后继续」：
  // 失败/阻塞的任务在详情页给一个「继续（重投一次）」——语义同 corectl task continue（按现有内容重投，让调度器重派）。
  const phaseStr = String((t && t.status && t.status.phase) || (t && t.spec && t.spec.phase) || '').toLowerCase();
  const canContinue = /fail|failed|blocked|error|stuck/.test(phaseStr) || /失败|阻塞|错误/.test(phaseStr);
  const contBtn = canContinue
    ? '<button type="button" class="btn btn-primary sm" data-task-continue="' + esc(taskIdOf(t)) + '">' + esc(tr('继续（重投一次）')) + '</button> '
    : '';
  const head = screenHead(tr('任务详情'), 'id=' + String(id), contBtn + chipGo(tr('← 任务中心'), 'tasks', 'mute', false));
  if (!t) {
    el.innerHTML = '<div class="view-inner">' + head + emptyBox(tr('任务不在册'), tr('暂无此任务（可能已完成归档或 id 有误）。')) + '</div>';
    return;
  }
  const s = statusOf(t);
  const spec = specOf(t);
  const rows = [
    [tr('相位'), phaseChip(t)],
    [tr('标题'), esc(taskTitle(t))],
    ['id', esc(taskIdOf(t))],
    ...taskProgressRows(t), // #2：日志尾行/错误码/最近执行心跳（缺席不占位）
  ];
  // #16 双向可达：负责 agent → Agent 对象页（对象页 spec.agent 反查任务详情的另一半）。
  if (spec.agent || s.agent) {
    const ag = String(s.agent || spec.agent).trim();
    const seg = ag.split('/');
    const scope = seg.length > 1 ? seg[0] : 'global';
    const name = seg.length > 1 ? seg.slice(1).join('/') : ag;
    rows.push([tr('负责'), chipGo(ag, objRoute('Agent', scope, name), 'mute', true, tr('打开 Agent 对象页'))]);
  }
  const sessId = String(s.agentSession || s.sessionId || '').trim();
  if (sessId) {
    const sessTarget = sessionTargetOf(sessId); // #16 任务键 hint
    rows.push([tr('会话'), chipGo(trunc(sessId, 24), sessTarget, 'acc', true, tr('关联会话'))]);
  }
  if (!String(s.phase || '')) rows.push([tr('注记'), esc(tr('状态未知（可取消或核查调度日志）'))]);
  const deps = spec.dependsOn || s.dependsOn || [];
  if (deps.length) rows.push([tr('依赖'), depChips(deps, 'task')]);
  if (cancelReq.has(taskIdOf(t))) rows.push([tr('取消'), chip(tr('取消请求已发布'), 'warn')]);
  // 最近动作结构化卡四源：①人话小结 + 分节账（提交/测试/验收/待办）+ 原始回执折叠
  // ②lastError ③关联会话现势（快照心跳行——不在册=诚实注记）④生命周期时间线（归档直查异步注水）。
  const lastA = String(s.lastAction || '').trim();
  const lastE = String(s.lastError || '').trim();
  const sessLive = sessId ? (ctx.store.sessions() || []).find((x) => String((x && x.sessionId) || '') === sessId) : null;
  const sessLiveHtml = sessId ?
    '<div class="mini-row">' +
      '<span class="w-ev-dot" data-level="' + esc(/escalated|suspected-stall/.test(String(sessLive && sessLive.state)) ? 'error' : 'info') + '"></span>' +
      '<div class="mr-main"><div>' + esc(tr('关联会话现势')) + ' ' +
        (sessLive
          ? chip(String(sessLive.state || tr('在册')), /escalated|suspected-stall/.test(String(sessLive.state)) ? 'esc' : 'acc')
          : chip(tr('不在心跳在册'), 'mute')) +
        (sessLive && sessLive.phase ? chip(String(sessLive.phase), 'mute') : '') +
        (sessLive && sessLive.lastAction ? '<span class="small"> ' + esc(trunc(String(sessLive.lastAction), 80)) + '</span>' : '') +
      '</div>' +
      '<div class="mr-sub small mono">' + esc(trunc(sessId, 48)) +
        (sessLive && sessLive.lastBeat ? ' · ' + esc(tr('最近心跳 ')) + esc(relAge(sessLive.lastBeat)) : '') + '</div></div>' +
      '<span class="w-ev-time">' + chipGo(tr('对话'), 'session/' + encodeURIComponent(sessId), 'mute', true, tr('关联会话')) + '</span>' +
    '</div>' : '';
  const resultHtml = (lastA || lastE) ?
    '<div style="margin:8px 0">' +
      (lastA ? '<div class="task-summary"><b>' + esc(lastActionSummary(t)) + '</b></div>' + taskLedgerHtml(t) +
        expandBlock(w7ResultNoteHtml(lastA), tr('原始回执'), { cls: 'task-raw-receipt' }) : '') +
      (lastE ? '<div style="margin-top:6px">' + chip(trunc(lastE, 160), 'esc') + '</div>' : '') +
    '</div>' : '';
  el.innerHTML = '<div class="view-inner">' + head + '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('任务详情')) + '</span></div><div class="card-b">' +
    kv(rows) +
    (cancellable(t) && !cancelReq.has(taskIdOf(t))
      ? '<div style="margin-top:10px"><button class="btn btn-ghost btn-danger sm" data-task-cancel="' + esc(taskIdOf(t)) + '">' + esc(tr('取消')) + '</button>' +
        '<span class="small faint" style="margin-left:8px">' + esc(tr('发布 TaskCancelRequested——归档器处理')) + '</span></div>'
      : '') +
    '</div></div>' +
    '<div class="card" style="margin-top:12px"><div class="card-h"><span class="h-title">' + esc(tr('相关')) + '</span>' +
      chip(tr('关联文档 / 运行 / 问题'), 'mute') + '</div><div class="card-b">' +
      taskRelatedHtml(t) + '</div></div>' +
    '<div class="card" style="margin-top:12px"><div class="card-h"><span class="h-title">' + esc(tr('最近动作')) + '</span>' +
      chip(tr('结果 · 会话现势 · 生命周期时间线'), 'mute') + '</div><div class="card-b">' +
      resultHtml + sessLiveHtml +
      '<div class="small faint" style="margin-top:6px">' + esc(tr('生命周期（事件归档现读）')) + '</div>' +
      '<div data-task-tl="' + esc(taskIdOf(t)) + '"><div class="small faint">' + esc(tr('现读中…')) + '</div></div>' +
    '</div></div></div>';
  el.querySelectorAll('[data-task-cancel]').forEach((btn) => {
    btn.addEventListener('click', () => requestCancel(el, ctx, t));
  });
  el.querySelectorAll('[data-task-continue]').forEach((btn) => {
    btn.addEventListener('click', () => continueTask(ctx, String(btn.getAttribute('data-task-continue') || ''), btn));
  });
  el.querySelectorAll('[data-task-continue-all]').forEach((bulk) => {
    bulk.addEventListener('click', async () => {
      const card = bulk.closest('.card');
      if (!card) return;
      const btns = Array.from(card.querySelectorAll('[data-task-continue]')).filter((b) => !b.disabled);
      bulk.disabled = true;
      const origin = bulk.textContent;
      let ok = 0;
      for (let i = 0; i < btns.length; i += 1) {
        bulk.textContent = tr('重投中 ') + (i + 1) + '/' + btns.length;
        try {
          await continueTask(ctx, String(btns[i].getAttribute('data-task-continue') || ''), btns[i]);
          ok += 1;
        } catch { /* 单条失败不阻断整批 */ }
        await new Promise((res) => setTimeout(res, 120));
      }
      bulk.textContent = tr('已重投 ') + ok + '/' + btns.length;
      setTimeout(() => { bulk.disabled = false; bulk.textContent = origin; }, 2500);
    });
  });
  const tlBox = el.querySelector('[data-task-tl]');
  if (tlBox) hydrateTaskTimeline(tlBox, ctx, taskIdOf(t));
  hydrateTaskRelated(el.querySelector('[data-task-related]'), ctx, t);
}

/* ---------- 关注报告（R-UX-6：attention 排序 + 证据路由 + 循环卡 + 可信度注脚） ---------- */
const SEV_VIEW = { critical: { label: tr('严重'), chip: 'esc' }, high: { label: tr('重要'), chip: 'warn' }, medium: { label: tr('一般'), chip: 'mute' } };
function sevView(sev) { return SEV_VIEW[String(sev || '')] || { label: String(sev || tr('未分级')), chip: 'mute' }; }
function sevRank(sev) { const s = String(sev || ''); return s === 'critical' ? 0 : s === 'high' ? 1 : s === 'medium' ? 2 : 3; }
export function sortAttention(list) { return (list || []).slice().sort((a, b) => sevRank(a && a.severity) - sevRank(b && b.severity)); }

/** 证据 ref → 路由。 */
export function evidenceRoute(ref) {
  const r = String(ref || '').trim();
  if (!r) return '';
  if (r.startsWith('#/')) {
    const segs = r.slice(2).split('/').filter(Boolean);
    if (!segs.length) return '';
    if (segs[0] === 'inbox') return 'inbox';
    if (segs[0] === 'approvals') return 'approvals';
    if (segs[0] === 'tasks') return 'tasks';
    if (['s', 'wf'].includes(segs[0]) && segs.length >= 2) return segs.map((x) => encodeURIComponent(x)).join('/');
    if (['event', 'task', 'session'].includes(segs[0]) && segs.length >= 2) return segs[0] + '/' + encodeURIComponent(segs.slice(1).join('/'));
    if (segs[0] === 'obj' && segs.length >= 4) return segs.map((x) => encodeURIComponent(x)).join('/');
    return '';
  }
  return involvedRoute(r);
}

/* ---------- #119 关注报告行：同因聚合 + 每条可点证据 + 紧凑行 ---------- */

/** 事件名中文化（#118 R-UX-11 词典口径）：主标题中文，原文降为次级徽章。
 *  词典未收录的类型原样显示——不编造译名。 */
export const EVENT_ZH = {
  Escalate: '升级告警',
  ApprovalNeeded: '待审批',
  ApprovalGranted: '已批准',
  Proposal: '提案待批',
  NeedsHuman: '需要人工',
  DocApplied: '文档已生效',
};
export function eventLabelZh(type) {
  const raw = String(type || '');
  return EVENT_ZH[raw] || raw || tr('未命名事件');
}

/** 引号清理（只去首尾成对引号——不漏存储器噪声）。 */
function cleanRef(x) { return String(x == null ? '' : x).replace(/^"+|"+$/g, ''); }

/** ref → 短 hash（FNV-1a 32 位，8 位十六进制）：chip 上 ref/hash 同源可核，不另造标识。 */
export function refHash(ref) {
  let h = 2166136261;
  const s = String(ref || '');
  for (let i = 0; i < s.length; i++) { h ^= s.charCodeAt(i); h = Math.imul(h, 16777619); }
  return (h >>> 0).toString(16).padStart(8, '0');
}

/** 可点证据 chip（data-ref / data-hash 同源；route 只取已判定的真实深链）。 */
function evidenceChip(ev) {
  const ref = String(ev.ref || '');
  const hash = String(ev.hash || refHash(ref));
  return '<span class="chip tiny click att-ev-chip" data-go="' + esc(ev.route) +
    '" data-ref="' + esc(ref) + '" data-hash="' + esc(hash) +
    '" title="' + esc(String(ev.title || tr('点击进入')) + ' · ref=' + ref + ' · hash=' + hash) + '">' +
    esc(ev.label || ref) + '</span>';
}

/** 事件 → 可点证据列表（R-UX-6 §5：无可点证据=不产出；事件 id / involved / run / 会话 / ref）。 */
export function evidenceOfEvent(e) {
  const ev = e && typeof e === 'object' ? e : {};
  const out = [];
  const seen = new Set();
  const add = (ref, label, route, title, hash) => {
    const r = cleanRef(ref);
    if (!r || !route || seen.has(route + '|' + r)) return;
    seen.add(route + '|' + r);
    out.push({ ref: r, label: label || r, route, title: title || tr('点击进入'), hash: cleanRef(hash) });
  };
  const id = cleanRef(ev.eventId != null ? ev.eventId : ev.id);
  if (id) add(id, tr('事件 ') + trunc(id, 12), 'event/' + encodeURIComponent(id), tr('事件详情'), id);

  const ref = cleanRef(ev.ref);
  const rr = evidenceRoute(ref);
  if (rr) add(ref, ref, rr, tr('证据详情'), ev.hash);

  const inv = cleanRef(ev.involved);
  const ir = involvedRoute(inv);
  if (ir) add(inv, inv, ir, tr('查看对象'));

  const wfName = cleanRef(ev.workflow) || (() => {
    const m = /^Workflow\/[^/]+\/(.+)$/.exec(inv);
    return m ? m[1] : '';
  })();
  if (ev.run != null && String(ev.run) !== '') {
    const route = wfName
      ? 'wf/' + encodeURIComponent(wfName) + '/r/' + encodeURIComponent(String(ev.run))
      : 'workflows';
    add(String(ev.run), tr('运行 #') + String(ev.run), route, tr('关联运行'));
  }
  const sess = cleanRef(ev.agentSession || ev.session);
  if (sess) add(sess, tr('会话 ') + trunc(sess, 12), sessionTargetOf(sess), tr('会话详情'));
  return out;
}

/** attention 行 → 可点证据。 */
export function evidenceOfAttention(a) {
  const it = a && typeof a === 'object' ? a : {};
  const out = [];
  const seen = new Set();
  const add = (ref, label, route, title) => {
    const r = cleanRef(ref);
    if (!r || !route || seen.has(route + '|' + r)) return;
    seen.add(route + '|' + r);
    out.push({ ref: r, label: label || r, route, title: title || tr('点击进入'), hash: '' });
  };
  const wf = cleanRef(it.workflow);
  const run = it.run;
  if (run != null && String(run) !== '') {
    const route = wf
      ? 'wf/' + encodeURIComponent(wf) + '/r/' + encodeURIComponent(String(run))
      : 'workflows';
    add(String(run), tr('运行 #') + String(run), route, tr('关联运行'));
  } else if (wf) add(wf, wf, 'wf/' + encodeURIComponent(wf), tr('查看工作流'));

  (Array.isArray(it.evidence) ? it.evidence : []).forEach((raw) => {
    const s = cleanRef(raw);
    const route = evidenceRoute(s) || involvedRoute(s.split('=').pop().trim());
    if (route) add(s, trunc(s, 24), route, tr('证据详情'));
  });
  return out;
}

/** 一句人话说明（摘要优先；缺席时按类型/involved 组装，不写实现腔）。 */
function eventSentence(e, group) {
  const ev = e && typeof e === 'object' ? e : {};
  const type = String(ev.type || '');
  const inv = cleanRef(ev.involved);
  const summary = cleanRef(ev.summary || ev.message);
  const count = group && Number(group.count) > 1 ? Number(group.count) : 1;
  if (summary) return trunc(summary, 72);
  if (type === 'Escalate') {
    return (count > 1 ? tr('同因升级告警 ') + count + tr(' 条：') : tr('升级告警：')) +
      (inv || tr('系统')) + tr(' 触发人工介入，需要看一下。');
  }
  if (type === 'ApprovalNeeded') return tr('有审批请求待处理') + (inv ? tr('：') + inv : '') + tr('。');
  return tr('发生 ') + eventLabelZh(type || tr('事件')) + (inv ? tr('：') + inv : '') + tr('。');
}

function attentionSentence(a) {
  const it = a && typeof a === 'object' ? a : {};
  if (cleanRef(it.why)) return trunc(cleanRef(it.why), 72);
  const wf = cleanRef(it.workflow);
  const run = it.run;
  const phase = cleanRef(it.phase);
  if (wf && run != null && String(run) !== '') {
    return tr('工作流 ') + wf + tr(' 的运行 #') + String(run) +
      tr(' 在 ') + (phase || tr('执行中')) + tr(' 停留过久，需要看一下。');
  }
  if (cleanRef(it.title)) return trunc(cleanRef(it.title), 72);
  return tr('有事项需要你关注。');
}

function severityOfEvent(e, group) {
  const lv = String((group && group.level) || (e && e.level) || '');
  if (lv === 'critical' || lv === 'fatal') return 'critical';
  if (lv === 'error' || String((e && e.type) || (group && group.type) || '') === 'Escalate') return 'high';
  return 'medium';
}

/** 事件 → 报告行（同因折叠：复用事件流 groupEventRows；无证据行剔除并计数）。 */
export function reportRowsFromEvents(events) {
  const groups = groupEventRows(events || []);
  const rows = [];
  groups.forEach((g) => {
    const latest = g.latest || g.events[0];
    const evidence = evidenceOfEvent(latest);
    if (!evidence.length) return; // R-UX-6 §5：无可点证据不得显示
    const members = (g.events || []).map((e) => ({
      id: String(e && (e.eventId != null ? e.eventId : (e.id != null ? e.id : ''))),
      why: eventSentence(e, null),
      timeRef: e && (e.ts || e.at || e.time),
      evidence: evidenceOfEvent(e),
    })).filter((m) => m.evidence.length);
    rows.push({
      key: String(g.key), type: String(g.type || ''),
      label: eventLabelZh(g.type), badge: EVENT_ZH[g.type] ? String(g.type) : '',
      severity: severityOfEvent(latest, g), count: Math.max(1, g.count),
      why: eventSentence(latest, g), timeRef: latest && (latest.ts || latest.at || latest.time),
      evidence, members, cause: cleanRef(g.reason) || cleanRef(g.involved),
    });
  });
  return disambiguateRows(rows);
}

/** attention 项 → 报告行（逐条；同样受可点证据硬线约束）。 */
export function reportRowsFromAttention(items) {
  const rows = [];
  (Array.isArray(items) ? items : []).forEach((a) => {
    const it = a && typeof a === 'object' ? a : {};
    const evidence = evidenceOfAttention(it);
    if (!evidence.length) return; // R-UX-6 §5
    const type = String(it.type || '');
    const label = cleanRef(it.title) || eventLabelZh(type) || tr('关注项');
    rows.push({
      key: String(it.id || it.key || (type + '|' + it.workflow + '|' + it.run)),
      type, label, badge: EVENT_ZH[type] ? type : (type && label !== type ? type : ''),
      severity: String(it.severity || severityOfEvent(it, null)), count: 1,
      why: attentionSentence(it), timeRef: it.ts || it.at || it.time,
      evidence, members: [], cause: cleanRef(it.workflow),
    });
  });
  return disambiguateRows(rows);
}

/** 首屏零重复标题：同名行补一条因由后缀（同因已折叠，剩余同名必不同因）。 */
function disambiguateRows(rows) {
  const counts = new Map();
  rows.forEach((r) => counts.set(r.label, (counts.get(r.label) || 0) + 1));
  rows.forEach((r) => {
    if ((counts.get(r.label) || 0) > 1 && r.cause) r.titleSuffix = ' · ' + r.cause;
  });
  return rows.sort((a, b) => sevRank(a && a.severity) - sevRank(b && b.severity));
}

/** 单条紧凑行（56px 级）：中文主标题 + Escalate 次级徽章 + 计数 + 一句人话 + 可点证据 + 时间。
 *  同因多行折在 details 内，点开看成员——成员同样带可点证据。 */
export function reportRowHtml(row) {
  if (!row) return '';
  const sev = sevView(row.severity);
  const evs = (row.evidence || []).map(evidenceChip).join(' ');
  const members = (row.members || []).length > 1
    ? '<details class="att-members"><summary>' + esc(tr('查看成员 ')) + row.count + esc(tr(' 条')) + '</summary>' +
      (row.members || []).map((m) => reportRowHtml({
        severity: row.severity, label: row.label, badge: row.badge, count: 1,
        why: m.why, evidence: m.evidence, timeRef: m.timeRef, members: [],
      })).join('') + '</details>'
    : '';
  return '<div class="att-row sev-' + esc(String(row.severity || 'unknown')) + '">' +
    '<span class="w-ev-dot" data-level="' + esc(String((row.level || (row.severity === 'critical' ? 'critical' : 'error')))) + '"></span>' +
    '<div class="att-row-main">' +
    '<div class="att-row-title">' + chip(sev.label, sev.chip) +
    '<b>' + esc(String(row.label || tr('未命名关注项')) + String(row.titleSuffix || '')) + '</b>' +
    (row.badge ? chip(row.badge, 'mute') : '') +
    (Number(row.count) > 1 ? '<span class="w-ev-count mono">×' + Number(row.count) + '</span>' : '') +
    '</div>' +
    '<div class="att-row-sub"><span>' + esc(String(row.why || tr('需要关注。'))) + '</span>' +
    (evs ? '<span class="att-row-ev">' + evs + '</span>' : '') + '</div>' +
    members + '</div>' +
    '<span class="att-row-time">' + timeHtml(row.timeRef) + '</span>' +
    '</div>';
}

export function reportRowsHtml(rows) {
  return (Array.isArray(rows) ? rows : []).map(reportRowHtml).join('');
}

/** 数据可信度注脚（generatedBy/window/missing——缺席数据显式标注）。 */
export function reportFooter(body) {
  const b = body || {};
  const dq = b.dataQuality || {};
  const missing = dq.missing;
  const missText = Array.isArray(missing) ? missing.map((m) => String(m)).join('、') : String(missing || '');
  const gb = String(b.generatedBy || '');
  const gbLabel = gb === 'llm' ? tr('智能归纳') : gb === 'rules' ? tr('基础汇总') : (gb || tr('生成方式未注明'));
  return tr('<div class="report-foot small faint">报告说明：') + esc(gbLabel) +
    tr(' · 检查范围 ') + esc(String(b.scope || 'global')) +
    (b.asOf ? tr(' · 截至 ') + esc(String(b.asOf)) : '') +
    (missText ? tr(' · 缺席数据：') + esc(missText) : '') +
    tr(' · 报告为派生视图可随时重建，不落对象账。</div>');
}

/** R-UX-6.4「已检查、正常」区（clear）：逐条列出已核对项 + 检查范围（facts）；
 * 即使列表为空也说明范围/降级——沉默不得代替结论。纯函数，h7 测试直测。 */
export function reportClearHtml(body) {
  const b = body && typeof body === 'object' ? body : {};
  const rows = Array.isArray(b.clear) ? b.clear : [];
  const f = b.dataQuality && typeof b.dataQuality === 'object' && b.dataQuality.facts && typeof b.dataQuality.facts === 'object'
    ? b.dataQuality.facts : (b.facts && typeof b.facts === 'object' ? b.facts : {});
  const numeric = (k) => (Number(f[k]) > 0 ? Number(f[k]) : 0);
  const parts = [
    tr('系统 ') + numeric('systems'), tr(' 个'),
    tr(' · 实例 ') + numeric('instances'), tr(' 个'),
    tr(' · 运行 ') + numeric('runs'), tr(' 次'),
    tr(' · 待处理 ') + numeric('approvalsPending'), tr(' 项'),
    tr(' · 错误事件 ') + numeric('errors'), tr(' 条'),
  ].join('');
  const scope = parts + tr('（范围 ') + esc(String(b.scope || 'global')) + tr('）。');
  const notes = rows.map((r) => {
    const x = r && typeof r === 'object' ? r : {};
    const note = String(x.note || '');
    return note ? '<div class="mini-row"><span class="w-ev-dot" data-level="clear"></span><div class="mr-main">' +
      '<div class="small">' + esc(note) + '</div></div></div>' : '';
  }).filter(Boolean).join('');
  const missing = Array.isArray(f.missing) ? f.missing : (Array.isArray(b.dataQuality && b.dataQuality.missing) ? b.dataQuality.missing : []);
  const degraded = missing.length ? '<div class="small faint">' + esc(tr('部分数据未取到：') + missing.map(String).join('、') +
    tr('——下面的「正常」只覆盖已取到的部分。')) + '</div>' : '';
  const empty = notes ? '' : '<div class="small faint">' + esc(tr('本次没有已核对通过的记录（没有记录不等于通过）。')) + '</div>';
  return '<section class="card" style="margin-top:12px"><div class="card-h"><span class="h-title">' +
    esc(tr('已检查、正常')) + '</span><span class="h-right">' + chip(String(rows.length) + tr(' 项'), 'ok') +
    '</span></div><div class="card-b">' + degraded +
    '<div class="small faint" style="margin-bottom:6px">' + esc(tr('检查范围：') + scope) + '</div>' +
    notes + empty + '</div></section>';
}

/** 报告屏（#119：同因聚合 + 可点证据硬线 + 紧凑行 + 中文事件名）。 */
function reportScreen(el, ctx) {
  const st = ctx.store;
  const attItems = st.attention();
  let rows;
  let source = [];
  let degradedNote = '';
  if (attItems.length) {
    rows = reportRowsFromAttention(attItems);
    source = attItems;
    if (!rows.length) degradedNote = tr('<div class="small faint" style="margin-bottom:10px">关注项无可点证据，未显示——有可点证据才列入。</div>');
  } else {
    source = st.events().filter((e) => e && (e.type === 'ApprovalNeeded' || e.type === 'Escalate'));
    rows = reportRowsFromEvents(source);
    if (!source.length) degradedNote = tr('<div class="small faint" style="margin-bottom:10px">当前没有需要你关注的事项。</div>');
    else degradedNote = tr('<div class="small faint" style="margin-bottom:10px">以下事项来自最近事件。</div>');
  }

  // 无可点证据被剔除的量显式记账（沉默不等于全部显示——R-UX-6 §5）。
  const total = source.reduce((n, x) => n + Math.max(1, Number((x && x.count) || 0) || 0, Number((x && x.deduped) || 0) + 1), 0);
  const shown = rows.reduce((n, r) => n + (Number(r.count) || 1), 0);
  const hidden = Math.max(0, total - shown);
  const hiddenNote = hidden ? '<div class="att-hidden small faint">' + hidden + tr(' 条事项因无可点证据未显示。') + '</div>' : '';

  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('关注报告'), tr('需要你关注的系统动态：按轻重排序，证据可查'), chipGo(tr('任务中心'), 'tasks', 'mute', false)) +
    degradedNote + hiddenNote +
    '<div data-loop-box="pending"></div>' +
    (rows.length
      ? '<div class="att-rows">' + reportRowsHtml(rows) + '</div>'
      : emptyBox(tr('本窗口无关注项'), tr('当前没有需要关注的风险项。'))) +
    reportClearHtml(st.get('attention')) +
    reportFooter(st.get('attention') && st.get('attention').dataQuality) +
    '</div>';
  // 循环卡注水（复用 welcome 的现读通路——data-loop-box 同槽位约定）
  hydrateLoop(el, ctx);
}

export function render(el, ctx) {
  if (ctx.params && ctx.params.id != null && ctx.params.id !== '') taskDetailScreen(el, ctx, String(ctx.params.id));
  else tasksScreen(el, ctx);
}
export function renderReport(el, ctx) { reportScreen(el, ctx); }
