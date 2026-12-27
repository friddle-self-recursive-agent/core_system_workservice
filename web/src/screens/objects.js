import { actionBar } from '../ui/kit.js';
import { bindObjectReferences } from './design-relations.js';
import { mountProviderHealth, mountConnectorHealth } from './provider-health.js';
import { mountProviderWork } from './provider-work.js';
import { documentRefRenderer } from '../render/document-refs.js';
export { documentRefRenderer };
import { filterBar, filterSearch, filterSelect } from '../render/list-filters.js';
import { bindDocPaneToc } from './docs-pane.js';
/* objects.js —— 通用对象工作台（R-UX-10 2026-11-28 内容优先：内容 → 相关任务与会话 →
 * 标签 / 适用规则 → 操作；scheme=按钮弹窗按需——人不主动看 scheme，需要修改时才看，修改主通路=对话）。
 * 语义移植旧 console-obj.js（代码全部重写为 ESM+库）。缺片显式「无」不装假（诚实空态形态）。
 * 单一真相：对象枚举/kinds=快照（store）；对象正文=docCache(rv 缓存)+api.object 现读。
 * 规则命中=确定性纯函数 rulesFor()（tag/kind/scope/正文引用四路——命中来源显式标注；
 * 零命中=「无适用规则」诚实空态；规则索引缺席=降级形态）。
 * 安全红线：一切动态文本 esc/或经 md 渲染管线；零原文直插。 */

import { draftEvidence, showModeSources } from './policy-sources.js';
import { esc, trunc } from '../core/format.js';
import { listPagerHtml, listQuery, listRoute, listStateOf } from '../core/paged-list.js';
import { bindDesignFacet } from './design-facet.js';
import { designSection, showDesign, sourceSection, bindSource, recordSection } from './object-sections.js';
import { chip, chipGo, kv, emptyBox, screenHead, kindBadge, objRoute, objectBrowseRoute, docRoute, repoLinkChip, tagRoute, sessionTargetOf } from '../render/chips.js';
export { sessionTargetOf }; // #16 会话形态路由共享入口（tasks.js 同口径，避免跨屏 import 偏序）
import { loadYaml, renderMarkdown, rawDisclosure, splitFrontmatter, yamlTextView, yamlToCards, dumpYaml } from '../render/md.js';
import { paintMetaHeader, isGitAddressedRef } from '../render/meta-header.js';
import { htmlModal, confirmModal, toast } from './modal.js';
import { editEntryAction, wireChatEditEntry } from './settings-scheme-view.js';
import { chatFaces } from '../core/core-faces.js';
import { openDocChat, extractYamlBlock, extractDocBlock, buildEditPrompt, buildDocEditPrompt, transcriptRows, rowsHtmlOf as chatRowsHtml } from './doc-chat.js';
import { diffLines, renderDiff, hunksOf } from '../render/diff.js';
import { t as tr } from '../core/i18n.js';
import { bindDesignPreview } from './design-preview.js';
import { mountObjectReport } from '../render/object-report-view.js';
import { fieldsShell, mountFields } from './object-fields.js';
import { openDeclarationDialog } from './object-apply-dialog.js';
import { isLayeredDocument, objectDocumentHtml, objectDocumentOf, objectTitleOf } from './object-document.js';
import { workspaceHeading } from './workspace-heading.js';
import { mountSchemeEditor } from './scheme-text.js';
import { bindObjectHistory } from './object-history.js';
import { copyLinkBtn } from '../core/trace.js';
// #161 scope 跨屏同源视图态（#156 objlist / #161 tree 共用同一筛选值）。
import { sharedScopeOf, setSharedScope } from '../core/scope-state.js';
// #75 分类过滤复用 tags.js 的 scheme docTypes.category 投影（纯函数、前端零硬编码名单）。
// tags.js 反向 import 本文件纯函数（tagVocabFromKinds/serviceOfRef/filterObjectRefs）——
// 双方顶层只声明函数/常量、无互调，ESM 循环引用在实例化阶段即可解析。
import { schemeCategories, filterByCategory, loadSchemeProjection } from './tags.js';
// #188 文字简介（YAML 上方——运行时 LLM 生成、rv 缓存、Apply 尾失效；生成通路/缓存/降级都在 objsum.js 单点）。
import { ensureBrief, briefStateHtml, isYamlBriefEligible, invalidateBrief } from './objsum.js';
// #250：Provider 抽屉 kind 分支 + network 字段（与网络配置页共用同一 YAML 组装）。
import { networkProviderYaml, listOf as netListOf } from './network-config.js';
/* 2026-12-03 用户令：Provider 对象页要展示 ref（出边+入边）。 */
import { outRefsOf, inRefsOf, providerRefsHtml } from './provider-refs.js';
import { openRefDetail } from './ref-detail.js';
import { applyWithDraftSupersede } from '../core/draft-apply.js';
import { workloadRef } from './incident-evidence.js';
import { renderWorkloadHistory } from './workload-history.js';
import { renderArchivedWorkflow } from './archived-workflow.js';
/* #456 agent 权限模式四态展示卡（Agent 对象详情页——surface=ui，permission.md 规则 6）。 */
import { permissionCardHtml } from './agent-permission.js';
import { agentOverviewHtml, bindAgentOverview } from './agent-overview.js';
/* #316：通用新建/确认闸单点在 objects-create-gate.js（R-ENG-7 拆分——新建分类/骨架/
 * apply 载荷/确认词/错误形态全部单源；本文件消费并 re-export 既有测试契约形态）。 */
import {
  applyPayloadOf, objectSkeleton, buildCreatePrompt, createDraftOf, createPreviewHtml,
  objectCreateChatHtml, openObjectCreate, openObjectCreateChat, openDocCreateModal as gateOpenDocCreateModal,
  isDesignFirstKind, designDocDefaultFor, designDocRouteOf, applyAckBodyHtml, readApplyAckOf,
} from './objects-create-gate.js';
/* #387：Workflow 对象页「编辑设计」按钮 + YAML 全文卡收敛为定义页指针（单源见 wf-design-edit.js）。 */
import {
  wfDesignEditBtnHtml, wfDesignGateChipHtml, wfObjectYamlNoticeHtml, bindWfDesignEdit,
} from './wf-design-edit.js';
export {
  applyPayloadOf, objectSkeleton, buildCreatePrompt, createDraftOf, createPreviewHtml,
  objectCreateChatHtml, openObjectCreate, openObjectCreateChat,
};
/* #123 对话入口经 applyPayloadOf 写 apply：调用形态 applyPayloadOf({ ...m, rv: 0 }, …, preAckOf(node))
 * 单源在 objects-create-gate.js openObjectCreateChat——本文件 re-export 保既有 import 契约。 */

/** #114 共享新建弹窗（实现单源在 objects-create-gate.js——形态 wrapper 保跨屏 import 契约）。 */
export function openDocCreateModal(rootEl, ctx, onCreated) {
  return gateOpenDocCreateModal(rootEl, ctx, onCreated);
}

/* #304：scheme 可调字段独立页退役——白名单键元信息表与 #277 设计覆盖盘点迁入对象编辑器侧栏。 */
import { schemeTunableMetaHtml } from './scheme-tunable.js';
import { bindSchemeCoverage } from './design-facet.js';
import { isRawSessionLogObject, renderSessionLogScreen } from './session-log-view.js';
/* #358：report-archive 归档产物在对象工作台也走只读人读视图（禁 Apply/改判/编辑族 UI）。 */
import { isReportArchiveObject, renderReportArchiveScreen } from './report-archive-view.js';

/* ---------- 相关任务与会话（#16 五处断链修复：数据全在，匹配规则断裂） ----------
 * 确定性纯函数（机械直测），按优先级多路命中：
 *   ① spec.agent == objKey（最强关联字段——此前被 taskRow 投影丢弃）
 *   ② ownerRefs 反查 / 任务键 agentSession hint（<scope>/<task>——非 sessionId 形态）
 *   ③ 事件 involved == objKey 反查（involved 锚被涉对象，执行者不在其中——并查 run.agent）
 *   ④ Agent.status.currentSession → 会话卡（读对象自身 status）
 *   ⑤ 文本兜底（spec.title/summary/source/sourceRef 已回投——此前全 undefined）。
 * 零编造——不在册=诚实空态；sessionId 形态判别决定 chip 路由（hint 链任务、真会话链 session）。 */

/** 任务键 hint（非 session-* 且含 /）提及 objKey——大小写不敏感，整串/末段双口径。 */
function taskHintMentions(sess, low) {
  const s = String(sess || '').trim().toLowerCase();
  if (!s || s.length < 4 || !s.includes('/') || /^session[-_]/i.test(s)) return false;
  return s === low || s.endsWith('/' + low) || s.includes(low);
}

/** 相关任务行匹配（纯函数）：五路命中任一即入列；行=可点任务 + 按形态路由的会话/任务 chip。 */
export function relatedTasksOf(name, tasks) {
  const n = String(name || '').trim();
  if (!n) return [];
  const low = n.toLowerCase();
  const out = [];
  (tasks || []).forEach((t) => {
    if (!t) return;
    const spec = t.spec || {};
    const st = t.status || t; // 嵌套缺席=扁平行兜底
    const id = (t.scope || 'global') + '/' + String(t.name || '');
    const sess = String(st.agentSession || st.sessionId || '').trim();
    const isSelf = String(t.name || '') === n;
    const agent = String(spec.agent || t.agent || '').trim().toLowerCase();
    const owners = (spec.ownerRefs || t.ownerRefs || []).map((x) => String(x || '').trim().toLowerCase());
    // ① spec.agent 精确（最强关联字段）
    const byAgent = !!agent && agent === low;
    // ② ownerRefs / 任务键 agentSession hint
    const byOwner = owners.some((r) => r === low || r.endsWith('/' + low));
    const byHint = taskHintMentions(sess, low);
    // ⑤ 文本兜底（spec 四字段回投后 hay 恢复完整）
    const hay = [t.name, spec.title, spec.summary, spec.source, spec.sourceRef, t.title]
      .map((x) => String(x || '').toLowerCase()).join(' \n');
    const byText = !isSelf && low.length >= 4 && hay.includes(low);
    if (!isSelf && !byAgent && !byOwner && !byHint && !byText) return;
    out.push({
      id, self: isSelf,
      title: String(spec.title || t.title || t.name || id),
      phase: String(st.phase || ''),
      agent: String(spec.agent || t.agent || ''),
      session: sess,
      lastAction: String(st.lastAction || ''),
    });
  });
  return out.sort((a, b) => (b.self ? 1 : 0) - (a.self ? 1 : 0)).slice(0, 8);
}

/** 相关 run 行匹配（纯函数）：#16 ③ involved 被涉对象 ∪ agent 执行者（执行者形态此前缺席）。 */
export function relatedRunsOf(name, runs) {
  const n = String(name || '').toLowerCase();
  if (!n || n.length < 4) return [];
  return (runs || []).filter((r) => {
    if (!r) return false;
    const a = String(r.agent || '').trim().toLowerCase();
    if (a && (a === n || a.endsWith('/' + n))) return true; // 执行者（与 involved 正交）
    return String(r.involved || '').toLowerCase().includes(n); // 被涉对象
  }).slice(0, 8).map((r) => ({
    workflow: String((r && (r.workflow || r.name)) || ''),
    run: r && (r.run != null ? r.run : (r.no != null ? r.no : '')),
    phase: String((r && r.phase) || ''),
    status: String((r && r.status) || ''),
  }));
}

/** 相关事件行匹配（纯函数）：#16 ③ 事件 involved==objKey 反查（实测 2 条——run 侧无执行者时兜底）。 */
export function relatedEventsOf(name, events) {
  const n = String(name || '').toLowerCase();
  if (!n || n.length < 4) return [];
  return (events || []).filter((e) => {
    if (!e) return false;
    const inv = String(e.involved || '').toLowerCase();
    const who = String(e.agent || e.owner || '').trim().toLowerCase();
    return inv.includes(n) || (!!who && (who === n || who.endsWith('/' + n)));
  }).slice(0, 8).map((e) => ({
    type: String(e.type || ''),
    eventId: String(e.eventId || e.id || ''),
    at: String(e.ts || e.at || ''),
  }));
}

/** 对象自身 status.currentSession.id（#16 ④——Agent 执行体挂着真实 session id，此前会话卡不读对象自身）。 */
export function currentSessionOf(content) {
  let src = String(content || '');
  if (!src.trim()) return '';
  if (src.startsWith('---')) {
    const end = src.indexOf('\n---', 3);
    if (end > 3) src = src.slice(3, end);
  }
  const d = loadYaml(src);
  const cur = (d && d.status && d.status.currentSession) || (d && d.currentSession);
  if (!cur) return '';
  const id = typeof cur === 'string' ? cur : (cur.id || cur.sessionId || cur.session || '');
  return String(id || '').trim();
}

/* ---------- #17 CRUD 纯逻辑（node 直测：骨架/保存载荷/删除二次确认形态） ---------- */


/** 删除二次确认：输入名与对象名逐字相等才放行（大小写/空白不猜）。 */
export function deleteNameMatches(typed, name) {
  return String(typed == null ? '' : typed).trim() === String(name == null ? '' : name);
}

/** #185 删除影响面（Workflow 特化护栏）：run 反查 + scheme dispatch 引用警示（警示不硬拦）。
 * 只读既有投影（store.runs / schemeProjection / store.get('scheme') / dispatches），
 * 任一缺席=空值/known=false 诚实降级，零编造。 */
export function workflowDeleteImpactOf(ref, ctx) {
  const name = String((ref && ref.name) || '');
  const store = ctx && ctx.store;
  const runs = (store && typeof store.runs === 'function' ? store.runs() : [])
    .filter((r) => r && String(r.workflow || r.name || '') === name);
  const active = runs.filter((r) => {
    const st = String((r && (r.status || r.state)) || '').toLowerCase();
    return st === 'running' || st === 'suspended';
  });
  const scheme = (ctx && ctx.schemeProjection)
    || (store && typeof store.get === 'function' ? store.get('scheme') : null);
  const rules = [];
  let schemeKnown = false;
  const collect = (rows) => {
    if (!Array.isArray(rows)) return;
    schemeKnown = true;
    rows.forEach((row) => { if (row && typeof row === 'object') rules.push(row); });
  };
  if (scheme && typeof scheme === 'object') {
    collect(scheme.dispatch);
    collect(scheme.spec && scheme.spec.dispatch);
  }
  if (store && typeof store.get === 'function') {
    const ds = store.get('dispatches');
    collect(ds && ds.dispatches);
  }
  const dispatchRefs = Array.from(new Set(rules.filter((row) => JSON.stringify(row).includes(name)).map((row) =>
    [row.on, row.for, row.dispatch || row.route || row.to].filter(Boolean).map(String).join(' · ')).filter(Boolean))).slice(0, 5);
  return { runCount: runs.length, activeCount: active.length, dispatchRefs, schemeKnown };
}

/** #185 删除前补读 scheme 投影（对象屏首次进屏未载投影时，确保 dispatch 引用核对真实而非空口）。 */
async function workflowDeleteImpactNow(ref, ctx) {
  let im = workflowDeleteImpactOf(ref, ctx);
  if (!im.schemeKnown && ctx && ctx.api && typeof loadSchemeProjection === 'function') {
    try {
      const proj = await loadSchemeProjection(ctx.api);
      if (proj) im = workflowDeleteImpactOf(ref, Object.assign({}, ctx, { schemeProjection: proj }));
    } catch { /* 投影读失败=保持「未读到」诚实形态 */ }
  }
  return im;
}

/** #185 删除影响面 HTML（确认弹层正文——在途 run/路由指向逐条展示；非 Workflow=空串）。 */
export function workflowDeleteNoticeHtml(ref, impact) {
  if (!ref || String(ref.kind || '') !== 'Workflow') return '';
  const im = impact || {};
  const lines = [tr('该 workflow 现有 ') + Number(im.runCount || 0) + tr(' 条运行记录') +
    (Number(im.activeCount) > 0
      ? tr('，其中 ') + Number(im.activeCount) + tr(' 条在途（running/suspended）——建议先停用并等待收尾。')
      : tr('（无在途运行）。'))];
  if (Array.isArray(im.dispatchRefs) && im.dispatchRefs.length) {
    lines.push(tr('scheme 仍有路由指向：') + im.dispatchRefs.join('；') + tr('——删除后这些入口会落到空对象（警示，不硬拦）。'));
  } else if (im.schemeKnown) {
    lines.push(tr('scheme dispatch 表当前未指向该 workflow。'));
  } else {
    lines.push(tr('scheme 投影未读到——本次未能核对 dispatch 引用；删除仍由后端校验。'));
  }
  return '<div class="small faint kx-margin-top-8px kx-line-height-1-6">' + lines.map((x) => esc(x)).join('<br/>') + '</div>';
}

/** #185 写面同门：snapshot.writeGate 缺席（旧快照）=不假置灰，后端 405 兜底。 */
function objWriteOpenOf(ctx) {
  const wg = ctx && ctx.store && typeof ctx.store.writeGate === 'function' ? ctx.store.writeGate() : null;
  return !wg || wg.open !== false;
}

/** #185 删除按钮（danger 形；写面关断=置灰 + title 注记，与后端 405 同源形态）。 */
export function objDeleteAction(ref, ctx) {
  if (ref.builtin) return {
    label: '版本与还原', route: 'builtins?ref=' + encodeURIComponent([ref.kind, ref.scope, ref.name].join('/')), more: true,
  };
  const open = objWriteOpenOf(ctx);
  const title = open
    ? tr('删除本对象（需输入对象名二次确认）')
    : tr('写面关断（--allow-apply 未开启）——删除不可用（与后端 405 同源）。');
  return { label: '删除', variant: 'danger', attrs: 'data-obj-delete' + (open ? '' : ' disabled'), title };
}


/* ---------- H7 人工评分（humanScore 0–100；显式 0 分与未评分严格区分） ---------- */

/** 正文元数据区拆分（md frontmatter / 纯 yaml 双形态；返回 head/region/tail 三轮拼接无损）。 */
function frontRegionOf(content) {
  const s = String(content == null ? '' : content).replace(/\r\n/g, '\n');
  if (s.startsWith('---')) {
    const end = s.indexOf('\n---', 3);
    if (end > 3) return { head: '---\n', region: s.slice(4, end), tail: s.slice(end) };
  }
  return { head: '', region: s, tail: '' };
}

/** 读正文里的显式评分；缺席/越界= null（不把 0 谎称未评分，也不把坏值谎称有效分）。 */
export function humanScoreOf(content) {
  const { region } = frontRegionOf(content);
  const lines = region.split('\n');
  for (let i = lines.length - 1; i >= 0; i--) {
    const m = /^\s*(?:humanScore|human_score)\s*:\s*"?(\d+)"?\s*(?:#.*)?$/.exec(lines[i]);
    if (m) {
      const v = Number(m[1]);
      return v >= 0 && v <= 100 ? v : null;
    }
  }
  return null;
}

/** 幂等补丁：只写评分键与人话注释，不写回合成分（合成为读侧派生，二次读不漂移）。 */
export function humanScorePatchOf(content, score, note) {
  const n = Number(score);
  if (!Number.isInteger(n) || n < 0 || n > 100) return null;
  const { head, region, tail } = frontRegionOf(content);
  const kept = region.split('\n').filter((ln) =>
    !/^\s*(?:humanScore|human_score)\s*:/.test(ln) && !/^\s*#\s*人工评分：/.test(ln));
  const c = String(note == null ? '' : note).trim().replace(/[\r\n]+/g, ' ');
  if (c) kept.unshift('# 人工评分：' + c);
  kept.unshift('humanScore: ' + n);
  return head + kept.join('\n') + tail;
}

/* ---------- M22 设计追踪（GET /v1/trace/{kind}/{scope}/{name} 的前端消费） ---------- */

/** 追踪请求路径（scope 允许多段，逐段编码；不把整段 scope 编成一个路径段）。 */
export function traceApiPathOf(ref) {
  const o = ref || {};
  const scope = String(o.scope || 'global').split('/').filter(Boolean);
  return 'v1/trace/' + [String(o.kind || ''), ...scope, String(o.name || '')].map(encodeURIComponent).join('/');
}

/** 追踪行归一化。 */
export function traceRowsOf(report) {
  const d = report && typeof report === 'object' ? report : {};
  const groups = [
    ['implements', tr('本内容承接的设计')],
    ['implemented_by', tr('实现本内容的内容')],
    ['verified_by', tr('验证本内容的内容')],
  ];
  const out = [];
  groups.forEach(([key, label]) => {
    const rows = Array.isArray(d[key]) ? d[key] : [];
    rows.forEach((e) => {
      const x = e && typeof e === 'object' ? e : {};
      const doc = String(x.doc || '');
      out.push({
        group: key, label, doc,
        sections: Array.isArray(x.sections) ? x.sections.slice(0, 8).map(String) : [],
        rev: String(x.designRev || ''),
        stale: !!x.stale, resolved: !!x.resolved,
      });
    });
  });
  return out;
}

/** 追踪文档键 → 对象工作台路由（三段键可点；路径形态不猜，落地纯 chip）。 */
export function traceDocRoute(doc) {
  const parts = String(doc || '').split('/');
  if (parts.length !== 3 || !parts[0] || !parts[1] || !parts[2]) return '';
  if (!/^[A-Z]/.test(parts[0]) || /\.(md|yaml|json)$/i.test(parts[2])) return ''; // 路径形态不猜路由
  return objRoute(parts[0], parts[1], parts[2]);
}

/** 追踪卡（纯 HTML）；stale=设计已更新需复核、resolved=false=指向内容未登记。 */
export function tracePanelHtml(report, state) {
  const rows = traceRowsOf(report);
  const st = String((state && state.text) || '');
  const body = rows.length
    ? rows.map((x) => {
      const route = traceDocRoute(x.doc);
      const link = route
        ? chipGo(x.doc, route, 'mute', true, tr('打开这个内容'))
        : chip(x.doc || tr('未声明目标'), 'mute');
      const badge = x.stale ? chip(tr('原设计已更新，需复核'), 'warn')
        : (x.resolved ? chip(tr('已登记'), 'ok') : chip(tr('指向的内容未登记'), 'warn'));
      const sec = x.sections.length ? '<div class="mr-sub small">' + esc(tr('相关章节：') + x.sections.join('、')) + '</div>' : '';
      const rev = x.rev ? ' <span class="mono faint">' + esc(tr('对齐版本 ') + x.rev) + '</span>' : '';
      return '<div class="mini-row"><div class="mr-main"><div><span class="small faint">' + esc(x.label) +
        '</span> · ' + link + ' ' + badge + rev + '</div>' + sec + '</div></div>';
    }).join('')
    : '';
  return recordSection(tr('设计追踪'), st ? '' : rows.length + tr(' 条'), body,
    { empty: st || (!rows.length && tr('没有登记设计对应关系')) });
}

/* ---------- R-TYPE-4 上游链（scheme v2.1 P1：GET /v1/docchain/{kind} 的前端消费） ----------
 * 「上游链」区块：按 role 标签列出 bundle 五上游文档（concept/define/scheme_doc/validate/
 * template），每项可点开（复用 ref-detail 弹窗通路——#10 反例：点击必须能真正打开，
 * 在场链由 API 预载 content 兜底）；断裂项显式红字「链断裂：<指针名> 查无对象」，不静默。
 * 指针缺席=未声明（≠断裂，灰字如实投影）；无 bundle（404）时投影五个未声明指针。 */

/** 链行归一化（纯函数，node 直测）。 */
export function chainRowsOf(report) {
  const d = report && typeof report === 'object' ? report : {};
  const labels = {
    concept: tr('概念'), define: tr('定义'), scheme_doc: tr('设计文档'),
    validate: tr('校验'), template: tr('模板'),
  };
  const rows = Array.isArray(d.links) ? d.links : [];
  return rows.map((l, i) => {
    const x = l && typeof l === 'object' ? l : {};
    const role = String(x.role || '');
    return {
      i, role, label: labels[role] || role || '?',
      field: String(x.field || ''), pointer: String(x.pointer || ''),
      declared: !!x.declared, present: !!x.present, broken: !!x.broken,
      target: String(x.target || ''), note: String(x.note || ''),
      content: x.content == null ? '' : String(x.content),
      truncated: !!x.contentTruncated,
    };
  });
}

/** 上游链卡（纯 HTML，node 直测）：断裂红字不静默；在场链「打开」可点。 */
export function chainPanelHtml(report) {
  const missingBundle = !Array.isArray(report?.links) || report.links.length === 0;
  const rows = chainRowsOf(missingBundle ? { links: [
    { role: 'concept', field: 'conceptRef' },
    { role: 'define', field: 'defineRef' },
    { role: 'scheme_doc', field: 'docRef' },
    { role: 'validate', field: 'validateRef' },
    { role: 'template', field: 'templateRef' },
  ] } : report);
  const declaredCount = rows.filter((r) => r.declared).length;
  const body = rows.map((x) => {
    if (!x.declared) {
      return '<div class="mini-row" data-chain-row="' + esc(x.role) + '"><div class="mr-main"><div><span class="small faint">' + esc(x.label) +
        '</span> · <span class="small faint">' + esc(tr('未声明') + (x.field ? '：' + x.field : '')) + '</span></div></div></div>';
    }
    const badge = x.broken
      ? '<span class="chain-broken kx-color-var-bad-d33 kx-font-weight-600">' +
        esc(tr('链断裂：') + x.field + tr(' 查无对象')) + '</span>'
      : (x.present
        ? chip(tr('已登记'), 'ok') + (x.content
          ? '<button type="button" class="btn btn-ghost sm" data-chain-open="' + x.i + '" title="' +
            esc(tr('点开这份上游文档')) + '">' + esc(tr('打开')) + '</button>'
          : '')
        : chip(tr('判不了（' + tr('目标格式无法解析或缺少根目录') + '）'), 'mute'));
    const ptr = '<span class="mono small faint">' + esc(trunc(x.pointer, 96)) + '</span>';
    return '<div class="mini-row" data-chain-row="' + esc(x.role) + '"><div class="mr-main"><div><span class="small faint">' +
      esc(x.label) + '</span> · ' + ptr + ' ' + badge + '</div>' +
      (x.note ? '<div class="mr-sub small faint">' + esc(x.note) + '</div>' : '') + '</div></div>';
  }).join('');
  const content = !declaredCount
    ? '<details class="of-unset"><summary>' + esc(tr('未声明上游文档')) + '</summary>' +
      (missingBundle ? '<span class="faint">' + esc(tr('该 kind 无 bundle 声明上游链。')) + '</span>' : '') +
      body + '</details>' : body;
  return recordSection(tr('上游链'), declaredCount + tr(' 份'), content, { chain: true });
}

/** 上游链现读（GET /v1/docchain/{kind}；404=展示未声明指针；读失败不挡主链）。 */
async function hydrateDocChain(el, ctx, ref) {
  const slot = el.querySelector('[data-obj-chain]');
  if (ref.kind === 'AttentionReport') {
    if (slot) slot.hidden = true;
    return;
  }
  if (!slot || !ctx.api || typeof ctx.api.request !== 'function') return;
  try {
    const r = await ctx.api.request('v1/docchain/' + encodeURIComponent(String(ref.kind)));
    if (!el.isConnected || !slot.isConnected || !r) return;
    if (!r.ok) {
      if (r.status === 404) slot.innerHTML = chainPanelHtml({});
      return;
    }
    slot.innerHTML = chainPanelHtml(r.data || {});
    const rows = chainRowsOf(r.data || {});
    slot.querySelectorAll('[data-chain-open]').forEach((btn) => {
      btn.addEventListener('click', () => {
        const row = rows[Number(btn.getAttribute('data-chain-open'))];
        if (!row || !row.content) return; // #10 反例兜底：无预载正文不出假入口
        const path = row.pointer.replace(/^[a-z]+:\/\//, '');
        openRefDetail(ctx, { type: 'file', path, label: row.label + ' · ' + path }, row.content);
      });
    });
  } catch { /* 上游链是只读旁路面：异常不挡对象工作台主链 */ }
}

const PHASE_CHIP = {
  running: ['正在做', 'acc'], verifying: ['验证中', 'acc'],
  queued: ['排队中', 'mute'], ready: ['待启动', 'mute'], pending: ['等待启动', 'mute'],
  blocked: ['受阻', 'warn'], failed: ['失败', 'esc'], done: ['已完成', 'ok'],
  converged: ['已收敛', 'ok'], executing: ['执行中', 'acc'], suspended: ['挂起', 'warn'],
  canceled: ['已取消', 'mute'],
};
function phaseChipText(p) {
  const v = PHASE_CHIP[String(p || '')];
  return v ? chip(v[0], v[1]) : chip(String(p || tr('状态未知')), 'mute');
}

/** agentSession chip：真实 sessionId→session 屏；任务键 hint（<scope>/<task>）→任务详情（#16 路由防断）。 */
function sessionChipHtml(sess) {
  const target = sessionTargetOf(sess);
  if (!target) return '';
  const isTask = target.startsWith('task/');
  return chipGo(isTask ? tr('看任务') : tr('看会话'), target, 'acc', true,
    isTask ? tr('任务键会话提示——链任务详情') : tr('查看执行会话'));
}

function relatedPanelHtml(tasks, runs, currentSess, events) {
  if (!tasks.length && !runs.length && !currentSess && !events.length) {
    return tr('<div class="ob-empty">无相关任务/会话/运行/事件（快照零命中——不编造）。</div>');
  }
  const taskRows = tasks.map((x) =>
    '<div class="mini-row"><div class="mr-main"><div>' + phaseChipText(x.phase) + ' <b>' + esc(trunc(x.title, 44)) + '</b> ' +
    (x.agent ? chip(tr('负责 ') + x.agent, 'mute') : '') + '</div>' +
    '<div class="mr-sub small mono">' + esc(trunc(x.id, 48)) +
    (x.lastAction ? ' · ' + esc(trunc(x.lastAction, 60)) : '') + '</div></div>' +
    '<span class="w-ev-time">' +
    (x.session ? sessionChipHtml(x.session) : '') + ' ' +
    chipGo(tr('任务详情'), 'task/' + encodeURIComponent(x.id), 'mute', true) + '</span></div>'
  ).join('');
  // #16 ④：对象自身 status.currentSession（Agent 执行体真 session id）——独立会话卡可点。
  const sessHtml = currentSess ? '<div class="mini-row"><div class="mr-main"><div>' + chip(tr('当前会话'), 'acc') +
    ' <span class="mono">' + esc(trunc(currentSess, 56)) + '</span></div></div><span class="w-ev-time">' +
    sessionChipHtml(currentSess) + '</span></div>' : '';
  const runRows = runs.map((x) =>
    '<div class="mini-row"><div class="mr-main"><div>' + phaseChipText(x.phase || x.status) + ' <b>' +
    esc(x.workflow) + '</b> ' + chip('run #' + String(x.run != null ? x.run : '?'), 'mono') + '</div></div>' +
    '<span class="w-ev-time">' + chipGo(tr('看运行'), 'wf/' + encodeURIComponent(x.workflow) + '/r/' + encodeURIComponent(String(x.run != null ? x.run : '')), 'mute', true) + '</span></div>'
  ).join('');
  // #16 ③：事件 involved 反查（被涉对象侧的真实关联——run.agent 缺席时兜底）。
  const eventRows = events.map((x) =>
    '<div class="mini-row"><div class="mr-main"><div>' + chip(tr('事件'), 'mute') + ' <b>' + esc(trunc(x.type, 44)) + '</b> ' +
    (x.eventId ? chip('#' + String(x.eventId), 'mono') : '') + '</div></div>' +
    '<span class="w-ev-time">' + esc(trunc(x.at, 20)) + '</span></div>'
  ).join('');
  return (taskRows ? '<div class="small faint mb-1">' + esc(tr('相关任务')) + '</div>' + taskRows : '') +
    (sessHtml ? '<div class="small faint mt-2 mb-1">' + esc(tr('当前会话')) + '</div>' + sessHtml : '') +
    (runRows ? '<div class="small faint mt-2 mb-1">' + esc(tr('相关工作流运行')) + '</div>' + runRows : '') +
    (eventRows ? '<div class="small faint mt-2 mb-1">' + esc(tr('相关事件')) + '</div>' + eventRows : '');
}

/** tagType 词表提取（V-16：读 scheme kinds 内 metadata.tagTypes 声明；缺席=空表全落未分组）。
 * F-08 ③：词表读 /v1/scheme/kinds 行（store.kinds 快照聚合缺席=空表降级——不再「暂不可达」）。 */
export function tagVocabFromKinds(kinds) {
  const rows = Array.isArray(kinds) ? kinds : [];
  for (const k of rows) {
    const meta = k && k.spec && k.spec.metadata && typeof k.spec.metadata === 'object' ? k.spec.metadata : null;
    const t = meta && meta.tagTypes;
    if (t && typeof t === 'object' && !Array.isArray(t)) return t;
    if (Array.isArray(t)) return t.reduce((acc, x) => { acc[String(x)] = String(x); return acc; }, {});
  }
  return {};
}

/* ---------- tagType 分组（词表缺席=「未分组」；未分组恒殿后，tags 字典序） ----------
 * 支持两式词表：vocab[tag] 精确映射 ∪ type:value 前缀命中 vocab[type] 或显式前缀。 */
export function tagGroups(tags, vocab) {
  const V = vocab || {};
  const UN = tr('未分组');
  const m = {};
  (tags || []).forEach((t) => {
    const s = String(t || '');
    const colon = s.indexOf(':');
    const prefix = colon > 0 ? s.slice(0, colon) : '';
    const type = V[s] || (prefix ? (V[prefix] || prefix) : '') || UN;
    (m[type] = m[type] || []).push(s);
  });
  return Object.keys(m).sort((a, b) => {
    if (a === UN) return 1;
    if (b === UN) return -1;
    return a < b ? -1 : 1;
  }).map((type) => ({ type, tags: m[type].sort() }));
}

/* ---------- 规则命中（确定性纯函数——四路显式来源；≥1 路命中即列；上限 8） ---------- */
export function rulesFor(obj, rules) {
  if (!rules) return { hits: [], degraded: true, reason: tr('规则文档索引暂不可达——暂时无法判断适用规则。'), scanned: 0 };
  const o = obj || {};
  const text = String(o.content || '');
  const low = text.toLowerCase();
  const nameLow = String(o.name || '').toLowerCase();
  const scopeLow = String(o.scope || '').toLowerCase();
  const kindLow = String(o.kind || '').toLowerCase();
  const objTags = o.tags || [];
  const out = [];
  (rules || []).forEach((r) => {
    if (!r || !r.path) return;
    const base = String(r.path).replace(/^.*\//, '').replace(/\.md$/, '');
    const rlow = String(r.content || '').toLowerCase();
    const rtags = r.tags || [];
    const why = [];
    const tagHit = objTags.filter((t) => rtags.includes(t));
    if (tagHit.length) why.push(tr('标签「') + tagHit.join('、') + tr('」同组'));
    if (kindLow && rlow.includes(kindLow)) why.push(tr('规则原文提及 ') + o.kind);
    if (scopeLow && scopeLow !== 'global' && scopeLow !== 'builtin' && rlow.includes(scopeLow)) why.push(tr('规则原文提及 ') + o.scope);
    const nameStem = nameLow.replace(/[-_].*$/, '');
    if (nameStem && nameStem.length >= 3 && rlow.includes(nameStem)) why.push(tr('规则原文提及 ') + nameStem);
    if (base && low && low.includes(base.toLowerCase())) why.push(tr('对象正文引用 ') + base);
    if (!why.length) return;
    out.push({ ref: (r.repo || 'core_design') + '/' + r.path + '#' + base, name: base, why });
  });
  out.sort((a, b) => b.why.length - a.why.length || (a.name < b.name ? -1 : 1));
  return { hits: out.slice(0, 8), degraded: false, reason: '', scanned: (rules || []).length };
}

/** 必填段完成度（requiredSections 与正文标题对照——诚实勾缺）。 */
export function sectionCompletion(content, requiredSections) {
  const secs = requiredSections || [];
  if (!secs.length) return [];
  const heads = {};
  String(content || '').split('\n').forEach((line) => {
    const m = /^\s*#{1,6}\s+(.+?)\s*$/.exec(line);
    if (m) heads[m[1].toLowerCase()] = true;
  });
  return secs.map((s) => {
    const key = String(s).toLowerCase();
    return { name: String(s), done: !!heads[key] || String(content || '').toLowerCase().includes(key) };
  });
}

/** 正文 yaml/frontmatter 中的 tags 现读（支持 md `---` frontmatter + 纯 yaml；支持字符串数组与 `{tag,tag_type}` 对）。
 * F-08 ④：元数据路径=顶层 metadata.tags 优先（scheme 2026-11-26 统一口径），spec.metadata.tags
 * 与 spec.tags 兜底——不再只读 spec.metadata 致「未声明 spec.metadata.tags」全屏假空态。 */
export function tagsOfDoc(content) {
  const s = String(content || '');
  let yamlSrc = s;
  if (s.startsWith('---')) {
    const end = s.indexOf('\n---', 3);
    if (end > 3) yamlSrc = s.slice(3, end);
  }
  const t = loadYaml(yamlSrc);
  if (t && typeof t === 'object') {
    const spec = t.spec && typeof t.spec === 'object' ? t.spec : {};
    const topMeta = t.metadata && typeof t.metadata === 'object' ? t.metadata : {};
    const specMeta = spec.metadata && typeof spec.metadata === 'object' ? spec.metadata : {};
    const raw = topMeta.tags || specMeta.tags || spec.tags || t.tags;
    if (Array.isArray(raw)) {
      return raw.map((x) => {
        if (x && typeof x === 'object' && x.tag) {
          const tt = x.tag_type || x.tagType || '';
          return tt ? String(tt) + ':' + String(x.tag) : String(x.tag);
        }
        return String(x || '').trim();
      }).filter(Boolean);
    }
  }
  // 兜底：轻量正则解析 frontmatter inline `tags: [...]`
  const head = s.slice(0, 4000);
  const flat = head.match(/tags:\s*\[([^\]]*)\]/);
  if (flat) return flat[1].split(',').map((x) => x.trim().replace(/^['"]|['"]$/g, '')).filter(Boolean);
  return [];
}

/** markdown 判据（语义移植旧 console isMarkdownDoc）。
 * F-08 ②：Proposal/Task 声明载体=markdown-frontmatter（scheme 2026-11-26 显式）——
 * `---` frontmatter + Markdown 正文双形态进 md 渲染管线（不再整篇当 yaml 致「空正文」）。 */
export function isMarkdownDoc(kind, name) {
  if (kind === 'Doc' || kind === 'Goal' || kind === 'Rule' || kind === 'Runbook' || kind === 'DriftReport' ||
      kind === 'Proposal' || kind === 'Task' || kind === 'DesignDoc' || kind === 'DocReview' || kind === 'BugDoc') return true;
  return /(^|[-_])(README|design|report|notes)([-_.]|$)/i.test(String(name || ''));
}

/* ---------- 展示片渲染 ---------- */
function tagPanel(groups) {
  if (!groups || !groups.length) {
    return tr('<div class="ob-empty">暂无标签——对象正文未声明 spec.metadata.tags（声明并保存后此处显示）。</div>');
  }
  return groups.map((g) =>
    '<div class="ob-tagrow">' + chip(g.type, 'mute') + ' ' +
    g.tags.map((t) => chipGo('#' + t, tagRoute(t), 'topic', true, tr('看同 tag 文档'))).join(' ') + '</div>'
  ).join('');
}

function rulePanel(res) {
  if (res.degraded) return '<div class="ob-empty">' + esc(res.reason) + '</div>';
  if (!res.hits.length) {
    // F-08 ①：无规则=诚实终态（不再「判定中…」永卡——hydrateRules null 缺席也落到本函数外的终态词）。
    return tr('<div class="ob-empty">无适用规则——按 kind/scope/tag/正文引用四路检查零命中（检查范围=') + res.scanned + tr(' 份规则文档）。</div>');
  }
  return res.hits.map((h, i) =>
    '<details class="ob-rule"><summary>' +
    '<span class="lk mono" data-go="' + esc('designdoc/core_design/' + encodeURIComponent(String(h.ref.replace(/^[^/]+\/([^#]+).*/, '$1') + '.md'))) + '">' + esc(h.ref) + '</span></summary>' +
    '<div class="ob-rule-why small">' + h.why.map((w) => chip(w, 'mute')).join(' ') + '</div></details>'
  ).join('');
}

/* （R-UX-10：上下文片退役——版本 rv 徽章已在头部，文档库入口=编辑器 chip。） */

function opsPanel(ref, content) {
  // 代码 ref 直达仓库（2026-11-26 用户裁决——内部仓与外部仓都可 [ref] 打开代码仓库地址）。
  // N-02 接线补充：connector.download 形态（pkg://<仓>/<子路径>）优先——对象 connector 声明
  // 携带真实仓库路径；缺失=scope/name 形态降级（仓家族名才出 chip，不编造外链）。
  // R-UX-10：编辑器/所属 scope 已前置到内容卡与相关卡头部——操作片只剩仓库直达。
  let downloadRef = '';
  const m = /download:\s*"?(pkg:\/\/[^"\s}]+)/.exec(String(content || ''));
  if (m) downloadRef = m[1];
  const repoChips = [downloadRef, ref.scope, ref.name]
    .map((x) => repoLinkChip(String(x || ''), String(x || '')))
    .filter(Boolean).join(' ');
  return repoChips ? '<div class="ob-ctx">' + repoChips + '</div>' : tr('<div class="ob-empty">无仓库直达声明（connector.download/scope 未匹配）。</div>');
}

function schemePanel(kindReg, content) {
  if (!kindReg) return tr('<div class="ob-empty">scheme 暂不可达（kinds 聚合缺席）。</div>');
  const comp = sectionCompletion(content, (kindReg.requiredSections || [])).map((c) =>
    chip(c.name + (c.done ? ' ✓' : tr(' 缺')), c.done ? 'ok' : 'mute')
  ).join(' ');
  const row = {};
  if (kindReg.name != null) row.name = kindReg.name;
  if (kindReg.requiredSections != null) row.requiredSections = kindReg.requiredSections;
  if (kindReg.spec != null) row.spec = kindReg.spec;
  const yamlText = dumpYaml(row);
  if (!yamlText && !comp) return '';
  return (comp ? '<div class="ob-seccomp mb-2">' + comp + '</div>' : '') +
    (yamlText ? yamlTextView(yamlText, tr('kind 定义（YAML 纯文本）')) : tr('<div class="ob-empty">该 kind 无字段声明（spec 缺席）。</div>'));
}

/** #143 详情弹窗：结构化声明 → 紧凑多列字段卡（短值同行、子键轮平、无重复标题行）。
 * 解析失败/空=诚实空态。 */
export function schemeCardsHtml(content) {
  const html = yamlToCards(content, { flat: true });
  if (!html) return tr('<div class="ob-empty">（原文不可解析为结构化字段——详情回退纯文本。）</div>');
  return '<div class="md-cards" data-scheme-cards="1">' + html + '</div>';
}

/** #143 「详情」按钮 → 宽体弹窗（默认纯文本之外唯一的结构化入口——编辑链路不经此处）。 */
function bindDetailModal(el, kind, name, content) {
  const btn = el.querySelector('[data-obj-detail]');
  if (!btn) return;
  btn.addEventListener('click', () => {
    htmlModal({
      title: tr('详情 · ') + kind + '/' + name,
      wide: true,
      html: schemeCardsHtml(content),
    });
  });
}

/** R-UX-10：scheme=弹窗按需（人不主动看 scheme，需要修改时才看——修改主通路=对话）。
 * 点击「scheme」按钮现读 kind 定义（快照 kinds 优先，缺席=现读 /v1/scheme/kinds）→ htmlModal 宽体。 */
function bindSchemeModal(el, ctx, kind, content) {
  const btn = el.querySelector('[data-obj-scheme]');
  if (!btn) return;
  btn.addEventListener('click', async () => {
    const paint = (kinds) => {
      const k = (kinds || []).find((x) => x && x.name === kind) || null;
      htmlModal({ title: tr('scheme · ') + kind, wide: true, html: schemePanel(k, content || '') });
    };
    const snapKinds = ctx.store.kinds();
    if (snapKinds.length) { paint(snapKinds); return; }
    if (ctx.api && typeof ctx.api.kinds === 'function') {
      try {
        const r = await ctx.api.kinds();
        paint(r && r.ok && r.data && Array.isArray(r.data.kinds) ? r.data.kinds : []);
      } catch { paint([]); }
    } else paint([]);
  });
}

export function contentPanel(kind, name, content, ref) {
  if (!String(content || '').trim()) return tr('<div class="ob-empty">本文档暂无正文。</div>');
  if (isMarkdownDoc(kind, name)) {
    // R-UX-10：正文先行——frontmatter scheme chips 不再占首屏（scheme 经按钮弹窗按需看）。
    const { body } = splitFrontmatter(content);
    return '<div data-md-render="1">' + renderMarkdown(body, kind === 'Doc' ? documentRefRenderer(ref) : undefined) + '</div>' + rawDisclosure(tr('原文'), content);
  }
  // 2026-11-28 用户裁决：scheme 看优先=text-area 纯文本 YAML 全文（打开即全貌，滚动看全）。
  // #143：结构化视图降级为「详情」按钮——点开才见紧凑多列字段卡（默认首屏零卡片拆行）。
  // #456：Agent 对象页首屏挂权限模式四态卡（mode/authLevel，编辑走对话 Apply）。
  const permCard = String(kind) === 'Agent' ? permissionCardHtml(content) : '';
  return permCard + yamlTextView(content, tr('YAML 声明（纯文本全文）')) +
    '<div class="ob-detail-row"><button type="button" class="btn btn-ghost sm" data-obj-detail>' +
    esc(tr('详情 / 字段卡')) + '</button></div>';
}

/* ---------- #188 文字简介（YAML 上方——运行时 LLM 生成 / rv 缓存 / Apply 尾失效） ----------
 * 缓存/生成通路/诚实降级全在 objsum.js 单点（同族 docFix 口径）；本屏只管插位与重试接线：
 * 缓存命中=直接渲染；未命中=骨架占位 + ensureBrief 异步回填（hash stamp 防路由漂移误展示）。 */

/** 简介取值 + 展示（渲染后调；stamp=location.hash——路由已变即丢弃，同 hydrateDoc 口径）。 */
function hydrateBrief(el, ref, content) {
  if (!isYamlBriefEligible(ref.kind, ref.name, content)) return;
  const slot = el.querySelector('[data-panel="obj-brief"]');
  if (!slot) return;
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  ensureBrief(ref, content, (row, meta) => {
    if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    slot.innerHTML = briefStateHtml(meta?.failed ? { failed: true } : row || {});
    if (meta?.failed) bindBriefRetry(el, ref, content);
  });
}

/** 简介块重试接线（失败形态点重试=清 inflight 后重发起——objsum 侧不落失败缓存，直发即可）。 */
function bindBriefRetry(el, ref, content) {
  const btn = el.querySelector('[data-obj-brief-retry]');
  if (!btn) return;
  btn.addEventListener('click', () => {
    const slot = el.querySelector('[data-panel="obj-brief"]');
    if (slot) slot.innerHTML = briefStateHtml({ pending: true });
    hydrateBrief(el, ref, content);
  });
}

/** 简介块首屏形态（缓存命中=成品；未命中=骨架占位——markdown 散文=空串不插）。 */
function briefPanelHtml(ref, content) {
  if (!isYamlBriefEligible(ref.kind, ref.name, content)) return '';
  return briefStateHtml({ pending: true });
}

/* ---------- 正文懒取（docCache(rv) 命中=复用；未命中=现读后入缓存并重绘） ---------- */
async function hydrateDoc(el, ctx, ref) {
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const cached = ctx.store.cachedDoc(ref.kind, ref.scope, ref.name, ref.rv);
  if (cached) return cached.content;
  const r = await ctx.api.object(ref.kind, ref.scope, ref.name);
  if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return null;
  if (!r.ok) return null;
  const data = r.data && typeof r.data === 'object' ? r.data : {};
  const content = data.content != null ? String(data.content) : (typeof r.data === 'string' ? r.data : JSON.stringify(r.data, null, 2));
  ctx.store.cacheDoc(ref.kind, ref.scope, ref.name, ref.rv, content);
  return content;
}

/** 规则文档族懒取（Rule kind 在册=逐份现读上限 12；缺席=degraded 降级形态——不再永卡「判定中」）。 */
async function hydrateRules(el, ctx) {
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const ruleRefs = ctx.store.refs('Rule').slice(0, 12);
  if (!ruleRefs.length) return { hits: [], degraded: false, reason: '', scanned: 0 }; // F-08 ①：无 Rule 在册=诚实「无适用规则」终态（非永卡判定中）
  const rules = [];
  for (const rr of ruleRefs) {
    let content = '';
    const cached = ctx.store.cachedDoc(rr.kind, rr.scope, rr.name, rr.rv);
    if (cached) content = cached.content;
    else {
      const r = await ctx.api.object(rr.kind, rr.scope, rr.name);
      if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return null;
      if (r.ok) {
        const data = r.data && typeof r.data === 'object' ? r.data : {};
        content = data.content != null ? String(data.content) : '';
        if (content) ctx.store.cacheDoc(rr.kind, rr.scope, rr.name, rr.rv, content);
      }
    }
    rules.push({ repo: rr.scope, path: rr.name + '.md', tags: tagsOfDoc(content), content });
  }
  return rules;
}

/** 对象相关草稿（同 kind/scope/name 的在册草稿——session.md §4：draft 可见 + 中文小结）。 */
function relatedDraftsPanel(ref, ctx) {
  const mine = ctx.store.drafts().filter((d) => d && String(d.kind || '') === ref.kind &&
    String(d.scope || 'global') === (ref.scope || 'global') && String(d.name || '') === ref.name).slice(0, 5);
  const key = ref.kind + '/' + (ref.scope || 'global') + '/' + ref.name;
  const rows = mine.map((d) => {
    const summary = String((d.draft && d.draft.summary) || d.summary || '');
    return '<div class="mini-row"><div class="mr-main"><div><b>' + esc(tr('待审草稿')) + '</b> ' +
      chip(String((d.draft && d.draft.updatedAt) || d.updatedAt || ''), 'mute') + '</div>' +
      (summary ? '<div class="mr-sub small">' + esc(trunc(summary, 120)) + '</div>' : '') + '</div>' +
      '<span class="ws-chip">' + chipGo(tr('去审批'), 'approvals/' + encodeURIComponent(key), 'acc', true, tr('审这份草稿')) + '</span></div>';
  }).join('');
  return recordSection(tr('相关草稿'), mine.length + tr(' 份'), rows,
    { empty: !mine.length && tr('暂无待审草稿') });
}

/** 人工评分卡（点赞=100/点踩=0，另允许 0–100 精确打分；显式 0 vs 未评分分开显示）。 */
function humanScorePanel(ref, content) {
  const hs = humanScoreOf(content);
  const label = hs == null ? tr('尚未评分') : tr('人工评分 ') + hs + tr(' / 100');
  return '<section class="card mb-3"  data-obj-score-panel><div class="card-h"><span class="h-title">' +
    esc(tr('这份内容有用吗')) + '</span><span class="h-right">' + chip(label, hs == null ? 'mute' : 'acc') +
    '</span></div><div class="card-b"><div class="ob-ctx">' +
    '<button type="button" class="btn btn-secondary sm" data-hs-up title="' + esc(tr('有用——把这份内容的重要度调高')) + '">' + esc(tr('有用')) + '</button> ' +
    '<button type="button" class="btn btn-secondary sm" data-hs-down title="' + esc(tr('无用——把这份内容的重要度调低')) + '">' + esc(tr('无用')) + '</button> ' +
    '<input class="inp mono kx-width-74px" data-hs-input type="number" min="0" max="100" step="1" value="' + esc(String(hs == null ? 80 : hs)) +
    '"  title="' + esc(tr('按 0–100 给出明确评分')) + '" /> ' +
    '<button type="button" class="btn btn-secondary sm" data-hs-custom>' + esc(tr('保存评分')) + '</button>' +
    '<span class="small faint" data-hs-msg>' + esc(tr('评分会保存在这份内容里，并参与重要度计算（可随时改）。')) + '</span>' +
    '</div></div></section>';
}

/** 人工评分写回：经页面 Apply 既有写通路（期望 rv 显式，冲突不静默覆盖），成功后快照收敛+重绘。 */
async function saveHumanScore(el, ctx, ref, score, note) {
  const patch = humanScorePatchOf(ctx.store.cachedDoc(ref.kind, ref.scope, ref.name, ref.rv)?.content || '', score, note);
  if (!patch) { crudMsg(el, esc(tr('评分须为 0–100 的整数——未保存。'))); return; }
  const r = await ctx.api.apply(applyPayloadOf(ref, patch, 'console:human-score', 'human-score:' + ref.name));
  if (!r.ok) {
    crudMsg(el, esc(tr('评分未保存：') + String(r.error || r.status) +
      (r.status === 409 ? tr('——版本冲突：请重进本页再评。') : '')));
    return;
  }
  const ok = await refreshSnapshot(ctx);
  if (!ok) { crudMsg(el, esc(tr('评分已保存，但快照刷新失败——重进页面即现读。'))); return; }
  crudMsg(el, esc(tr('评分已保存（') + String(score) + tr('）——重要度已按人工评分重算。')));
  const next = ctx.store.objects().find((o) => o.kind === ref.kind && o.name === ref.name && (o.scope || 'global') === (ref.scope || 'global'));
  if (next && el.isConnected) renderScreen(el, ctx, next);
}

function bindHumanScore(el, ctx, ref) {
  const up = el.querySelector('[data-hs-up]');
  if (up) up.addEventListener('click', () => saveHumanScore(el, ctx, ref, 100, '点赞'));
  const down = el.querySelector('[data-hs-down]');
  if (down) down.addEventListener('click', () => saveHumanScore(el, ctx, ref, 0, '点踩'));
  const custom = el.querySelector('[data-hs-custom]');
  if (custom) custom.addEventListener('click', () => {
    const inp = el.querySelector('[data-hs-input]');
    saveHumanScore(el, ctx, ref, Number(inp && inp.value), tr('手动评分'));
  });
}

/** Provider 对象页的引用面板（出边=本文引用；入边=已加载正文里引用本文的对象）。
 * 读面全在本地 store（零新接口）：出边读本对象正文，入边扫已缓存正文——
 * 未加载的正文，面板里如实标跳过份数。 */
async function hydrateProviderRefs(el, ctx, ref) {
  if (!ref || String(ref.kind) !== 'Provider') return;
  const slot = el.querySelector('[data-obj-trace]');
  if (!slot || !slot.parentNode) return;
  try {
    const objs = (ctx.store && typeof ctx.store.objects === 'function') ? (ctx.store.objects() || []) : [];
    const contentOf = (o) => {
      if (!o || !ctx.store || typeof ctx.store.cachedDoc !== 'function') return '';
      const c = ctx.store.cachedDoc(o.kind, o.scope || 'global', o.name, o.rv);
      return c ? String(c.content || '') : '';
    };
    const self = objs.find((o) => o.kind === 'Provider' && o.name === ref.name &&
      (o.scope || 'global') === (ref.scope || 'global')) || { kind: 'Provider', name: ref.name, scope: ref.scope || 'global' };
    const out = outRefsOf('Provider', contentOf(self));
    const inbound = inRefsOf({ kind: 'Provider', scope: self.scope, name: self.name }, objs, contentOf);
    if (!el.isConnected) return;
    slot.insertAdjacentHTML('afterend', providerRefsHtml(self, out, inbound));
  } catch { /* 引用面板是只读旁路面：异常不挡对象工作台主链 */ }
}

/** M22 追踪卡现读（GET /v1/trace/…；缺席=诚实降级，不把读失败谎称「无声明」）。 */
async function hydrateTrace(el, ctx, ref) {
  void hydrateProviderRefs(el, ctx, ref);   // Provider 页的引用面板（旁路面，失败不挡主面）
  const slot = el.querySelector('[data-obj-trace]');
  if (ref.kind === 'AttentionReport') {
    if (slot) slot.hidden = true;
    return;
  }
  if (!slot || !ctx.api || typeof ctx.api.request !== 'function') return;
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  slot.innerHTML = '<div class="small faint">' + esc(tr('设计追踪读取中…')) + '</div>';
  try {
    const r = await ctx.api.request(traceApiPathOf(ref));
    if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    if (!r || !r.ok) {
      slot.innerHTML = tracePanelHtml({},
        { text: tr('追踪关系暂不可读（') + String((r && (r.error || r.status)) || tr('网络')) + tr('）——重进本页再读。') });
      return;
    }
    slot.innerHTML = tracePanelHtml(r.data || {});
  } catch {
    if (el.isConnected) slot.innerHTML = tracePanelHtml({}, { text: tr('追踪关系读取异常——重进本页再读。') });
  }
}

/* ---------- #101 结构化 ref 面板（issue↔doc↔workflow；唯一索引的前端只读投影） ----------
 * 权威=对象 frontmatter+yaml 的 metadata.refs；apply_log.reason_ref / event_log.involved
 * 只作**同一份 ref 索引**的补充投影，零新写路径。抽取失败=诚实空态，不编造 issue URL。 */
export function w7refCanonicalType(raw) {
  const k = String(raw == null ? '' : raw).trim().toLowerCase().replace(/_/g, '-');
  const M = {
    'gh.issue': 'gh.issue', 'gh-issue': 'gh.issue', 'github-issue': 'gh.issue', 'github issue': 'gh.issue',
    'gh issue': 'gh.issue', ghissue: 'gh.issue', issue: 'gh.issue', issues: 'gh.issue',
    'gh.session': 'gh.session', 'gh-session': 'gh.session', 'github-session': 'gh.session',
    'github session': 'gh.session', ghsession: 'gh.session', session: 'gh.session',
    workflow: 'workflow', wf: 'workflow', run: 'workflow', task: 'task', doc: 'doc', document: 'doc',
    builtin: 'builtin:ref', ref: 'builtin:ref', 'builtin:ref': 'builtin:ref',
  };
  if (M[k]) return M[k];
  if (/^builtin:/.test(k) && k.length > 8) return k;
  if (/^builtin\//.test(k) && k.length > 8) return 'builtin:' + k.slice(8);
  return k ? 'builtin:ref' : '';
}

function w7refHash(prefix, s) {
  let h = 2166136261;
  for (let i = 0; i < s.length; i++) h = Math.imul(h ^ s.charCodeAt(i), 16777619);
  return prefix + (h >>> 0).toString(16).padStart(8, '0');
}

/** 散装 ref 字符串 → 规范化 ref（URL 只取原文，裸 issue id 不拼造 github 地址）。 */
export function w7refFromScalar(raw) {
  const s = String(raw == null ? '' : raw).trim();
  if (!s) return null;
  let m = /^https?:\/\/github\.com\/([^/]+)\/([^/]+)\/issues\/(\d+)(?:[/?#].*)?$/i.exec(s);
  if (m) return { type: 'gh.issue', url: s, id: 'gh:' + m[1] + '/' + m[2] + '#' + m[3], openType: 'browser', source: 'scalar' };
  m = /^gh[:./]([a-z0-9_.-]+)\/([a-z0-9_.-]+)#(\d+)$/i.exec(s);
  if (m) return { type: 'gh.issue', id: 'gh:' + m[1] + '/' + m[2] + '#' + m[3], openType: 'console', source: 'scalar' };
  m = /^(?:gh\.issue|issue)[:/#]?(\d+)$/i.exec(s);
  if (m) return { type: 'gh.issue', id: 'gh.issue:' + m[1], openType: 'console', source: 'scalar' };
  if (/github session/i.test(s) || /^gh\.session:/i.test(s)) {
    return { type: 'gh.session', id: w7refHash('gh.session:', s), openType: 'console', source: 'scalar' };
  }
  const pm = /^(workflow|wf|run|task|doc):(.*)$/i.exec(s);
  if (pm) {
    const type = w7refCanonicalType(pm[1]);
    return { type, id: type + ':' + pm[2].trim(), openType: 'console', source: 'scalar' };
  }
  if (/^(core\/|builtin:)/i.test(s)) {
    return { type: 'builtin:ref', id: 'ref:' + s.replace(/^builtin:/i, ''), openType: 'builtin:ref', source: 'scalar' };
  }
  return { type: 'builtin:ref', id: w7refHash('ref:', s), summary: s, openType: 'builtin:ref', source: 'scalar' };
}

/** 六字段规范化。 */
export function w7refNormalize(r) {
  const o = r && typeof r === 'object' ? r : {};
  let type = w7refCanonicalType(o.type);
  const url = String(o.url || '').trim();
  const id = String(o.id || '').trim();
  const coreRef = String(o.coreRef || '').trim();
  const summary = String(o.summary || '').trim();
  if (!type) {
    for (const probe of [url, id, coreRef]) {
      const hit = w7refFromScalar(probe);
      if (hit && hit.type) { type = hit.type; break; }
    }
  }
  type = w7refCanonicalType(type);
  if (!type) return null;
  let rid = id;
  if (!rid) {
    if (url) rid = (w7refFromScalar(url) || {}).id || '';
    else if (coreRef) rid = 'core:' + coreRef;
    else if (summary) rid = w7refHash(type + ':', summary);
  }
  if (!rid) rid = w7refHash(type + ':', url + coreRef + summary);
  let openType = String(o.openType || '').trim();
  if (!openType) {
    openType = /^https?:\/\//.test(url) ? 'browser'
      : (type.startsWith('builtin:') ? type : 'console');
  }
  let at = o.at;
  if (at instanceof Date) at = at.toISOString().replace(/\.000Z$/, 'Z');
  return {
    type, url, id: rid, openType,
    at: String(at == null ? '' : at).trim(), summary, coreRef,
    source: String(o.source || 'frontmatter').trim(),
  };
}

/** 对象正文（md frontmatter / 纯 yaml）的 metadata.refs → 规范化行集。 */
export function refsOfContent(content) {
  let src = String(content == null ? '' : content).replace(/\r\n/g, '\n');
  if (src.startsWith('---')) {
    const end = src.indexOf('\n---', 3);
    if (end > 3) src = src.slice(3, end);
  }
  let doc;
  try { doc = loadYaml(src); } catch { return []; }
  if (!doc || typeof doc !== 'object') return [];
  const meta = doc.metadata && typeof doc.metadata === 'object' ? doc.metadata : {};
  const specMeta = doc.spec && doc.spec.metadata && typeof doc.spec.metadata === 'object' ? doc.spec.metadata : {};
  const raw = meta.refs != null ? meta.refs : (specMeta.refs != null ? specMeta.refs : doc.refs);
  const items = Array.isArray(raw) ? raw : (raw == null ? [] : [raw]);
  const out = [];
  const seen = new Set();
  items.forEach((it) => {
    const r = typeof it === 'string' ? w7refFromScalar(it) : w7refNormalize(it);
    if (!r || !r.id || seen.has(r.id)) return;
    seen.add(r.id);
    out.push(r);
  });
  return out;
}

/** 三账投影到同一索引：正文 refs + apply_log.reason_ref + event_log issue 锚；去重不编造。 */
export function refRowsOf(content, history, events) {
  const out = [];
  const seen = new Set();
  const add = (r) => {
    const n = w7refNormalize(r);
    if (!n || !n.id || seen.has(n.id)) return;
    seen.add(n.id);
    out.push(n);
  };
  refsOfContent(content).forEach(add);
  (history || []).forEach((h) => {
    String((h && h.reasonRef) || '').split(/[;|\n]/).forEach((raw) => {
      const r = w7refFromScalar(raw);
      if (r) add(Object.assign({}, r, { source: 'apply_log' }));
    });
  });
  (events || []).forEach((e) => {
    [e && e.dedupKey, e && e.involved].forEach((raw) => {
      const r = w7refFromScalar(raw);
      if (r && (r.type === 'gh.issue' || r.type === 'gh.session')) add(r);
    });
  });
  return out;
}

/** 内部路由：builtin/console 走对象工作台；外链只给 url chip，不猜内部路由。 */
export function w7refRouteOf(row) {
  const r = row || {};
  const core = String(r.coreRef || '');
  const parts = core.split('/');
  if (parts.length === 3 && /^[A-Z]/.test(parts[0])) return objRoute(parts[0], parts[1], parts[2]);
  const cid = String(r.id || '');
  const m = /^core:([^/]+)\/(.*)\/([^/]+)$/.exec(cid);
  if (m) return objRoute(m[1], m[2], m[3]);
  if (r.url && /^https?:\/\//.test(r.url)) return '';
  return '';
}

/** ref chip 行：外链 chip 带 data-w7ref-url，内部 chip 带 data-go（全局路由接管）。 */
export function refChipHtml(row) {
  const r = row || {};
  const label = r.summary || r.id || tr('未命名来源');
  const coreRoute = w7refRouteOf(r);
  const browser = (r.openType === 'browser' || !coreRoute) && r.url && /^https?:\/\//.test(r.url);
  const link = browser ? chip(label, 'acc', true, 'data-w7ref-url="' + esc(r.url) + '" title="' + esc(tr('打开外部来源')) + '"')
    : (coreRoute ? chipGo(label, coreRoute, 'acc', true, tr('打开关联对象')) : chip(label, 'mute'));
  return '<div class="mini-row"><div class="mr-main"><div>' + chip(r.type || 'builtin:ref', 'mute') + ' ' + link +
    (browser && coreRoute ? ' ' + chipGo(tr('触发工作流'), coreRoute, 'mute', true) : '') +
    (r.at ? ' <span class="small faint mono">' + esc(trunc(r.at, 24)) + '</span>' : '') + '</div>' +
    '<div class="mr-sub small mono">' + esc(trunc(r.id, 76)) + '</div></div></div>';
}

/** SystemChannel 事件行（involved 命中本对象）——锚可点，下钻由 history/doc_history 组装。 */
export function docAppliedRowsOf(events, ref) {
  const o = ref || {};
  const key = String(o.kind || '') + '/' + String(o.scope || 'global') + '/' + String(o.name || '');
  const low = key.toLowerCase();
  return (events || []).filter((e) => e && e.type === 'SystemChannel' &&
    String(e.involved || '').toLowerCase().includes(low)).slice(0, 12).map((e) => {
    const m = /:(\d+)$/.exec(String(e.dedupKey || ''));
    return {
      eventId: String(e.eventId || ''), ts: String(e.ts || ''),
      rv: m ? Number(m[1]) : 0, dedupKey: String(e.dedupKey || ''),
    };
  });
}

/** 下钻弹窗正文：apply_log 六列 + 对应 doc_history rev。 */
export function applyDetailHtml(entry, histRows, detail) {
  const d = detail && typeof detail === 'object' ? detail : {};
  const rv = Number(d.resourceVersion || d.rv || (entry && entry.rv) || 0);
  let hit = null;
  (histRows || []).forEach((h) => { if (Number(h && h.rev) === rv) hit = h; });
  const policy = d.policyDecisions != null ? String(d.policyDecisions) :
    tr('历史记录暂不含该列（新下钻页未接入）');
  const rows = [
    ['obj', String(d.obj || (entry && entry.obj) || '')],
    ['resource_version', String(rv || 0)],
    ['field_manager', String(d.fieldManager || (entry && entry.fieldManager) || '')],
    ['result', String(d.result || (entry && entry.result) || '')],
    ['policy_decisions', policy],
    ['reason_ref', String(d.reasonRef || (entry && entry.reasonRef) || '')],
    ['ts', String(d.ts || (entry && entry.ts) || '')],
    ['subject', String(d.subject || (entry && entry.subject) || '')],
    ['doc_history rev', hit ? String(hit.rev) : tr('无对应逐次正文版本（git 后端不装配逐次账）')],
  ];
  return '<div class="small lh-18">' + kv(rows.map(([k, v]) => [k, esc(v)])) + '</div>';
}

/** ref 面板：结构化 chip + 双向关联 + SystemChannel 可点锚（空态显式）。 */
export function refPanelHtml(rows, ref, history, events, runs, state) {
  const o = ref || {};
  const issues = (rows || []).filter((r) => r.type === 'gh.issue' || r.type === 'gh.session');
  const applies = docAppliedRowsOf(events, o);
  const other = (rows || []).filter((r) => r.type !== 'gh.issue' && r.type !== 'gh.session');
  const runRows = (runs || []).filter((r) => r && String(r.involved || '').includes(String(o.name || '\x00'))).slice(0, 8);
  const total = (rows || []).length + applies.length + runRows.length;
  const section = (title, body) => body ? '<div  class="small faint mt-2 mb-1">' + esc(title) + '</div>' + body : '';
  const note = (state && state.text) ? '<div class="small faint mb-2">' + esc(state.text) + '</div>' : '';
  const body = !total
    ? '<div class="ob-empty">' + esc(tr('这份内容没有登记结构化 ref，也没有可追溯的 SystemChannel（没有记录不等于没有关联）。')) + '</div>'
    : section(tr('触发我的 issue / 会话'), issues.map(refChipHtml).join('')) +
      section(tr('其它关联来源'), other.map(refChipHtml).join('')) +
      section(tr('关联的工作流运行'), runRows.map((r) =>
        '<div class="mini-row"><div class="mr-main"><div>' + chipGo(String(r.workflow || ''),
          'wf/' + encodeURIComponent(String(r.workflow || '')) + '/r/' + encodeURIComponent(String(r.run || '')), 'mute', true) +
          ' ' + chip('run #' + String(r.run == null ? '?' : r.run), 'mono') + '</div></div></div>').join('')) +
      section(tr('文档修改（SystemChannel）下钻'), applies.map((a, i) =>
        '<div class="mini-row"><div class="mr-main"><div>' + chip(tr('文档修改'), 'acc') +
        ' <b>' + esc(trunc(a.ts || a.eventId, 32)) + '</b> ' +
        (a.rv ? chip('r' + a.rv, 'mono') : chip(tr('版本未记'), 'mute')) + '</div></div>' +
        '<span class="w-ev-time"><span class="chip tiny click" data-w7ref-apply="' + i + '" title="' +
        esc(tr('展开这一次 apply 的对象/版本/写者/结果/判定/理由')) + '">' + esc(tr('看这次 apply')) + '</span></span></div>').join(''));
  return '<section class="card mb-3"><div class="card-h"><span class="h-title">' +
    esc(tr('关联来源与追溯')) + '</span><span class="h-right">' +
    chip(String(total) + tr(' 条'), total ? 'acc' : 'mute') + '</span></div>' +
    '<div class="card-b" data-panel="refs">' + note + body + '</div></section>';
}

/** 面板现读：正文缓存 → history/events/doc-history 既有读面；失败=诚实降级。 */
async function hydrateRefPanel(el, ctx, ref) {
  const slot = el && el.querySelector ? el.querySelector('[data-obj-refs]') : null;
  if (!slot || !ctx || !ctx.api) return;
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const cached = ctx.store && ctx.store.cachedDoc ? ctx.store.cachedDoc(ref.kind, ref.scope, ref.name, ref.rv) : null;
  let content = cached ? cached.content : '';
  if (!content && typeof ctx.api.object === 'function') {
    try {
      const r = await ctx.api.object(ref.kind, ref.scope, ref.name);
      if (r && r.ok && r.data && r.data.content != null) content = String(r.data.content);
    } catch { content = ''; }
  }
  let history = [];
  if (typeof ctx.api.request === 'function') {
    const path = 'v1/history/' + encodeURIComponent(ref.kind) + '/' + encodeURIComponent(ref.name) +
      '?scope=' + encodeURIComponent(ref.scope || 'global');
    try {
      const r = await ctx.api.request(path);
      if (r && r.ok && r.data && Array.isArray(r.data.entries)) history = r.data.entries;
    } catch { history = []; }
  }
  let docHist = [];
  if (ref.kind !== 'AttentionReport' && typeof ctx.api.docHistory === 'function' && !isGitAddressedRef(ref)) {
    try {
      const r = await ctx.api.docHistory(ref.kind, ref.scope || 'global', ref.name);
      if (r && r.ok && r.data && Array.isArray(r.data.history)) docHist = r.data.history;
    } catch { docHist = []; }
  }
  if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
  const events = ctx.store && typeof ctx.store.events === 'function' ? ctx.store.events() : [];
  const runs = ctx.store && typeof ctx.store.runs === 'function' ? ctx.store.runs() : [];
  const rows = refRowsOf(content, history, events);
  const applies = docAppliedRowsOf(events, ref);
  const state = { text: tr('来源来自对象正文 metadata.refs 与既有审计账（不编造未登记的 issue）。') };
  slot.innerHTML = refPanelHtml(rows, ref, history, events, runs, state);

  slot.querySelectorAll('[data-w7ref-url]').forEach((n) => {
    n.addEventListener('click', () => {
      if (typeof window !== 'undefined') window.open(n.getAttribute('data-w7ref-url'), '_blank', 'noopener,noreferrer');
    });
  });
  slot.querySelectorAll('[data-w7ref-apply]').forEach((n) => {
    n.addEventListener('click', async () => {
      const a = applies[Number(n.getAttribute('data-w7ref-apply'))];
      if (!a) return;
      const entry = history.find((h) => a.rv > 0 && Number(h.rv) === a.rv) || {};
      let detail = null;
      if (typeof ctx.api.request === 'function') {
        const obj = ref.kind + '/' + (ref.scope || 'global') + '/' + ref.name;
        try {
          const r = await ctx.api.request('v1/refs/apply?obj=' + encodeURIComponent(obj) +
            '&rv=' + encodeURIComponent(String(a.rv)) + '&ts=' + encodeURIComponent(a.ts));
          if (r && r.ok && r.data) detail = r.data;
        } catch { detail = null; }
      }
      htmlModal({
        title: tr('这一次文档修改的apply明细'),
        wide: true,
        html: applyDetailHtml(entry, docHist, detail),
      });
    });
  });
}

/** 对象工作台渲染（R-UX-10 内容优先版：内容 → 相关任务与会话 → 标签/规则 → 操作；scheme=按钮弹窗按需）。 */
function renderScreen(el, ctx, ref) {
  const kinds = ctx.store.kinds();
  const cached = ctx.store.cachedDoc(ref.kind, ref.scope, ref.name, ref.rv);
  const content = cached ? cached.content : '';
  const tags = tagsOfDoc(content);
  // #387：Workflow 对象页的 gate 档位/设计锚都从对象 spec 现读（缺席按 approvalGate human 档收口）。
  const wfSpec = ref.kind === 'Workflow' ? ((loadYaml(content) || {}).spec || {}) : null;
  const ruleState = rulesPending.get(ref.kind + '|' + ref.name) || null;
  const related = relatedPanelHtml(
    relatedTasksOf(ref.name, ctx.store.tasks()),
    relatedRunsOf(ref.name, ctx.store.runs()),
    currentSessionOf(content), // #16 ④ 对象自身 status.currentSession
    relatedEventsOf(ref.name, ctx.store.events())); // #16 ③ 事件 involved 反查
  const pkHtml = pickerHtml(el, ctx, ref);
  // #387：Workflow 的 YAML 全文卡在对象页收口为指针；页上 Apply 手改面板仅管理员折叠入口。
  const applyPanelHtml = cached
    ? '<section class="card mb-3"  data-obj-apply-panel><div class="card-h"><span class="h-title">' +
      esc(tr('页上 Apply（手改最后手段）')) + '</span><span class="h-right">' + chip('r' + String(ref.rv || 0), 'mute') + '</span></div>' +
      '<div class="card-b"><textarea class="inp mono kx-width-100 kx-font-size-12px kx-line-height-1-5" data-obj-apply-text rows="8" spellcheck="false">' + esc(content) + '</textarea>' +
      '<div class="mt-2 d-flex gap-2 align-items-center">' +
      '<button type="button" class="btn btn-secondary sm" data-obj-apply>' + esc(tr('Apply 当前文本')) + '</button>' +
      '<span class="small faint">' + esc(tr('保存时期望 r') + String(ref.rv || 0) + tr('；版本变化会报冲突，不静默覆盖。')) + '</span></div></div></section>'
    : '';
  const applyPanelWrapped = wfSpec && applyPanelHtml
    ? '<details class="ex-block wf-admin-yaml mb-3"><summary class="ex-sum small faint clickable">' +
      esc(tr('管理员手改 scheme（不推荐——编辑一律走设计文档）')) + '</summary>' + applyPanelHtml + '</details>'
    : applyPanelHtml;

  el.innerHTML = '<div class="view-inner">' +
    screenHead(ref.name, tr('这份文件的内容和相关信息：正文、相关任务与会话，点开即看'),
      kindBadge(ref.kind) + ' ' + chip('r' + String(ref.rv || 0), 'mute') +
      ' <button type="button" class="btn btn-secondary sm" data-obj-chatfix>' + esc(tr('对话修改')) + '</button>' +
      ' <button type="button" class="btn btn-secondary sm" data-obj-scheme title="' + esc(tr('查看分类定义')) + '">' + esc(tr('分类定义')) + '</button>' +
      ' <button type="button" class="btn btn-secondary sm" data-obj-create title="' + esc(tr('对话新建：描述需求 → AI 起草 → 确认 Apply（默认入口）')) + '">+ ' + esc(tr('新建')) + '</button>' +
      ' <button type="button" class="btn btn-secondary sm" data-obj-create-form title="' + esc(tr('表单手填新建')) + '">' + esc(tr('表单新建')) + '</button>' +
      (wfSpec ? ' ' + wfDesignEditBtnHtml(ref.name, wfSpec.designRef, wfSpec) + ' ' + wfDesignGateChipHtml(wfSpec) : '') +
      ' ' + actionBar('object-delete', [objDeleteAction(ref, ctx)])) +
    (pkHtml ? '<div class="mb-25">' + pkHtml +
      (ref.kind === 'Provider' ? '<a class="lk" href="#/system/providers">Provider 树</a><button type="button" class="btn btn-secondary sm ml-2" data-add-provider  title="' + esc(tr('新建 Provider（表单手填=降级通路——默认对话修改）')) + '">+ ' + esc(tr('添加 Provider')) + '</button>' : '') +
      '</div>' : '') +
    '<div data-obj-crud-msg>' + crudNoticeHtml() + '</div>' +
    '<div data-provider-create></div>' +
    (ref.kind === 'Agent' ? '<div class="mb-25" data-agent-binding ><div class="small faint">' + esc(tr('Provider 绑定现读中…')) + '</div></div>' : '') +
    tr('<section class="card obj-content mb-3"><div class="card-h"><span class="h-title">内容</span><span class="h-right">') +
    chip('scope: ' + ref.scope, 'mute') + ' ' + chipGo(tr('编辑器'), docRoute(ref.kind, ref.scope, ref.name), 'mute', true) + '</span></div>' +
    '<div class="card-b"><div class="mb-2" data-meta-header-slot >' + (cached ? '' : '') + '</div>' +
    '<div class="mb-2" data-panel="obj-brief">' + (cached ? briefPanelHtml(ref, content) : '') + '</div>' +
    '<div data-panel="content">' + (cached
      ? (wfSpec ? wfObjectYamlNoticeHtml(ref.name) : contentPanel(ref.kind, ref.name, content, ref))
      : tr('<div class="small faint">正文现读中…</div>')) + '</div></div></section>' +
    '<div class="mb-3" data-obj-design-facet ></div>' +
    applyPanelWrapped +
    (cached ? humanScorePanel(ref, content) : '') +
    relatedDraftsPanel(ref, ctx) +
    tr('<section class="card mb-3"><div class="card-h"><span class="h-title">相关任务与会话</span><span class="h-right">') +
    chipGo(tr('所属 scope'), 's/' + encodeURIComponent(ref.scope), 'mute', true) + '</span></div>' +
    '<div class="card-b">' + related + '</div></section>' +
    '<div data-obj-refs></div>' +
    '<div data-obj-trace></div>' +
    '<div data-obj-chain></div>' +
    '<div class="obj-grid">' +
    tr('<section class="card"><div class="card-h"><span class="h-title">标签</span></div><div class="card-b" data-panel="tags">') + tagPanel(tagGroups(tags, tagVocabFromKinds(kinds))) + '</div></section>' +
    tr('<section class="card"><div class="card-h"><span class="h-title">适用规则</span></div><div class="card-b" data-panel="rules">') +
    (ruleState ? rulePanel(ruleState) : tr('<div class="small faint">规则命中判定中…</div>')) + '</div></section>' +
    '</div>' +
    '<div class="card mt-3"><div class="card-h"><span class="h-title">' + esc(tr('操作')) + '</span></div><div class="card-b">' +
    opsPanel(ref, cached ? content : '') + '</div></div>' +
    '</div>';

  // #15 切换器：折叠面板 + 四维过滤/搜索/分页/显式截断（结果行 data-go 走全局路由）。
  bindPicker(el, ctx, ref);
  void bindDesignFacet(ctx, el, ref.kind, ref.name); // #277 验收 2：对象详情页默认展示该 kind 设计分面（设计态/运行时态）
  // #17 CRUD：新建 / 删除（二次确认 + 乐观锁）/ 页上 Apply（rv 冲突显式）。
  const createBtn = el.querySelector('[data-obj-create]');
  if (createBtn) createBtn.addEventListener('click', () => void openObjectCreateChat(el, ctx));
  const formBtn = el.querySelector('[data-obj-create-form]');
  if (formBtn) formBtn.addEventListener('click', () => void openObjectCreate(el, ctx));
  const delBtn = el.querySelector('[data-obj-delete]');
  if (delBtn) delBtn.addEventListener('click', () => deleteCurrentObject(el, ctx, ref));
  const applyBtn = el.querySelector('[data-obj-apply]');
  if (applyBtn) applyBtn.addEventListener('click', () => pageApply(el, ctx, ref));
  if (cached) bindHumanScore(el, ctx, ref);
  hydrateRefPanel(el, ctx, ref);
  hydrateTrace(el, ctx, ref);
  void hydrateDocChain(el, ctx, ref); // R-TYPE-4 上游链（P1 警告态读面——旁路面）

  // R-UX-10：scheme=按钮弹窗按需；对话修改=主通路预填跳会话屏。
  bindSchemeModal(el, ctx, ref.kind, cached ? content : '');
  // #188 文字简介：缓存命中直渲染 / 未命中骨架占位后异步回填（YAML 声明面才出块）。
  if (cached) { hydrateBrief(el, ref, content); bindBriefRetry(el, ref, content); }
  // #143 「详情 / 字段卡」→ 紧凑多列字段卡弹窗（YAML 对象；markdown 散文无此钮——structurePanel 留 textview 空态）。
  if (cached && !isMarkdownDoc(ref.kind, ref.name)) bindDetailModal(el, ref.kind, ref.name, content);
  // 元数据 header（2026-11-28 用户裁决：metadatainfo 侧车展示——tag/创建/提交人/refs 公用组件）。
  paintMetaHeader(el.querySelector('[data-meta-header-slot]'), ctx, ref, cached ? content : '');
  const chatBtn = el.querySelector('[data-obj-chatfix]');
  if (chatBtn) chatBtn.addEventListener('click', async () => {
    // R-UX-10 二次裁决（2026-11-28）：不跳转——原地嵌入对话修改面板（同对象续跑同会话，
    // 首条自带当前 YAML+意图，助手回 yaml 块→对比→人审 Apply）。
    let cur = cached ? content : '';
    if (!cur) {
      const r = await ctx.api.object(ref.kind, ref.scope, ref.name);
      cur = (r.ok && r.data && r.data.content != null) ? String(r.data.content) : '';
    }
    openDocChat({
      title: tr('对话修改 · ') + ref.kind + '/' + ref.name,
      refKey: 'obj|' + ref.kind + '|' + (ref.scope || 'global') + '|' + ref.name,
      ref: { kind: ref.kind, scope: ref.scope, name: ref.name, rv: ref.rv },
      current: cur,
      ctx,
      designAck: isDesignFirstKind(ref.kind), // #316：闸 kind 对话改稿确认词随 apply 上行
      onApplied: (modified) => {
        ctx.store.cacheDoc(ref.kind, ref.scope, ref.name, (ref.rv || 0) + 1, String(modified || ''));
        renderScreen(el, ctx, ref);
      },
    });
  });

  // #387：Workflow「编辑设计」→ 设计文档编辑页（human 档 approvalGate 确认在绑定层）。
  if (wfSpec) void bindWfDesignEdit(el, ctx, { name: ref.name, designRef: wfSpec.designRef, spec: wfSpec });

  // Provider 工作台增强（2026-11-27 用户指令：页面上添加 Provider+配置 openai key）。
  if (ref.kind === 'Provider') hydrateProviderCreate(el, ctx);
  // Agent 默认 Provider 绑定编辑（scheme Agent spec.defaultProvider 缺省 openai-default——不同 agent 绑不同 provider）。
  if (ref.kind === 'Agent') hydrateAgentProviderBinding(el, ctx, ref);

  if (!cached) {
    hydrateDoc(el, ctx, ref).then((c) => {
      if (c == null || !el.isConnected) return;
      renderScreen(el, ctx, ref); // rv 缓存已建——整屏重绘（首版允许）
    });
  }
  if (!ruleState) {
    hydrateRules(el, ctx).then((rules) => {
      if (rules == null || !el.isConnected) return;
      const fresh = ctx.store.cachedDoc(ref.kind, ref.scope, ref.name, ref.rv);
      const res = rulesFor({ kind: ref.kind, scope: ref.scope, name: ref.name, content: fresh ? fresh.content : '', tags }, rules);
      rulesPending.set(ref.kind + '|' + ref.name, res);
      const panel = el.querySelector('[data-panel="rules"]');
      if (panel) panel.innerHTML = rulePanel(res);
    }).catch(() => {
      // 现读失败=诚实终态（不永卡「判定中」——F-08 ①）。
      const panel = el.querySelector('[data-panel="rules"]');
      if (panel) panel.innerHTML = tr('<div class="ob-empty">规则命中判定暂不可读（现读失败）——重进本页即重判。</div>');
    });
  }
}

/* ---------- #17 对象工作台 CRUD：通用新建 / 删除 / 页上 Apply + 缓存即时失效 ---------- */


/** 删除：二次确认必须逐字回显对象名；expectRV 乐观锁；Workflow 特化影响面警示；
 * 成功后 docCache/快照即时收敛，并回清单保留 scope 过滤。 */
async function deleteCurrentObject(el, ctx, ref) {
  let typed = '';
  let reason = '';
  const impact = ref.kind === 'Workflow' ? await workflowDeleteImpactNow(ref, ctx) : null;
  const confirmP = confirmModal({
    initialFocus: '[data-obj-del-input]',
    title: tr('删除对象'),
    confirmText: tr('删除'),
    danger: true,
    body: '<div class="lh-17">' + esc(tr('将永久删除 ')) + '<b>' + esc(ref.kind + '/' + ref.scope + '/' + ref.name) + '</b>' +
      esc(tr('（含版本历史留痕）。此操作不可撤销；请输入对象名确认：')) + '</div>' +
      workflowDeleteNoticeHtml(ref, impact) +
      '<input class="inp mono w-100 mt-25" data-obj-del-input  placeholder="' + esc(ref.name) + '" />' +
      '<input class="inp mono w-100 mt-2" data-obj-del-reason  placeholder="' +
      esc(tr('删除原因（选填，落 apply_log reasonRef）')) + '" />',
  });
  const input = document.querySelector('.chat-modal [data-obj-del-input]');
  const reasonInput = document.querySelector('.chat-modal [data-obj-del-reason]');
  const okBtn = document.querySelector('.chat-modal [data-cc-modal-ok]');
  if (input && okBtn) {
    okBtn.disabled = true;
    input.addEventListener('input', () => { typed = input.value; okBtn.disabled = !deleteNameMatches(typed, ref.name); });
    input.focus();
  }
  if (reasonInput) reasonInput.addEventListener('input', () => { reason = reasonInput.value; });
  if (!await confirmP) return;
  if (!deleteNameMatches(typed, ref.name)) { crudMsg(el, esc(tr('对象名未逐字匹配——删除未执行。'))); return; }
  const r = await ctx.api.deleteObject(ref.kind, ref.scope, ref.name, ref.rv,
    { fieldManager: 'console:delete', reasonRef: String(reason || '').trim() || 'object-page-delete' });
  if (!r.ok) {
    crudMsg(el, esc(tr('删除失败：') + String(r.error || r.status) + docWriteHintOf(r.status)));
    return;
  }
  const ok = await refreshSnapshot(ctx);
  if (!ok) { crudMsg(el, esc(tr('对象已删除，但快照刷新失败——重进页面即收敛。'))); return; }
  crudMsg(el, esc(tr('对象已生效（') + ref.kind + '/' + ref.scope + '/' + ref.name + tr('）。')));
  const cb = pendingDeleteCb; pendingDeleteCb = null;
  if (typeof cb === 'function') { try { cb(ref.kind, ref.scope, ref.name); } catch { /* 回调失败不吞主链成功 */ } return true; }
  // #185 回对象清单并保留当前 scope 过滤（不在清单页硬跳，不丢作用域上下文）。
  listUiState.scope = String(ref.scope || 'global');
  setSharedScope(listUiState.scope);
  ctx.go('objlist');
  return true;
}

/** 页上 Apply（手改最后手段的一等入口）：rv 期望随行，409 显式冲突不静默重基；
 * 成功后本对象 docCache 失效 + 快照现读 + 整屏重绘。
 * #316：design-first 闸 kind（Workflow/Scheme）确认词随 apply 上行；409 design-first
 * 给设计文档写入出口（与新建/对话新建同款交互），版本冲突形态分立不再混报。 */
async function pageApply(el, ctx, ref) {
  const ta = el.querySelector('[data-obj-apply-text]');
  if (!ta) return;
  const content = ta.value;
  const yes = await confirmModal({
    title: tr('Apply 当前文本'), confirmText: tr('Apply'),
    body: esc(tr('按读到的版本 r') + String(ref.rv || 0) + tr(' 保存 ') + ref.kind + '/' + ref.scope + '/' + ref.name +
      tr('？版本变化时报冲突，不覆盖别人改动。')) + applyAckBodyHtml(ref.kind),
  });
  let designAck = false;
  const ackBox = typeof document !== 'undefined' ? document.querySelector('.chat-modal [data-apply-designack]') : null;
  if (ackBox) ackBox.addEventListener('change', () => { designAck = !!ackBox.checked; });
  if (!yes) return;
  designAck = isDesignFirstKind(ref.kind) && readApplyAckOf(document);
  const r = await ctx.api.apply(applyPayloadOf(ref, content, 'console:object-apply', 'object-apply:' + ref.name, designAck));
  if (!r.ok) {
    if (r.status === 409 && r.data && r.data.reason === 'design-first') {
      const dd = (r.data.designDoc && (r.data.designDoc.repo + '/' + r.data.designDoc.path)) || designDocDefaultFor(ref.kind);
      const route = designDocRouteOf(dd.repo, dd.path);
      crudMsg(el, esc(String(r.error || r.status) + tr(' ——先落设计文档再保存：') + (route ? ' #/' + route : '')));
      return;
    }
    crudMsg(el, esc(tr('Apply 失败：') + String(r.error || r.status) +
      (r.status === 409 ? tr('——版本冲突：文本仍在输入框，请重新载入现值后再改。') : '') + docWriteHintOf(r.status)));
    return;
  }
  const ok = await refreshSnapshot(ctx);
  if (!ok) { crudMsg(el, esc(tr('Apply 已生效，但快照刷新失败——重进页面即现读。'))); return; }
  crudMsg(el, esc(tr('Apply 成功（rv=') + String((r.data && r.data.rv) != null ? r.data.rv : '?') + tr('）。')));
  const next = ctx.store.objects().find((o) => o.kind === ref.kind && o.name === ref.name && (o.scope || 'global') === (ref.scope || 'global'));
  if (next && el.isConnected) renderScreen(el, ctx, next);
}

/* ---------- #114 跨屏 CRUD 基建（docs / tags / 对象清单同口径） ----------
 * 写链全站单源：新建=scheme 骨架→Apply（rv=0）；删除=逐字二次确认+expectRV；
 * 失败显式回执（403=受保护 / 409=版本冲突 / 501=后端无删除能力），成功零越权断言。
 * misc.js / tags.js import 本段——不各屏自造 CRUD（#114 裁决）。 */

/** 写面失败补注（status 判别——零吞错误零假成功）。 */
export function docWriteHintOf(status) {
  const st = Number(status) || 0;
  if (st === 403) return tr('——该对象受保护（内置/不可删除），后端已拒绝。');
  if (st === 409) return tr('——版本冲突：现值已变，重读后再试。');
  if (st === 405) return tr('——写通路未开启（当前部署只读）。');
  if (st === 501) return tr('——当前存储后端未提供删除能力。');
  if (st === 404) return tr('——对象已不在册（可能刚被删除）。');
  return '';
}

/* 快照现读前钩子（新建域 hooks——规则/归属索引清空，模块态单源在本文件）。 */
let snapshotHooks = null;

/* 写面回执（跨重绘保真——成功/冲突不被整屏重绘吞掉）；新建域（objects-create-gate.js）同用。 */
let crudNotice = '';

function crudNoticeHtml() {
  return crudNotice ? '<div class="small faint mb-2">' + crudNotice + '</div>' : '';
}

export function crudMsg(el, text) {
  crudNotice = String(text || '');
  const slot = el && el.querySelector ? el.querySelector('[data-obj-crud-msg]') : null;
  if (slot) slot.innerHTML = crudNoticeHtml();
}

/** 写成功后现读快照（docCache 失效+规则/归属索引清空+快照现读——切换器与快照同轮收敛）；
 * objects-create-gate.js 新建域复用（hooks 注入——模块态不复制）。gate 的 refreshSnapshot
 * 委托本函数（零第二写路径）。 */
export async function refreshSnapshot(ctx) {
  if (ctx.store && typeof ctx.store.clearDocCache === 'function') ctx.store.clearDocCache();
  if (snapshotHooks && typeof snapshotHooks.beforeSnapshotReread === 'function') snapshotHooks.beforeSnapshotReread();
  const r = await ctx.api.snapshot();
  if (r.ok && r.data) ctx.store.init(r.data);
  return !!r.ok;
}


/* #316：新建域 hooks 注入（规则/归属索引清空随快照现读同轮——模块态单源）。 */
snapshotHooks = {
  beforeSnapshotReread: () => {
    rulesPending.clear();
    pickerServices.clear();
    pickerRestRefs = null;
    pickerState.offset = 0;
  },
};

/** 跨屏 CRUD 回执条（slot=[data-doc-crud-msg]——跨重绘保真由各屏自持）。 */
export function docCrudNoticeHtml(text) {
  return String(text || '') ? '<div class="small faint mb-2">' + String(text) + '</div>' : '';
}

/* 删除成功后的跨屏回调（单槽——最近一次调用生效；docs/tags 屏用它做重绘/深链）。
 * 新建回调槽随 openDocCreateModal 单源在 objects-create-gate.js。 */
let pendingDeleteCb = null;

/** 通用删除（复用 deleteCurrentObject 的逐字确认+expectRV 链；onDeleted=成功回调）。 */
export function openDocDeleteModal(rootEl, ctx, ref, onDeleted) {
  const host = rootEl || (typeof document !== 'undefined' ? document.querySelector('.cc-app') : null);
  if (!host) return Promise.resolve(false);
  if (typeof onDeleted === 'function') pendingDeleteCb = onDeleted;
  return deleteCurrentObject(host, ctx, ref);
}

/** 快照现读（docCache 失效+快照重读——workflows.js 等 import 本单点，零 store 改写）。 */
export async function refreshSnapshotOf(ctx) { return refreshSnapshot(ctx); }


/** doc 屏回执写入（misc.js/tags.js 消费——slot 缺席=静默保真到状态，无弹窗）。 */
export function docCrudMsg(rootEl, text) {
  const slot = rootEl && rootEl.querySelector ? rootEl.querySelector('[data-doc-crud-msg]') : null;
  if (slot) slot.innerHTML = docCrudNoticeHtml(text);
}

/* ---------- #15 对象切换器：四维过滤 + 搜索 + 分页 + 显式截断 + 声明排序 ----------
 * 纯函数先行（node 直测）：服务归属从正文 ownerRefs（ServiceDesc/ServiceInstance）读，
 * 正文未载/缺席按 scope 形态降级并显式标注；排序按 scheme kind 桶序 + name 字典序，
 * 不再吃 Go map 键序。硬上限 PICKER_CAP=500：到顶显式「还有 N 个」形态，零静默截断。 */
export const PICKER_PAGE = 20;
export const PICKER_CAP = 500;

const pickerState = { kind: '', scope: '', service: '', q: '', offset: 0, open: false };
const pickerServices = new Map();
let pickerRestRefs = null; // 首次展开经 REST /v1/objects/{kind} 现读清单（快照之外的在册对象也可见）
let pickerSvcHydration = null;

/** 快照 ∪ REST 清单（同键以快照为先——快照权威；REST 补快照外新对象）。 */
export function mergeObjectRefs(snapshot, restByKind) {
  const seen = new Set();
  const out = [];
  const add = (o) => {
    const k = String((o && o.kind) || '') + '|' + String((o && o.scope) || 'global') + '|' + String((o && o.name) || '');
    if (!seen.has(k)) { seen.add(k); out.push(o); }
  };
  (snapshot || []).forEach(add);
  Object.keys(restByKind || {}).forEach((kind) => (restByKind[kind] || []).forEach(add));
  return out;
}

function pickerObjectsOf(ctx) {
  return mergeObjectRefs(ctx.store.objects(), pickerRestRefs);
}

function pickerKey(o) {
  return String((o && o.kind) || '') + '|' + String((o && o.scope) || 'global') + '|' + String((o && o.name) || '') + '|' + (Number(o && o.rv) || 0);
}

/** scope → 归属系统（builtin/global 原词；systems/<s>/… → <s>）。 */
export function serviceOfScope(scope) {
  const s = String(scope == null ? '' : scope).trim();
  if (!s) return 'global';
  if (s === 'global' || s === 'builtin') return s;
  const m = /^systems\/([^/]+)/.exec(s);
  return m ? m[1] : s.split('/')[0];
}

/** 正文 ownerRefs → 归属系统名（ServiceDesc/ServiceInstance 优先；零命中=空串）。 */
export function serviceOfDoc(content) {
  const s = String(content == null ? '' : content);
  let src = s;
  if (s.startsWith('---')) {
    const end = s.indexOf('\n---', 3);
    if (end > 3) src = s.slice(3, end);
  }
  const d = loadYaml(src);
  if (!d || typeof d !== 'object') return '';
  const meta = d.metadata && typeof d.metadata === 'object' ? d.metadata : {};
  const spec = d.spec && typeof d.spec === 'object' ? d.spec : {};
  const refs = [].concat(d.ownerRefs || [], meta.ownerRefs || [], spec.ownerRefs || []);
  for (const r of refs) {
    let kind = '';
    let name = '';
    if (typeof r === 'string') {
      const parts = r.split('/');
      // 三段对象键 <Kind>/<scope>/<name> 与两段 <scope>/<name> 两形态（后者无 Kind 不猜归属）。
      if (parts.length >= 3 && /^Service(Desc|Instance)$/.test(parts[0])) {
        kind = parts[0];
        name = parts[parts.length - 1];
      } else {
        kind = parts.length > 1 ? parts[parts.length - 2] : '';
        name = parts[parts.length - 1];
      }
    } else if (r && typeof r === 'object') {
      kind = String(r.kind || '');
      name = String(r.name || '');
    }
    if (/^Service(Desc|Instance)$/.test(kind) && name) return name;
  }
  return '';
}

/** 单 ref 的归属系统：ownerRefs 现读命中优先，缺席按 scope 推。 */
export function serviceOfRef(ref, ctx, cache) {
  const c = cache || pickerServices;
  const key = pickerKey(ref);
  if (c.has(key)) return c.get(key);
  let fallback = serviceOfScope(ref && ref.scope);
  if (ctx && ctx.store && typeof ctx.store.cachedDoc === 'function') {
    const hit = ctx.store.cachedDoc(ref.kind, ref.scope, ref.name, ref.rv);
    if (hit && hit.content) fallback = serviceOfDoc(hit.content) || fallback;
  }
  return fallback;
}

/** #156 清单 service 归属（纯函数）：正文 ownerRefs 的 ServiceDesc/Instance 优先，
 * 缺席才按 scope 推——二层 service tab 与对象选择器同源，不把 systems/x 一律当 x。 */
export function objlistServiceOf(ref, content) {
  return serviceOfDoc(content) || serviceOfScope(ref && ref.scope);
}

/** 声明排序：scheme kind 桶序（未知 kind 殿后）→ kind → scope → name 字典序。 */
export function sortedObjectRefs(objs, kindOrder) {
  const rank = new Map();
  (kindOrder || []).forEach((k, i) => { rank.set(String(k && k.name ? k.name : k), i); });
  const cmp = (a, b) => (a < b ? -1 : a > b ? 1 : 0);
  return (objs || []).slice().sort((a, b) => {
    const ka = String((a && a.kind) || '');
    const kb = String((b && b.kind) || '');
    const ra = rank.has(ka) ? rank.get(ka) : rank.size + 1;
    const rb = rank.has(kb) ? rank.get(kb) : rank.size + 1;
    return ra - rb || cmp(ka, kb) || cmp(String((a && a.scope) || 'global'), String((b && b.scope) || 'global')) ||
      cmp(String((a && a.name) || ''), String((b && b.name) || ''));
  });
}

/** 四维过滤（kind + scope + service + 关键词；关键词查 name/标题/scope/归属，大小写不敏感）。 */
export function filterObjectRefs(objs, filters, serviceOf) {
  const f = filters || {};
  const q = String(f.q == null ? '' : f.q).trim().toLowerCase();
  const svc = typeof serviceOf === 'function' ? serviceOf : ((o) => serviceOfScope(o && o.scope));
  return (objs || []).filter((o) => {
    if (!o) return false;
    if (f.kind && String(o.kind) !== String(f.kind)) return false;
    if (f.scope && String(o.scope || 'global') !== String(f.scope)) return false;
    const service = svc(o);
    if (f.service && String(service) !== String(f.service)) return false;
    if (!q) return true;
    const raw = o.raw && typeof o.raw === 'object' ? o.raw : {};
    const hay = [o.kind, o.name, o.scope, service, raw.title, raw.summary].map((x) => String(x == null ? '' : x).toLowerCase()).join(' ');
    return hay.includes(q);
  });
}

/** 分页（有界展示：cap 到顶即停，hidden 显式计数——零静默截断）。 */
export function pageObjectRefs(rows, offset, pageSize, cap) {
  const all = rows || [];
  const size = Math.max(1, Number(pageSize) || PICKER_PAGE);
  const limit = Math.max(1, Number(cap) || PICKER_CAP);
  const off = Math.max(0, Number(offset) || 0);
  const shown = all.slice(off, Math.min(off + size, limit));
  const next = off + shown.length < all.length && off + shown.length < limit ? off + shown.length : null;
  return { rows: shown, total: all.length, next, hidden: Math.max(0, all.length - off - shown.length),
    capped: all.length > limit };
}

/** 结果区（单独重绘——输入/选择不整屏重建，焦点保真）。 */
function pickerResultsHtml(el, ctx, ref) {
  const objs = sortedObjectRefs(pickerObjectsOf(ctx), ctx.store.kinds());
  if (!objs.length) return '';
  const svcOf = (o) => serviceOfRef(o, ctx);
  const rows = filterObjectRefs(objs, pickerState, svcOf);
  const pg = pageObjectRefs(rows, pickerState.offset, PICKER_PAGE, PICKER_CAP);
  if (!rows.length) {
    return '<div class="ob-empty">' + esc(tr('无匹配对象——放宽过滤词再找（在册 ') + objs.length + tr('）。')) + '</div>';
  }
  const body = pg.rows.map((o) => {
    const key = o.kind + '/' + (o.scope || 'global') + '/' + o.name;
    const cur = ref && key === ref.kind + '/' + (ref.scope || 'global') + '/' + ref.name;
    return '<button type="button" class="btn btn-secondary sm obj-pick-row' + (cur ? ' is-active' : '') + '" data-go="' +
      esc(objRoute(o.kind, o.scope || 'global', o.name)) + '">' + esc(o.kind + ' · ' + o.name) +
      '<span class="small faint"> ' + esc((o.scope || 'global') + ' · ' + svcOf(o)) + '</span></button>';
  }).join(' ');
  const foot = '<div class="small faint mt-2">' +
    esc(tr('显示 ') + pg.rows.length + tr(' / 匹配 ') + pg.total + tr(' / 在册 ') + objs.length) +
    (pg.hidden > 0 ? ' · ' + esc(tr('还有 ') + pg.hidden + tr(' 个未显示——用过滤缩小范围或点「加载更多」。')) : '') +
    (pg.capped && pg.next == null ? ' · ' + esc(tr('本页最多显示 ') + PICKER_CAP + tr(' 个——请用过滤缩小范围。')) : '') +
    '</div>' + (pg.next != null ? '<button type="button" class="btn btn-secondary sm" data-pk-more>' +
      esc(tr('加载更多（还有 ') + pg.hidden + tr(' 个）')) + '</button>' : '');
  return body + foot;
}

function paintPickerResults(el, ctx, ref) {
  const box = el.querySelector('[data-pk-results]');
  if (box) box.innerHTML = pickerResultsHtml(el, ctx, ref);
}

/** 切换器（R-UX-10 升级 #15）：默认折叠只占一行；展开后四维过滤+搜索+分页，
 * 不再 300 条硬截平铺（超过阈值显式「还有 N 个」）。 */
function pickerHtml(el, ctx, ref) {
  const objs = pickerObjectsOf(ctx);
  if (!objs.length) return '';
  const uniq = (xs) => Array.from(new Set(xs.filter(Boolean).map(String))).sort();
  const kinds = uniq(objs.map((o) => o.kind));
  const scopes = uniq(objs.map((o) => o.scope || 'global'));
  const services = uniq(objs.map((o) => serviceOfRef(o, ctx)));
  return '<div class="obj-picker" data-obj-picker-panel>' +
    '<button type="button" class="btn btn-secondary sm" data-pk-toggle title="' + esc(tr('按类型/作用域/归属/名称定位对象')) + '">' +
    esc(tr('切换对象（') + objs.length + tr(' 在册）')) + (pickerState.open ? ' ▴' : ' ▾') + '</button>' +
    '<span class="small faint ml-2">' + esc(tr('当前：') + (ref ? ref.kind + '/' + ref.name : tr('未选'))) + '</span>' +
    '<div class="mt-2" data-pk-body ' + (pickerState.open ? '' : ' hidden') + '>' +
    filterBar({},
      filterSelect({ label: tr('作用域'), attrs: 'data-pk-scope', value: pickerState.scope, options: scopes, all: tr('全部作用域') }),
      filterSelect({ label: tr('类型'), attrs: 'data-pk-kind', value: pickerState.kind, options: kinds, all: tr('全部类型') }),
      filterSelect({ label: tr('归属'), attrs: 'data-pk-service', value: pickerState.service, options: services, all: tr('全部归属') }),
      filterSearch({ label: tr('搜名称或标题'), attrs: 'data-pk-q', value: pickerState.q })) +
    '<div class="small faint my-15">' +
    esc(tr('归属取正文 ownerRefs（未载正文按作用域推）；结果按类型/名称排序，每页 ') + PICKER_PAGE + tr(' 条。')) +
    '</div><div data-pk-results>' + pickerResultsHtml(el, ctx, ref) + '</div></div></div>';
}

/** 首次展开：①REST 清单现读（补快照外对象——api.listObjects 真正落地）；
 * ②现读正文补 ownerRefs 归属（有界 120 份、并发 8；失败按 scope 推诚实标注）。 */
async function hydratePickerServices(el, ctx, ref) {
  if (pickerSvcHydration) return pickerSvcHydration;
  const p = (async () => {
    if (!pickerRestRefs) {
      const rest = {};
      const kinds = (ctx.store.kinds() || []).map((k) => String(k && k.name ? k.name : k)).filter(Boolean).slice(0, 40);
      await Promise.all(kinds.map(async (kind) => {
        try {
          const r = await ctx.api.listObjects(kind, ''); // scope 空=跨 scope 枚举（后端同语义）
          if (!r.ok || !r.data || !Array.isArray(r.data.objects)) return;
          rest[kind] = r.data.objects.map((o) => ({
            kind, scope: String((o && o.scope) || 'global'), name: String((o && o.name) || ''),
            rv: Number((o && o.resourceVersion) || 0) || 0, raw: o,
          })).filter((o) => o.name);
        } catch { /* 单 kind 读失败=跳过 */ }
      }));
      pickerRestRefs = rest;
    }
    const objs = sortedObjectRefs(pickerObjectsOf(ctx), ctx.store.kinds()).slice(0, 120);
    const missing = objs.filter((o) => !pickerServices.has(pickerKey(o)));
    for (let i = 0; i < missing.length; i += 8) {
      await Promise.all(missing.slice(i, i + 8).map(async (o) => {
        const cached = ctx.store.cachedDoc ? ctx.store.cachedDoc(o.kind, o.scope, o.name, o.rv) : null;
        let content = cached && cached.content ? cached.content : '';
        if (!content) {
          try {
            const r = await ctx.api.object(o.kind, o.scope, o.name);
            if (r.ok && r.data && r.data.content != null) content = String(r.data.content);
          } catch { /* 现读失败=按 scope 推，零编造 */ }
        }
        pickerServices.set(pickerKey(o), objlistServiceOf(o, content));
      }));
    }
    if (el.isConnected) paintPickerResults(el, ctx, ref);
  })().catch(() => {});
  pickerSvcHydration = p;
  p.then(() => { if (pickerSvcHydration === p) pickerSvcHydration = null; });
  return p;
}

function bindPicker(el, ctx, ref) {
  const panel = el.querySelector('[data-obj-picker-panel]');
  if (!panel) return;
  const toggle = panel.querySelector('[data-pk-toggle]');
  if (toggle) toggle.addEventListener('click', () => {
    pickerState.open = !pickerState.open;
    const body = panel.querySelector('[data-pk-body]');
    if (body) body.hidden = !pickerState.open;
    toggle.textContent = tr('切换对象（') + pickerObjectsOf(ctx).length + tr(' 在册）') + (pickerState.open ? ' ▴' : ' ▾');
    if (pickerState.open) hydratePickerServices(el, ctx, ref).then(() => paintPickerResults(el, ctx, ref));
  });
  panel.addEventListener('change', (ev) => {
    const el2 = ev.target;
    const key = el2 && el2.dataset && ['kind', 'scope', 'service'].find((k) => el2.hasAttribute('data-pk-' + k));
    if (!key) return;
    pickerState[key] = String(el2.value || '');
    pickerState.offset = 0;
    paintPickerResults(el, ctx, ref);
  });
  panel.addEventListener('input', (ev) => {
    const el2 = ev.target;
    if (!el2 || !el2.hasAttribute || !el2.hasAttribute('data-pk-q')) return;
    pickerState.q = String(el2.value || '');
    pickerState.offset = 0;
    paintPickerResults(el, ctx, ref);
  });
  panel.addEventListener('click', (ev) => {
    const more = ev.target && ev.target.closest && ev.target.closest('[data-pk-more]');
    if (!more) return;
    pickerState.offset += PICKER_PAGE;
    paintPickerResults(el, ctx, ref);
  });
}

const rulesPending = new Map(); // 会话内规则命中结果（键 kind|name——换对象现判不跨对象复用）

/* ========== #74 对象工作台路由拆分：清单屏 + 单对象 session 编辑屏 ========== */

/** 终态词表（对象自己声明的生命周期/状态/immutable 字段；零硬编码名字名单）。 */
export const OBJ_TERMINAL = new Set([
  'archived', 'archive', 'ended', 'end', 'done', 'finished', 'completed', 'complete',
  'closed', 'close', 'timeout', 'timed-out', 'stalled', 'aborted', 'terminated', 'terminal',
  'retired', 'frozen', 'locked', 'readonly', 'read-only', 'immutable', 'landed', 'rejected',
  'failed', 'canceled', 'cancelled', 'succeeded', 'success', 'invalidated',
]);

/** 对象正文 → YAML 树（frontmatter / 纯 yaml 双形态）。 */
export function objTreeOf(content) {
  const s = String(content == null ? '' : content);
  if (s.startsWith('---')) {
    const { fm } = splitFrontmatter(s);
    return loadYaml(fm) || {};
  }
  return loadYaml(s) || {};
}

const boolOf = (v) => v === true || String(v).toLowerCase() === 'true';
const stringOf = (v) => String(v == null ? '' : v).trim().toLowerCase();

/** 生命周期/固定约束判定（纯函数；判定只取对象声明与 scheme 声明，零硬编码名单）：
 * 终态 lifecycle / status.phase、immutable、immutableNodes、builtin 固定对象、归档标记
 * 任一命中 → 不可编辑。返回 {editable, code, word, reason}。
 * code: editable|terminal|immutable|immutableNodes|builtin|archived。 */
export function editabilityOf(obj, content, kindReg) {
  const o = obj || {};
  // #333 ③：raw SessionLog 默认只读（禁 AI 修改，需改历史记录须显式解锁+审计留痕）。
  if (isRawSessionLogObject(o)) {
    return { editable: false, code: 'terminal', word: tr('只读会话'), reason: tr('原始会话记录默认只读（禁 AI 修改）') };
  }
  const tree = objTreeOf(content);
  const spec = (tree.spec && typeof tree.spec === 'object') ? tree.spec : {};
  const meta = (tree.metadata && typeof tree.metadata === 'object') ? tree.metadata : {};
  const status = (tree.status && typeof tree.status === 'object') ? tree.status : {};
  const regName = String(kindReg && (kindReg.name || kindReg.kind) || '');
  const regSpec = (kindReg && kindReg.spec && typeof kindReg.spec === 'object') ? kindReg.spec : {};
  const life = [spec.lifecycle, spec.phase, meta.lifecycle, status.phase, status.lifecycle, tree.lifecycle]
    .map(stringOf).find((v) => v && OBJ_TERMINAL.has(v)) || '';
  if (life) return { editable: false, code: 'terminal', word: tr('已归档'), reason: tr('生命周期已结束（') + life + tr('）——不提供编辑入口') };
  if (boolOf(spec.immutable) || boolOf(meta.immutable) || boolOf(tree.immutable) ||
      boolOf(regSpec.immutable) || boolOf(spec.locked) || boolOf(meta.locked)) {
    return { editable: false, code: 'immutable', word: tr('不可编辑'), reason: tr('对象声明为固定/锁定——不提供编辑入口') };
  }
  if (boolOf(spec.immutableNodes) || boolOf(regSpec.immutableNodes)) {
    return { editable: false, code: 'immutableNodes', word: tr('不可编辑'), reason: tr('节点拓扑锁定——不提供编辑入口') };
  }
  if (boolOf(meta.archived) || boolOf(tree.archived) || boolOf(status.archived)) {
    return { editable: false, code: 'archived', word: tr('已归档'), reason: tr('对象已归档——不提供编辑入口') };
  }
  // 系统固定对象：scheme kind 声明 builtin=true 且对象名在该 kind 的 builtinSet 内（声明驱动，零名单硬编码）。
  const builtinSet = Array.isArray(kindReg && kindReg.builtinSet) ? kindReg.builtinSet.map(String) : [];
  const editableWorkflow = o.kind === 'Workflow' && spec.immutableNodes === false;
  if (!editableWorkflow && (kindReg && kindReg.builtin === true) && builtinSet.includes(String(o.name || '')) && regName === String(o.kind || '')) {
    return { editable: false, code: 'builtin', word: tr('不可编辑'), reason: tr('系统固定对象——不提供编辑入口') };
  }
  return { editable: true, code: 'editable', word: tr('可编辑'), reason: '' };
}

function separateObjectKind(kind) {
  return ['Event', 'Secret', 'SessionLog'].includes(kind);
}

function canListInEditor(ref, ctx, indexed) {
  if (separateObjectKind(ref.kind) || isReportArchiveObject(ref)) return false;
  return (indexed?.editable || editabilityOf(ref, indexed?.content || '', findKindReg(ctx, ref.kind))).editable;
}

/** #75 分类投影来源优先级：上层显式注入 ctx.categories > 快照 docTypes/scheme/kinds >
 * 现读 GET /v1/scheme（tags.js 同款 30s 缓存）。投影缺席=空 Map（保守 design，绝不靠文件名猜）。 */
export function schemeCatsOfCtx(ctx) {
  if (ctx && ctx.categories && typeof ctx.categories.get === 'function') return ctx.categories;
  const store = ctx && ctx.store;
  const get = store && typeof store.get === 'function' ? (k) => store.get(k) : () => null;
  const kinds = store && typeof store.kinds === 'function' ? store.kinds() : null;
  return schemeCategories(get('docTypes'), get('scheme'), kinds, ctx && ctx.schemeProjection);
}

/** #156 scheme/快照名单投影（scopes/systems）：store 顶层 / scheme 节点 / ctx 注入均可；缺席=空表。
 * 与文档库 #109 同口径：前端零硬编码名单，CORE 由投影/当前视图自识别。 */
function schemeListProjectionOf(ctx, key) {
  const get = (k) => (ctx && ctx.store && typeof ctx.store.get === 'function' ? ctx.store.get(k) : undefined);
  const fromNode = (node) => {
    if (!node || typeof node !== 'object') return [];
    const v = node[key] || (node.spec && node.spec[key]);
    return Array.isArray(v) ? v.map(String) : [];
  };
  const sources = [get(key), get('scheme'), ctx && ctx.schemeProjection];
  for (const s of sources) {
    const list = Array.isArray(s) ? s.map(String) : fromNode(s);
    if (list.length) return list;
  }
  return [];
}

/** #156 作用域选项 + 默认作用域（纯函数）：scheme 投影/当前 core 视图优先，在册 scopes 兜底；
 * 缺席=空串（全部）。默认 scope 恒取真实在册投影，绝不写死某个 scope 名。
 * T-UI-01（2026-12-04）：无显式投影=默认 all（''）——旧「字母序首个域 scope」降级让
 * #/obj 打开即 0 行假象；默认必须全量。 */
export function objlistScopeFacets(objs, ctx) {
  const list = Array.isArray(objs) ? objs : [];
  const scopes = Array.from(new Set(list.map((o) => String((o && o.scope) || 'global')))).sort();
  const selfScope = ctx && (ctx.coreScope || (ctx.view === 'core' ? ctx.scope : ''));
  const prefer = schemeListProjectionOf(ctx, 'scopes').concat(selfScope ? [String(selfScope)] : []);
  let defaultScope = '';
  for (const s of prefer) { if (scopes.indexOf(s) >= 0) { defaultScope = s; break; } }
  return { scopes, defaultScope };
}

/** #156 名称/关键词即时过滤（filterRunsOf 同族纯函数）：大小写不敏感，零命中=空表。 */
export function objlistSearchOf(rows, q, serviceOf) {
  const key = String(q == null ? '' : q).trim().toLowerCase();
  const list = Array.isArray(rows) ? rows : [];
  if (!key) return list.slice();
  const svc = typeof serviceOf === 'function' ? serviceOf : ((o) => serviceOfScope(o && o.scope));
  return list.filter((o) => {
    if (!o) return false;
    const raw = o.raw && typeof o.raw === 'object' ? o.raw : {};
    // #156 关键词含对象自带 tag（ref/行投影携带时）——tag 是对象的关键词维度，零额外请求。
    const tags = [].concat(Array.isArray(o.tags) ? o.tags : [], Array.isArray(o.labels) ? o.labels : []);
    const hay = [o.kind, o.name, o.scope, svc(o), raw.title, raw.summary, tags.join(' ')]
      .map((x) => String(x == null ? '' : x).toLowerCase()).join(' ');
    return hay.includes(key);
  });
}

/** 清单过滤。
 * 分类（#75）另走 f.categories：缺省 ['design']，运行时默认不展示；形态由 scheme 投影注入。 */
export function objlistFilters(p, state) {
  const a = p || {};
  const b = state || {};
  return {
    kind: String(a.kind || b.kind || ''), scope: String(a.scope || b.scope || ''),
    tag: String(a.tag || b.tag || ''), q: String(a.q || b.q || ''),
    service: String(a.service || b.service || ''),
    page: Math.max(1, Number(b.page) || 1),
  };
}

/** 计数投影（#156 左 kind / 顶层 service tab 徽标）：自身维度不计入，其余维度同口径叠加。 */
function objlistCountBy(rows, valueOf) {
  const m = new Map();
  (rows || []).forEach((o) => {
    const k = String(valueOf(o) || tr('未归属'));
    m.set(k, (m.get(k) || 0) + 1);
  });
  return Array.from(m, ([value, count]) => ({ value, count }))
    .sort((a, b) => b.count - a.count || (a.value < b.value ? -1 : 1));
}

/** 清单行投影：序号（跨页稳定）+ 标签 + 可编辑判定（声明驱动）+ 左右联动计数（#156）。 */
export function objlistRows(objs, filters, ctx, tagIndex) {
  const f = filters || {};
  const all = sortedObjectRefs(objs || [], ctx && ctx.store && typeof ctx.store.kinds === 'function' ? ctx.store.kinds() : []);
  // #333 ⑤：SessionLog raw 从对象维度分离（归「会话」入口），默认过滤。
  const nonRaw = f.editableOnly ? all.filter((o) => canListInEditor(o, ctx, tagIndex?.get(pickerKey(o))))
    : f.includeRawSessionLog ? all : all.filter((o) => !isRawSessionLogObject(o));
  // #75：先按 scheme 投影剔除运行时（默认只勾设计），其余过滤口径不变。
  const base = filterByCategory(nonRaw, schemeCatsOfCtx(ctx), f.categories);
  const svcOf = (o) => tagIndex && tagIndex.has(pickerKey(o)) ? tagIndex.get(pickerKey(o)).service : serviceOfScope(o && o.scope);
  const withTag = (rows) => {
    if (!f.tag) return rows;
    const tag = String(f.tag);
    return rows.filter((o) => {
      const v = tagIndex && tagIndex.get(pickerKey(o));
      const tags = (v && v.tags) || [];
      return tags.some((t) => t === tag || t.endsWith(':' + tag));
    });
  };
  // 各维过滤同状态叠加（#109 口径）；搜索=filterRunsOf 同族纯函数（#156 即时过滤）。
  const dims = (patch) => withTag(objlistSearchOf(
    filterObjectRefs(base, Object.assign({}, f, patch, { q: '' }), svcOf), f.q, svcOf));
  const kindPool = dims({ kind: '' });   // 左栏计数：当前 scope/service/tag/q 下各 kind 的命中数
  const servicePool = dims({ service: '' }); // 二层 tab 计数：当前 scope/kind/tag/q 下各 service 的命中数
  const rows = dims({});
  const size = PICKER_PAGE;
  const off = (f.page - 1) * size;
  const pg = pageObjectRefs(rows, off, size, PICKER_CAP);
  const facets = objlistScopeFacets(objs, ctx);
  return {
    total: rows.length, registered: all.length, page: f.page, pageSize: size,
    pages: Math.max(1, Math.ceil(Math.min(rows.length, PICKER_CAP) / size)),
    scopes: facets.scopes, defaultScope: facets.defaultScope,
    kinds: objlistCountBy(kindPool, (o) => o.kind),
    services: objlistCountBy(servicePool, svcOf),
    rows: pg.rows.map((o, i) => {
      const v = tagIndex && tagIndex.get(pickerKey(o));
      return { ref: o, no: off + i + 1, key: pickerKey(o),
        tags: (v && v.tags) || [], service: svcOf(o),
        editable: editabilityOf(o, (v && v.content) || '', findKindReg(ctx, o.kind)) };
    }),
  };
}

let kindRegCache = []; // GET /v1/scheme/kinds 现读声明（缺席=空表，零硬编码名单）
let kindRegOnce = null;
function findKindReg(ctx, kind) {
  const cached = kindRegCache.find((k) => k && (k.name || k.kind) === kind);
  if (cached) return cached;
  const kinds = (ctx && ctx.store && typeof ctx.store.kinds === 'function') ? ctx.store.kinds() : [];
  const hit = (kinds || []).find((k) => k && (k.name || k.kind) === kind) || null;
  if (hit) return hit;
  // 快照 schemeKinds 可能只给名字串——用名字造最小声明。
  const named = (kinds || []).find((k) => String(k) === String(kind));
  return named ? { name: String(named) } : null;
}

/** kind 定义按需现读（GET /v1/scheme/kinds）——只在清单/编辑屏首帧取，失败=降级快照名字，零硬编码。
 * 取到后原位重绘一次（保真：kindRegOnce 只置一次，重绘不再触发请求）。 */
function hydrateKindRegs(el, ctx) {
  if (kindRegOnce || !ctx || !ctx.api || typeof ctx.api.kinds !== 'function') return;
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  kindRegOnce = ctx.api.kinds().then((r) => {
    if (r && r.ok && r.data && Array.isArray(r.data.kinds) && r.data.kinds.length) {
      kindRegCache = r.data.kinds;
      if (el.isConnected && (typeof location === 'undefined' || location.hash === stamp)) {
        if (ctx.route === 'objlist') renderList(el, ctx);
        else if (ctx.params && ctx.params.kind && ctx.params.name) {
          const objs = ctx.store.objects();
          const hit = objs.find((o) => o.kind === ctx.params.kind && o.name === ctx.params.name &&
            (o.scope || 'global') === (ctx.params.scope || 'global'));
          if (hit) renderEditor(el, ctx, hit);
        }
      }
    }
  }).catch(() => {});
}

/** session 回复 → 草稿栈（最后一个合法 YAML 块为当前草稿；累积不丢历史）。 */
export function sessionDraftsOf(rows, format = '') {
  const out = [];
  (rows || []).forEach((r) => {
    if (!r || r.kind !== 'assistant' || !r.text) return;
    const y = format ? extractDocBlock(r.text) : extractYamlBlock(r.text);
    if (!y || (format === 'frontmatter' && !splitFrontmatter(y).fm)) return;
    if (out.length && out[out.length - 1] === y) return;
    out.push(y);
  });
  return out;
}

/** session 编辑屏模型（左成品 / 右会话；草稿 diff 纯函数）。 */
export function objSessionModelOf(rows, current, active, saved = '', format = '') {
  const drafts = sessionDraftsOf(rows, format);
  if (saved && drafts[0] !== saved) drafts.unshift(saved);
  const idx = drafts.length ? Math.min(Math.max(0, Number(active) || 0), drafts.length - 1) : -1;
  const next = idx >= 0 ? drafts[idx] : '';
  const lines = diffLines(String(current || ''), next);
  return { rows: rows || [], drafts, active: idx, next,
    changed: !!next && next !== String(current || ''), hunks: hunksOf(lines), lines };
}

/** 清单屏 HTML（纯函数）：过滤区、对象列表与分页。 */
export function objlistScreenHtml(view, filters) {
  const f = filters || {};
  const v = view || { rows: [], total: 0, registered: 0, page: 1, pages: 1, pageSize: PICKER_PAGE };
  const body = v.rows.map((r) => {
    const g = r.editable;
    // #123 R-UX-11 §4：徽章权重=信息价值——常态「可编辑」零噪音，只在受限/异常态出告警徽章。
    const editBadge = g && !g.editable ? chip(g.word || tr('不可编辑'), 'warn') : '';
    const target = listRoute(objRoute(r.ref.kind, r.ref.scope || 'global', r.ref.name), { from: v.returnTo });
    return '<div class="objlist-result" data-objs-row="' + esc(r.key) + '">' +
      '<div class="objlist-result-name"><a class="lk" href="#/' + esc(target) + '" data-go="' + esc(target) + '">' +
      esc(r.ref.title || r.ref.name) + '</a> ' + editBadge +
      (r.ref.summary ? '<p class="obj-result-summary">' + esc(trunc(r.ref.summary, 150)) + '</p>' : '') +
      (r.tags.length ? '<div class="mr-sub small">' + r.tags.map((t) => chip('#' + t, 'topic')).join(' ') + '</div>' : '') +
      '</div><code>' + esc(r.ref.kind) + '</code><span class="small faint">' + esc(r.ref.scope || 'global') +
      '</span><span class="w-ev-time">' + chip('r' + String(r.ref.rv || 0), 'mute') + ' ' +
      copyLinkBtn(objRoute(r.ref.kind, r.ref.scope || 'global', r.ref.name)) + '</span></div>';
  }).join('') || '<div class="ob-empty" data-objs-empty>' + esc(v.message || tr('当前过滤无命中')) +
    (v.retry ? ' <button type="button" class="btn btn-secondary sm" data-objs-retry>' + esc(tr('重试')) + '</button>' : '') + '</div>';
  const kinds = [...new Set([f.kind, ...(v.kinds || []).map((row) => row.value)].filter((kind) => kind && !separateObjectKind(kind)))];
  const services = [...new Set([f.service, ...(v.services || []).map((row) => row.value)].filter(Boolean))];
  const scopeVals = (f.scopeValues && f.scopeValues.length) ? f.scopeValues : (v.scopes || []);
  // #123：分页=上一页/下一页 + 计数形态；裸「1/16」清零；在册计数全屏只出这一处。
  const pager = v.server ? (v.pager + '<p class="small faint">' + esc(tr('在册 ') + v.registered +
    tr(' 个 · 匹配 ') + (v.total ?? '…') + tr(' · 本页 ') + v.rows.length + tr(' 条')) + '</p>') : ('<div class="obj-pager">' +
    '<button type="button" class="btn btn-secondary sm" data-objs-page="prev"' + (v.page <= 1 ? ' disabled' : '') + '>' + esc(tr('上一页')) + '</button>' +
    '<button type="button" class="btn btn-secondary sm" data-objs-page="next"' + (v.page >= v.pages ? ' disabled' : '') + '>' + esc(tr('下一页')) + '</button>' +
    '<span class="small faint">' + esc(tr('第 ') + v.page + tr(' 页 · 共 ') + v.pages + tr(' 页 · 在册 ') + v.registered +
      tr(' 个 · 匹配 ') + v.total + tr(' · 本页 ') + v.rows.length + tr(' 条')) + '</span></div>');
  const browse = f.editableOnly === false;
  const format = f.format || '';
  const browseLink = (route, label, active) => '<a class="btn btn-chip sm' + (active ? ' active' : '') +
    '" href="#/' + esc(route) + '"' + (active ? ' aria-current="page"' : '') + '>' + esc(tr(label)) + '</a>';
  const nav = '<nav class="object-catalogue-tabs" aria-label="' + esc(tr('对象视图')) + '">' +
    browseLink('obj?scope=*', '可编辑', !browse) + browseLink(objectBrowseRoute(), '全部对象', browse && !format) +
    browseLink(objectBrowseRoute({ format: 'connection' }), '连接对象', browse && format === 'connection') +
    browseLink(objectBrowseRoute({ format: 'report' }), '报告对象', browse && format === 'report') + '</nav>';
  return nav + filterBar({ className: 'obj-filter-bar', attrs: 'data-objs-bar' },
    filterSelect({ label: tr('作用域'), attrs: 'data-objs-scope', value: f.scope, options: scopeVals, all: tr('全部作用域') }),
    filterSelect({ label: tr('类型'), attrs: 'data-objs-kind', value: f.kind, options: kinds, all: tr('全部类型') }),
    filterSelect({ label: tr('服务'), attrs: 'data-objs-service', value: f.service, options: services, all: tr('全部服务') }),
    v.server ? filterSearch({ label: tr('标签过滤'), placeholder: tr('标签'), name: 'tag', attrs: 'data-objs-tag', value: f.tag })
      : filterSelect({ label: tr('标签'), attrs: 'data-objs-tag', value: f.tag, options: f.tagValues, all: tr('全部标签') }),
    filterSearch({ label: tr('搜索对象'), attrs: 'data-objs-q', value: f.q }),
    '<button type="button" class="btn btn-secondary sm" data-objs-filter>' + esc(tr('应用过滤')) + '</button>') +
    '<section class="card objlist-results" data-objs-results><div class="objlist-result objlist-result-head" aria-hidden="true">' +
    ['名称', '类型', '作用域', '版本'].map((label) => '<span>' + esc(tr(label)) + '</span>').join('') + '</div>' +
    body + '<div class="objlist-page">' + pager + '</div></section>';
}

/* ---------- #190 enabled 物理开关（走草稿 Apply 通路——开关不直改声明） ----------
 * spec.enabled 这类开关不让用户进 YAML 手改：工作台出物理开关，点按=生成一份翻转草稿，
 * 走既有草稿栈+diff+人工 Apply 通路生效（AI 无特权同口径——开关也无特权）。 */

/** enabled 开关模型（纯函数）：识别顶层 spec.enabled 布尔行；缺席=不出开关。 */
export function enabledToggleModelOf(content) {
  const lines = String(content || '').split('\n');
  let inSpec = false;
  for (const line of lines) {
    if (/^spec:\s*$/.test(line)) { inSpec = true; continue; }
    if (inSpec && /^\S/.test(line)) break;
    const m = inSpec ? line.match(/^(\s+)enabled:\s*(true|false)\s*(?:#.*)?$/) : null;
    if (m) return { has: true, value: m[2] === 'true', indent: m[1] };
  }
  return { has: false, value: null, indent: '  ' };
}

/** enabled 翻转草稿（纯函数）：只改 spec.enabled 行，其余声明逐字保留——产出进草稿栈走 Apply。 */
export function draftWithEnabledToggled(content) {
  const model = enabledToggleModelOf(content);
  if (!model.has) return '';
  const next = String(content || '').split('\n');
  let inSpec = false;
  for (let i = 0; i < next.length; i++) {
    const line = next[i];
    if (/^spec:\s*$/.test(line)) { inSpec = true; continue; }
    if (inSpec && /^\S/.test(line)) break;
    if (inSpec && /^(\s+)enabled:\s*(true|false)\s*(?:#.*)?$/.test(line)) {
      next[i] = line.replace(/^(\s+)enabled:\s*(?:true|false)/, '$1enabled: ' + (!model.value));
      return next.join('\n');
    }
  }
  return '';
}

/** Detail has one edit entry. Only the field editor offers paste and AI drafting. */
export function objEditScreenHtml(ref, content, edit, session, relatedHtml, briefHtml, extraAction = null, returnTo = 'objlist', viewing = false, editFrom = '') {
  const o = ref || {};
  const agent = o.kind === "Agent";
  const editing = edit.editable && !viewing;
  const editHref = listRoute(objRoute(o.kind, o.scope, o.name) + '/edit', { from: editFrom || returnTo });
  const backLabel = viewing ? '返回清单' : '返回';
  const doc = objectDocumentOf(content, o.presentation || isMarkdownDoc(o.kind, o.name));
  const title = objectTitleOf(doc, o.name);
  const design = ['Workflow', 'ChatMode', 'NodeExecuteOps'].includes(o.kind);
  const scheme = design || isLayeredDocument(doc);
  const structured = editing || scheme;
  const actions = actionBar('object-actions', [
    !agent && { label: backLabel, variant: 'ghost', route: returnTo },
    viewing && edit.editable && { label: '编辑', variant: 'primary', route: editHref, attrs: 'data-of-direct' },
    !viewing && edit.editable && editEntryAction(o, 'AI 起草', false),
    !viewing && edit.editable && { label: '粘贴并应用', attrs: 'data-of-open' },
    o.kind === 'Scheme' && o.scope === 'builtin' && o.name === 'default' &&
      { label: '出厂 Scheme', route: 'designdoc/cored-builtin/configuration%2Fdefault-scheme.md' },
    viewing && (/^[A-Za-z]+Scheme$/.test(o.kind) || o.kind === 'Workflow') &&
      { label: 'Fork', route: listRoute('fork', { ref: [o.kind, o.scope, o.name].join('/') }) },
    o.kind === 'ServiceDesc' && edit.editable &&
      { label: '重命名 metadata.name', route: listRoute('concepts', { system: o.name, rename: '1' }) },
    (viewing ? o.builtin : edit.editable) && extraAction,
  ]);
  const body = (design ? designSection() : '') + (scheme
    ? sourceSection(content, !editing || !/^[A-Za-z]+Scheme$/.test(o.kind)) +
      '<details class="workspace-surface of-panel object-document of-doc" data-object-document open>' +
      '<summary>' + esc(tr(editing ? 'Scheme 编辑' : 'Scheme 字段')) + '</summary>' + fieldsShell(editing) + '</details>'
    : '<section class="workspace-surface object-document' + (structured ? ' of-doc' : '') + '" data-object-document>' +
      (structured ? fieldsShell(editing) : '<div class="workspace-document">' +
        '<div data-object-presentation="' + esc(o.presentation || 'fields') + '">' +
        objectDocumentHtml(doc, o.kind === 'Doc' ? documentRefRenderer(o) : undefined) + '</div></div>') +
      '</section>' + (structured ? sourceSection(content, false) : ''));
  const history = o.rv && o.kind !== 'AttentionReport' && !isGitAddressedRef(o)
    ? '<details data-object-history><summary>' + esc(tr('版本记录')) +
      '</summary><div data-object-history-list></div><div data-object-history-preview></div></details>' : '';
  const tracking = '<details class="workspace-surface of-panel object-document-tracking">' +
    '<summary>' + esc(tr('相关记录')) + '</summary><div class="workspace-document"><div data-meta-header-slot></div>' +
    (briefHtml ? '<div data-panel="obj-brief">' + briefHtml + '</div>' : '') + (relatedHtml || '') + history + '</div></details>';
  const notice = '<div data-obj-crud-msg>' + crudNoticeHtml() + '</div>';
  const restriction = !edit.editable && edit.word
    ? '<p class="small faint">' + esc([edit.word, edit.reason].filter(Boolean).join(' · ')) + '</p>' : '';
  const summary = agent
    ? agentOverviewHtml(o, content, actions, returnTo, restriction + body)
    : workspaceHeading(title, actions, [o.kind, o.scope, title === o.name ? '' : o.name, o.rv ? 'r' + o.rv : ''].filter(Boolean).join(' · ')) +
      restriction + (viewing && o.kind === 'Provider'
        ? '<section class="workspace-surface" data-provider-work aria-live="polite"></section>' +
          '<section class="workspace-surface" data-provider-health aria-live="polite"></section>' : '') +
      (viewing && o.kind === 'ConnectorOps' && o.scope === 'global'
        ? '<section class="workspace-stack" data-connector-health hidden></section>' : '') + body;
  return '<div class="view-inner workspace-page object-read-screen of-screen' + (agent ? ' agent-object-screen' : '') +
    '"><div class="doc-main">' + notice + summary + '<div data-document-refs></div>' + tracking + '</div></div>';
}

function chatMessages(rows) {
  if (!rows?.length) return '<div class="of-welcome"><h2>' + esc(tr('想怎么改这份文档？')) + '</h2><p>' +
    esc(tr('描述要修改的内容。生成的草稿会先展示差异，确认后才会生效。')) + '</p></div>';
  // The first request contains an internal copy of the entire declaration.
  return chatRowsHtml(rows.map((row, i) => {
    if (row.kind === 'assistant' && extractYamlBlock(row.text)) {
      const text = row.text.replace(/`{3}(?:yaml|yml)?\s*\n[\s\S]*?`{3}/g, '').trim();
      return { ...row, text: text || tr('已生成草稿') };
    }
    if (row.kind !== 'user' || i !== 0) return row;
    const marker = row.text.match(/修改意图：|Edit intent:\s*|Change intent:\s*/i)?.[0];
    if (!marker) return row;
    const start = row.text.indexOf(marker);
    const end = row.text.indexOf('\n\n```', start);
    return start < 0 || end < 0 ? row : { ...row, text: row.text.slice(start + marker.length, end) };
  }));
}

function sessionDraftHtml(s) {
  if (!s.drafts.length) return '';
  const chips = s.drafts.map((d, i) =>
    '<button type="button" class="btn btn-secondary sm' + (i === s.active ? ' active' : '') + '" aria-pressed="' + (i === s.active) + '" data-objs-draft="' + i + '">' + esc(tr('草稿 ') + (i + 1)) + '</button>').join(' ');
  return '<span class="draft-count small faint" data-objs-draft-n>' + esc(s.drafts.length + tr(' 条草稿')) +
    '</span>' + chips + (s.changed ? '<div class="mt-2 mh-220 kit-scroll">' + renderDiff(s.lines, 40) + '</div>' : '');
}

function sessionReviewHtml(s) {
  return s.changed ? '<button type="button" class="btn btn-primary" data-objs-apply>' + esc(tr('预览变更')) + '</button>' : '';
}

export function objChatScreenHtml(ref, s, back, editHref) {
  const meta = [ref.kind, ref.scope, ref.name, 'r' + ref.rv].join(' · ');
  return '<div class="view-inner workspace-page of-chat">' +
    workspaceHeading(tr('AI 起草'),
      '<a class="btn btn-ghost sm" href="#/' + esc(back) + '">' + esc(tr('返回文档')) + '</a>' +
      '<a class="btn btn-secondary sm" href="#/' + esc(editHref) + '">' + esc(tr('直接编辑')) + '</a>' +
      '<a class="lk small" data-objs-session hidden>' + esc(tr('打开会话')) + '</a>', meta) +
    '<section class="workspace-surface"><div class="collab-body" data-objs-transcript>' + chatMessages(s.rows) + '</div>' +
    '<div class="obj-drafts">' + sessionDraftHtml(s) + '</div>' +
    '<div class="dc-composer"><textarea class="inp w-100" data-objs-text rows="3" aria-label="' +
    esc(tr('修改意图')) + '" placeholder="' + esc(tr('输入修改要求，例如把超时时间改为 30 秒')) + '"></textarea>' +
    '<div class="dc-acts"><span role="status" class="small faint" data-objs-msg></span>' +
    '<div class="apply-dock">' + sessionReviewHtml(s) + '</div>' +
    '<button type="button" class="btn btn-primary sm" data-objs-send>' + esc(tr('发送')) + '</button>' +
    '<button type="button" class="btn btn-ghost btn-danger sm" data-objs-stop hidden>' + esc(tr('停止')) + '</button></div></div></section></div>';
}

/** 路由入口：#/objlist（别名命中 ctx.route=objlist）= 清单屏；#/obj/:kind/:scope/:name = 单对象编辑。
 * opts.focusQ=搜索即时重绘后把光标还给搜索框（避免逐字输入丢焦点）。 */
export function renderList(el, ctx, opts) {
  // 离开编辑屏=停会话轮询（避免后台定时器在清单屏空运行）。
  objSessionState.forEach((s) => { if (s.timer) { clearInterval(s.timer); s.timer = null; } });
  const shared = sharedScopeOf();
  if (shared !== undefined && !(ctx && ctx.params && ctx.params.scope)) listUiState.scope = shared;
  const listState = objlistFilters(ctx && ctx.params, listUiState);
  const qState = listStateOf();
  listState.editableOnly = qState.view !== 'browse';
  listState.format = listState.editableOnly ? '' : (qState.format || '');
  for (const key of ['kind', 'scope', 'tag', 'q', 'service']) {
    if (qState[key] !== undefined) listState[key] = qState[key];
  }
  if (qState.scope === '*') listState.scope = '';
  const objs = ctx && ctx.store ? ctx.store.objects() : [];
  // #156 默认 scope=scheme/快照投影自识别的 core 域；只播种一次，用户切到 all 后不再覆写。
  if (listUiState.scope === undefined) listUiState.scope = objlistScopeFacets(objs, ctx).defaultScope;
  if (qState.scope === undefined && !(ctx && ctx.params && ctx.params.scope)) listState.scope = String(listUiState.scope || '');
  listState.categories = listState.editableOnly ? ['design'] : ['design', 'runtime'];
  const tagIndex = buildListIndex(ctx);
  listState.kindValues = Array.from(new Set(objs.map((o) => String(o.kind || '')))).filter(Boolean).sort();
  listState.scopeValues = Array.from(new Set(objs.map((o) => String(o.scope || 'global')))).filter(Boolean).sort();
  listState.tagValues = Array.from(new Set([].concat.apply([], Array.from(tagIndex.values()).map((v) => v.tags)))).sort();
  const rowCtx = schemeProjection ? Object.assign({}, ctx, { schemeProjection }) : ctx;
  const view = typeof ctx.api?.request === 'function' ? objectCatalogView(el, rowCtx, listState, qState, objs.length) : objlistRows(objs, listState, rowCtx, tagIndex);
  el.innerHTML = '<div class="view-inner workspace-page">' + workspaceHeading(tr('对象工作台'),
    '<button type="button" class="btn btn-primary sm" data-obj-create title="' +
    esc(tr('新建对象：描述需求 → AI 起草 → 确认 Apply（默认对话入口）')) + '">' + esc(tr('+ 新建')) + '</button>' +
    '<button type="button" class="btn btn-secondary sm" data-obj-create-form title="' +
    esc(tr('表单手填新建（默认请用对话新建）')) + '">' + esc(tr('表单新建')) + '</button>') +
    objlistScreenHtml(view, listState) + '</div>';
  bindList(el, rowCtx, listState, tagIndex, view.server);
  if (!(opts && opts.focusQ)) {
    hydrateKindRegs(el, ctx);
    hydrateSchemeCategories(el, ctx);
  } else {
    const q = el.querySelector('[data-objs-q]');
    if (q) {
      q.focus();
      const c = Math.max(0, Number(opts.caret) || 0);
      try { q.setSelectionRange(c, c); } catch { /* 非文本输入元件忽略 */ }
    }
  }
  const createBtn = el.querySelector('[data-obj-create]');
  if (createBtn) createBtn.addEventListener('click', () => void openObjectCreateChat(el, ctx));
  const formBtn = el.querySelector('[data-obj-create-form]');
  if (formBtn) formBtn.addEventListener('click', () => void openObjectCreate(el, ctx));
}

// scope=undefined=首渲染按 scheme/快照投影播种（core 自识别，零硬编码）；''=该维度 all。
const listUiState = { kind: '', scope: undefined, tag: '', q: '', service: '', page: 1 };
let objlistQTimer = null; // 搜索即时重绘防抖（逐字输入不甩焦点）

const catalogByView = new WeakMap();
function catalogFilters(f, cursor) {
  return { kind: f.kind, scope: f.scope, tag: f.tag, q: f.q, service: f.service,
    category: (f.categories || ['design']).join(',') || 'none',
    view: f.editableOnly ? '' : 'browse', format: f.format, cursor };
}

function objectCatalogView(el, ctx, state, url, cachedCount) {
  const signal = ctx.signal;
  const filters = catalogFilters(state, url.cursor);
  const path = listQuery('v1/object-refs', { ...filters, view: filters.view || 'editable' }, PICKER_PAGE);
  const stamp = globalThis.location?.hash;
  let entry = catalogByView.get(el);
  if (entry?.path !== path || entry?.signal !== signal) {
    entry = { path, signal };
    catalogByView.set(el, entry);
    void ctx.api.request(path, { signal }).then((response) => {
      if (signal?.aborted || catalogByView.get(el) !== entry || !el.isConnected || globalThis.location?.hash !== stamp) return;
      entry.data = response?.ok ? response.data : null;
      entry.error = !response?.ok;
      const field = el.querySelector('[data-objs-q]');
      const focus = field && field === globalThis.document?.activeElement;
      renderList(el, ctx, focus ? { focusQ: true, caret: field.selectionStart } : undefined);
    });
  }
  const d = entry.data || {};
  const facets = (values, selected) => Object.entries({ ...(selected ? { [selected]: 0 } : {}), ...values })
    .map(([value, count]) => ({ value, count })).sort((a, b) => b.count - a.count || a.value.localeCompare(b.value));
  const route = ctx.route === 'objlist' ? 'objlist' : (ctx.params?.kind ? 'obj/' + encodeURIComponent(ctx.params.kind) : 'obj');
  const routeFilters = { ...filters, scope: filters.scope || '*' };
  if (Array.isArray(d.scopes)) state.scopeValues = d.scopes;
  return {
    server: true,
    returnTo: listRoute(route, routeFilters),
    pager: listPagerHtml(route, routeFilters, d),
    registered: d.registered ?? cachedCount,
    total: d.count,
    message: entry.error ? tr('对象清单暂不可读') : !entry.data ? tr('正在读取对象…') : '',
    retry: entry.error,
    scopes: d.scopes || [],
    kinds: facets(d.kindCounts, state.kind),
    services: facets(d.serviceCounts, state.service),
    rows: (d.items || []).map((item, index) => {
      const ref = { ...item, rv: Number(item.resourceVersion) || 0 };
      return { ref, no: index + 1, key: pickerKey(ref), tags: item.tags || [],
        editable: state.editableOnly ? editabilityOf(ref, '', findKindReg(ctx, ref.kind)) : null };
    }),
  };
}

/** #75 scheme 分类投影现读（GET /v1/scheme，tags.js 同款 30s 缓存；两路失败=空投影，
 * 不编造名单）。首次取到后原位重绘一次（保真：只请求一次）。 */
let schemeProjection = null;
let schemeProjectionOnce = null;
function hydrateSchemeCategories(el, ctx) {
  if (schemeProjectionOnce || !ctx || !ctx.api || typeof ctx.api.request !== 'function') return;
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  schemeProjectionOnce = loadSchemeProjection(ctx.api).then((data) => {
    if (data) schemeProjection = data;
    if (el.isConnected && (typeof location === 'undefined' || location.hash === stamp)) renderList(el, ctx);
  }).catch(() => {});
}

/** 清单 tag/正文索引（docCache 命中才出标签；未载正文=诚实空标签，不编造）。 */
function buildListIndex(ctx) {
  const m = new Map();
  if (!ctx || !ctx.store || typeof ctx.store.objects !== 'function') return m;
  ctx.store.objects().forEach((o) => {
    const c = ctx.store.cachedDoc ? ctx.store.cachedDoc(o.kind, o.scope, o.name, o.rv) : null;
    const content = c ? c.content : '';
    let kindReg = findKindReg(ctx, o.kind);
    m.set(pickerKey(o), { tags: content ? tagsOfDoc(content) : [], service: objlistServiceOf(o, content),
      content, editable: editabilityOf(o, content, kindReg) });
  });
  return m;
}

function bindList(el, ctx, f, tagIndex, server) {
  const panel = el.querySelector('[data-objs-bar]') ? el : null;
  if (!panel) return;
  const refreshFilters = (opts) => {
    if (server && typeof history !== 'undefined') {
      const filters = catalogFilters({ ...f, ...listUiState });
      if (!filters.scope) filters.scope = '*';
      const next = listRoute(ctx.route === 'objlist' ? 'objlist' : 'obj', filters);
      if (!opts?.focusQ && typeof ctx.go === 'function') {
        ctx.go(next);
        return;
      }
      history.replaceState(history.state, '', '#/' + next);
    }
    renderList(el, ctx, opts);
  };
  const read = (opts) => {
    const g = (s) => { const n = el.querySelector('[data-objs-' + s + ']'); return n ? String(n.value || '') : ''; };
    listUiState.kind = g('kind');
    listUiState.service = g('service');
    listUiState.scope = g('scope'); listUiState.tag = g('tag'); listUiState.q = g('q');
    setSharedScope(listUiState.scope); // #161：与系统树 tab 行作用域同源联动
    listUiState.page = 1;
    refreshFilters(opts);
  };
  const apply = el.querySelector('[data-objs-filter]');
  if (apply) apply.addEventListener('click', () => { clearTimeout(objlistQTimer); read(); });
  // #156 一层 scope 下拉 + 标签下拉：切换即左右联动刷新（不等「应用过滤」）。
  ['scope', 'tag', 'kind', 'service'].forEach((dim) => {
    const n = el.querySelector('[data-objs-' + dim + ']');
    if (n) n.addEventListener('change', () => { clearTimeout(objlistQTimer); read(); });
  });
  // #156 右侧搜索：即时过滤（与 filterRunsOf 同族纯函数），防抖后重绘并归还光标。
  const q = el.querySelector('[data-objs-q]');
  if (q) q.addEventListener('input', () => {
    const caret = q.selectionStart;
    clearTimeout(objlistQTimer);
    objlistQTimer = setTimeout(() => { if (q.isConnected) read({ focusQ: true, caret }); }, 140);
  });
  el.querySelectorAll('[data-objs-page]').forEach((b) => b.addEventListener('click', () => {
    clearTimeout(objlistQTimer);
    const view = objlistRows(ctx.store.objects(), f, ctx, tagIndex);
    listUiState.page = Math.max(1, b.dataset.objsPage === 'next' ? f.page + 1 : f.page - 1);
    if (listUiState.page > view.pages) listUiState.page = view.pages;
    renderList(el, ctx);
  }));
  el.querySelector('[data-objs-retry]')?.addEventListener('click', () => {
    catalogByView.delete(el);
    if (listStateOf().cursor) refreshFilters();
    else renderList(el, ctx);
  });
}

/** 单对象 session 编辑屏（左成品 / 右会话草稿 / Apply 吸底）。 */
const objSessionState = new Map(); // objKey → {sessionId, rows, drafts, active, timer, cur}

/** #187 ref 点击=弹对象摘要卡（纯函数）：左栏 ref 点开先看「这是啥」摘要，不直接跳走。
 * 卡内=kind/scope/name/rv 徽标 + 成品头部人话摘要行；「打开完整对象」才是跳转动作。 */
export function refSummaryCardHtml(ref, content) {
  const o = ref || {};
  const head = String(content || '').split(/\n/).filter((l) => l.trim()).slice(0, 12)
    .map((l) => '<div class="mono small">' + esc(l) + '</div>').join('');
  return '<div data-obj-summary-card>' +
    '<div class="d-flex gap-2 align-items-center flex-wrap mb-2">' +
    '<b>' + esc(o.name || '') + '</b> ' + kindBadge(o.kind) + ' ' + chip(o.scope || 'global', 'mute') + ' ' +
    chip('r' + String(o.rv || 0), 'mute') + '</div>' +
    (head ? '<div class="ob-empty mh-220 kit-scroll">' + head + '</div>'
      : '<div class="small faint">' + esc(tr('成品尚未装载——打开完整对象后查看。')) + '</div>') +
    '</div>';
}

/** #187 摘要卡弹窗绑定：左栏 ref 链接（data-go=obj/…）点开先弹摘要，卡内动作按钮才跳转。 */
function bindRefSummaryModal(el, ctx) {
  const left = el.querySelector('.doc-main');
  if (!left) return;
  left.addEventListener('click', (ev) => {
    const a = ev.target.closest('[data-go^="obj/"]');
    if (!a || !el.contains(a)) return;
    ev.preventDefault();
    ev.stopPropagation();
    const route = String(a.dataset.go || '');
    const parts = route.replace(/^obj\//, '').split('/');
    const ref = { kind: parts[0], scope: parts[1] || 'global', name: parts.slice(2).join('/') };
    const cached = ctx.store.cachedDoc ? ctx.store.cachedDoc(ref.kind, ref.scope, ref.name, null) : null;
    const node = document.createElement('div');
    node.innerHTML = refSummaryCardHtml(ref, cached ? cached.content : '') +
      '<div  class="kx-display-flex kx-justify-content-flex-end kx-gap-8px kx-margin-top-12px">' +
      '<button type="button" class="btn btn-primary sm" data-obj-summary-go="' + esc(route) + '">' + esc(tr('打开完整对象')) + '</button></div>';
    node.querySelector('[data-obj-summary-go]').addEventListener('click', () => {
      const h = node.querySelector('[data-obj-summary-go]').dataset.objSummaryGo;
      const mask = document.querySelector('[data-cc-modal]');
      if (mask) mask.remove();
      if (typeof location !== 'undefined') location.hash = '#/' + h;
    });
    htmlModal({ title: tr('对象摘要'), node, holder: document.createElement('div') }).then(() => { node.hidden = true; });
  });
}

async function readEditorObject(el, ctx, ref) {
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const current = () => el.isConnected && !ctx.signal?.aborted && (typeof location === 'undefined' || location.hash === stamp);
  const read = await ctx.api.object(ref.kind, ref.scope, ref.name, { editor: true, signal: ctx.signal });
  if (!current()) return;
  const draftListed = ctx.store.drafts?.().some((row) => row?.kind === ref.kind &&
    (row.scope || 'global') === ref.scope && row.name === ref.name);
  const showDraft = ref.kind === 'ChatMode' || (read.status === 404 && draftListed) || (ctx.objectEditing && read.ok && draftListed);
  const draftRead = showDraft && ctx.api.draft ? await ctx.api.draft(ref.kind, ref.name, ref.scope, { editor: true, signal: ctx.signal }) : null;
  if (!current()) return;
  const draft = draftRead?.ok ? draftRead.data : null;
  if (!read.ok && !draft) {
    if (ref.kind === 'Workflow' && read.status === 404) {
      await renderArchivedWorkflow(el, ctx, ref);
      return;
    }
    const workload = read.status === 404 && workloadRef([ref.kind, ref.scope, ref.name].join('/'));
    if (workload) {
      await renderWorkloadHistory(el, ctx, workload);
      return;
    }
    el.innerHTML = emptyBox(tr('对象读取失败'), String(read.error || read.status));
    return;
  }
  return { read, draftRead, draft, current };
}

function prepareEditorSession(ctx, ref, { read, draft }) {
  const doc = read.data || {};
  const content = read.ok ? String(doc.content ?? (typeof read.data === 'string' ? read.data : JSON.stringify(doc, null, 2))) : '';
  const display = read.ok ? content : String(draft.content || '');
  const registration = findKindReg(ctx, ref.kind);
  ref = { ...ref, builtin: doc.builtin, presentation: doc.presentation || registration?.presentation,
    rv: Number(read.ok ? doc.resourceVersion ?? ref.rv ?? 0 : 0) };
  if (read.ok && ctx.store.cacheDoc) ctx.store.cacheDoc(ref.kind, ref.scope, ref.name, ref.rv, content);
  const edit = doc.editable === false || draft?.editable === false || doc.source === 'design-repo'
    ? { editable: false, word: tr('只读') }
    : editabilityOf(ref, display, registration);
  const key = objSessionStateKey(ref);
  const st = objSessionState.get(key) || { sessionId: '', rows: [], drafts: [], active: 0, timer: null, cur: content };
  if (!st.sessionId || !st.rows.length) {
    st.cur = content;
    st.baseRV = ref.rv;
  }
  st.saved = typeof draft?.content === 'string' ? draft.content : '';
  st.savedRV = Number(draft?.baseResourceVersion ?? ref.rv);
  st.draftable = doc.draftable !== false;
  objSessionState.set(key, st);
  const document = objectDocumentOf(display, ref.presentation || isMarkdownDoc(ref.kind, ref.name));
  st.format = document.tree ? '' : splitFrontmatter(display).fm ? 'frontmatter' : 'markdown';
  const session = objSessionModelOf(st.rows, st.cur, st.active, st.saved, st.format);
  return { doc, ref, st, session, edit, content, display };
}

function schemeEditorCards() {
  /* #304：Scheme 对象侧栏挂「可调字段元信息 + 设计覆盖盘点」——独立页 #/scheme-tunable
   * 退役后，白名单键「当前值/生效（热/装配期）/说明」元信息与 #277 覆盖盘点在编辑器就地呈现。 */
  return '<section class="card mt-3"  data-scheme-tunable-card><div data-scheme-tunable-meta>' +
    schemeTunableMetaHtml(null) + '</div></section>' +
    '<section class="card mt-3"  data-scheme-coverage-card><div class="card-h"><span class="h-title">' +
    esc(tr('设计覆盖盘点（每 kind：设计文档 + template + 示例）')) + '</span></div>' +
    '<div class="card-b"><div data-scheme-coverage><div class="small faint">' + esc(tr('覆盖盘点现读中…')) + '</div></div></div></section>';
}

function editorExtras(el, ctx, { ref, display, content }, draftRead) {
  switch (ref.kind) {
    case 'ChatMode':
      return {
        drafts: '', cards: '',
        mount() {
          el.querySelector('[data-object-document]')?.insertAdjacentHTML('beforebegin', draftEvidence(ref, draftRead, content) +
            '<section class="workspace-surface scheme-design-section" data-mode-sources></section>');
          void showModeSources(el, ctx, ref, loadYaml(display)?.spec || {});
        },
      };
    case 'Scheme':
      return {
        drafts: relatedDraftsPanel(ref, ctx), cards: schemeEditorCards(),
        hydrate() {
          void hydrateTunableMeta(el, ctx); // #304：白名单键元信息注水（GET /v1/scheme/tunable）
          void bindSchemeCoverage(ctx, el); // #277 覆盖盘点回填（独立页迁入侧栏）
        },
      };
    case 'Agent':
      return { drafts: relatedDraftsPanel(ref, ctx), cards: '',
        hydrate: () => bindAgentOverview(el, ctx, ref, content) };
    default:
      return { drafts: relatedDraftsPanel(ref, ctx), cards: '' };
  }
}

function bindObjectFields(el, ctx, { ref, st, display, edit, content }, viewing, review, current) {
  const fields = el.querySelector('[data-of-editor]');
  const working = !viewing && edit.editable && st.saved ? st.saved : display;
  const writable = edit.editable && !viewing;
  const draft = !!st.saved && st.saved !== content;
  const getContent = !fields ? () => working : writable && !st.format && /^[A-Za-z]+Scheme$/.test(ref.kind)
    ? mountSchemeEditor(fields,working,review,draft)
    : mountFields(fields,working,st.format,writable,review,draft);
  if (fields && edit.editable && !viewing) {
    const dirty = () => fields.isConnected && !!fields.querySelector('[data-modified]');
    const frame = fields.closest('.of-screen');
    frame.addEventListener('click', async event => {
      const target = event.target.closest('a[href^="#/"], [data-obj-chat-edit]');
      if (!target || !dirty() || event.ctrlKey || event.metaKey || event.shiftKey) return;
      event.preventDefault();
      event.stopPropagation();
      if (await confirmModal({ title: tr('放弃修改'), body: esc(tr('未提交的修改仅保留在本页。离开并放弃修改？')),
        confirmText: tr('放弃修改'), danger: true }) && current()) {
        fields.querySelector('[data-of-reset]')?.click();
        target.click();
      }
    }, true);
    fields.ownerDocument.defaultView?.addEventListener('beforeunload', event => {
      if (dirty()) { event.preventDefault(); event.returnValue = true; }
    }, { signal: ctx.signal });
  }
  if (edit.editable && !viewing) el.querySelector('[data-of-open]')?.addEventListener('click', () => review(getContent, true));
}

function bindObjectDetails(el, ctx, { ref, doc, display, content }, viewing, current) {
  if (viewing && ref.kind === 'Provider') {
    void mountProviderWork(el, ctx, ref);
    void mountProviderHealth(el, ctx, ref);
  }
  if (viewing && ref.kind === 'ConnectorOps') void mountConnectorHealth(el, ctx, ref);
  bindDesignPreview(el, '[data-object-document] .md-code-block');
  bindDocPaneToc(el.querySelector('[data-object-document]'));
  if (viewing && ref.presentation === 'report') {
    void mountObjectReport(el.querySelector('[data-object-presentation="report"]'), ctx, ref);
  }
  bindObjectHistory(el, ctx, ref);
  const designHost = el.querySelector('.of-design');
  if (designHost) void showDesign(designHost, ctx.api, ref, current);
  const original = el.querySelector('.of-original');
  if (original) bindSource(original, display);
  const delBtn = el.querySelector('[data-obj-delete]');
  if (delBtn) delBtn.addEventListener('click', () => deleteCurrentObject(el, ctx, ref));
  wireChatEditEntry(el); // 「编辑」=chat 对话编辑（单源接线——objects/tags/任意屏同链）
  if (viewing) bindObjectReferences(el.querySelector('[data-document-refs]'), ctx, content, doc);
  paintMetaHeader(el.querySelector('[data-meta-header-slot]'), ctx, ref, content, { tagRelevanceDefault: doc.tagRelevanceDefault });
  hydrateKindRegs(el, ctx);
  hydrateTrace(el, ctx, ref);
  void hydrateDocChain(el, ctx, ref); // R-TYPE-4 上游链（P1 警告态读面——旁路面）
  bindRefSummaryModal(el, ctx);
  const hydrateSummary = () => hydrateBrief(el, ref, content);
  const folded = el.querySelector('.object-document-tracking [data-panel="obj-brief"]')?.closest('.object-document-tracking');
  if (folded) folded.addEventListener('toggle', hydrateSummary, { once: true });
  else hydrateSummary();
}

function renderObjectEditor(el, ctx, model, { read, draftRead, current }) {
  const { ref, doc, display, content, edit, session, st } = model;
  const from = listStateOf().from || '';
  const validFrom = /^(?:(?:obj|objlist)(?:\/[^/?#]+)?|doc(?:\/[^/?#]+){1,3}|chat-design|agent-design|workflow-design(?:\/[^/?#]+\/[^/?#]+)?|work-traces|system\/(?:models|agents|memory|scheme))(?:\?|$)/.test(from);
  const back = validFrom ? from : 'objlist';
  const viewing = !ctx.objectEditing;
  const detailRoute = objRoute(ref.kind, ref.scope, ref.name);
  const legacyRoute = ctx.legacyObjectRoute ? docRoute(ref.kind, ref.scope, ref.name) : '';
  const editBack = back.startsWith('doc/') ? back : listRoute(detailRoute, { from: back });
  const chat = !!ctx.objectChat && edit.editable;
  const review = (getContent, paste = false, base = st.saved ? st.savedRV : ref.rv) =>
    reviewObjectChange(el, ctx, ref, st, content, getContent, base, paste);
  if (chat) {
    el.innerHTML = objChatScreenHtml(ref, session, editBack, listRoute(detailRoute + '/edit', { from: back }));
    bindEditorSession(el, ctx, ref, st);
    return;
  }
  const extras = editorExtras(el, ctx, model, draftRead);
  const brief = ['report', 'connection'].includes(ref.presentation) ? '' : briefPanelHtml(ref, display);
  const related = managedObjectStatusHtml(doc.runtime) + extras.drafts +
    '<div data-obj-trace></div><div data-obj-chain></div>' + extras.cards;
  el.innerHTML = viewing
    ? objEditScreenHtml(ref, display, edit, session, related, brief, ref.builtin ? objDeleteAction(ref, ctx) : '', back, true, legacyRoute)
    : objEditScreenHtml(ref, display, edit, session, related, brief,
      read.ok && edit.editable ? objDeleteAction(ref, ctx) : '', editBack);
  bindObjectFields(el, ctx, model, viewing, review, current);
  extras.mount?.();
  bindObjectDetails(el, ctx, model, viewing, current);
  void extras.hydrate?.();
}

export async function renderEditor(el, ctx, ref) {
  // 原始日志和归档报告有独立的只读页面，不载入编辑会话。
  if (isRawSessionLogObject(ref)) return renderSessionLogScreen(el, ctx, ref);
  if (isReportArchiveObject(ref)) return renderReportArchiveScreen(el, ctx, ref);
  const data = await readEditorObject(el, ctx, ref);
  if (!data?.current()) return;
  renderObjectEditor(el, ctx, prepareEditorSession(ctx, ref, data), data);
}

/** #304：Scheme 编辑器侧栏「可调字段元信息」注水（GET /v1/scheme/tunable——独立页退役后
 * 同一面数据复用为元信息提示）。失败=诚实错误形态原位呈现。 */
async function hydrateTunableMeta(el, ctx) {
  const slot = el.querySelector('[data-scheme-tunable-meta]');
  if (!slot || !ctx || !ctx.api || typeof ctx.api.request !== 'function') return;
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const r = await ctx.api.request('v1/scheme/tunable');
  if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
  slot.innerHTML = r && r.ok
    ? schemeTunableMetaHtml(r.data || {})
    : schemeTunableMetaHtml(null, { error: String((r && r.status) || 0) + (r && r.error ? ' · ' + String(r.error) : '') });
}

function objSessionStateKey(ref) { return String(ref.kind) + '|' + String(ref.scope || 'global') + '|' + String(ref.name); }

export function managedObjectStatusHtml(runtime) {
  const label = {
    active: '运行对象已加载',
    pending: '运行对象待加载',
    invalid: '运行对象声明无效',
    unavailable: '运行对象暂不可用',
  }[runtime?.state];
  if (!label) return '';
  const rev = runtime.resourceVersion ? ' · r' + runtime.resourceVersion : '';
  return '<div class="doc-meta-row" role="status">' +
    chip(tr(label) + rev, runtime.state === 'active' ? 'ok' : 'warn') + '</div>';
}

function paintEditorPanel(el, ctx, ref, st) {
  const session = objSessionModelOf(st.rows, st.cur, st.active, st.saved, st.format);
  const box = el.querySelector('[data-objs-transcript]');
  if (box) {
    const atEnd = box.scrollHeight - box.scrollTop - box.clientHeight < 60;
    box.innerHTML = chatMessages(st.rows);
    if (atEnd) box.scrollTop = box.scrollHeight;
  }
  const draftsBox = el.querySelector('.obj-drafts');
  if (draftsBox) {
    draftsBox.innerHTML = sessionDraftHtml(session);
    draftsBox.querySelectorAll('[data-objs-draft]').forEach((b) => b.addEventListener('click', () => {
      st.active = Number(b.dataset.objsDraft) || 0;
      paintEditorPanel(el, ctx, ref, st);
    }));
  }
  const dock = el.querySelector('.apply-dock');
  if (dock) {
    dock.innerHTML = sessionReviewHtml(session);
    const apply = dock.querySelector('[data-objs-apply]');
    if (apply) apply.addEventListener('click', () => void applySessionDraft(el, ctx, ref, st));
  }
}

function bindEditorSession(el, ctx, ref, st) {
  const f = chatFaces('create', 'send', 'transcript', 'state');
  let sending = false;
  const current = () => el.isConnected && !ctx.signal?.aborted;
  const sessionLink = el.querySelector('[data-objs-session]');
  const showSession = () => {
    if (!sessionLink || !st.sessionId) return;
    sessionLink.href = '#/session/' + encodeURIComponent(st.sessionId);
    sessionLink.hidden = false;
  };
  showSession();
  const msg = (t) => { if (!current()) return; const n = el.querySelector('[data-objs-msg]'); if (n) n.textContent = String(t || ''); };
  if (!f || typeof f.send !== 'function') {
    msg(tr('会话不可用，请使用直接编辑'));
  }
  const refresh = async () => {
    if (!current() || !st.sessionId || !f || typeof f.transcript !== 'function') return;
    const r = await f.transcript(st.sessionId, 40);
    if (!current() || !r || r.status !== 200 || !Array.isArray(r.data && r.data.events)) return;
    const previous = sessionDraftsOf(st.rows, st.format).length;
    const rows = transcriptRows(r.data.events);
    const changed = JSON.stringify(rows) !== JSON.stringify(st.rows);
    st.rows = rows;
    const count = sessionDraftsOf(st.rows, st.format).length;
    if (count > previous) st.active = count + (st.saved ? 1 : 0) - 1;
    const s2 = await f.state(st.sessionId);
    if (!current()) return;
    const running = s2 && s2.status === 200 && s2.data && s2.data.running === true;
    const send = el.querySelector('[data-objs-send]');
    const stop = el.querySelector('[data-objs-stop]');
    if (send) send.disabled = sending || !!running;
    if (stop) stop.hidden = !running || typeof f.stop !== 'function';
    if (changed) paintEditorPanel(el, ctx, ref, st);
  };
  const send = async () => {
    const ta = el.querySelector('[data-objs-text]');
    const intent = String((ta && ta.value) || '').trim();
    if (!intent) { msg(tr('请先写修改意图')); return; }
    if (!f || typeof f.send !== 'function') { msg(tr('会话通路未注入——无法发送。')); return; }
    if (sending || sendBtn?.disabled) return;
    sending = true;
    if (sendBtn) sendBtn.disabled = true;
    let accepted = false;
    try {
      if (!st.sessionId) {
        const r = await f.create();
        if (!r || r.status !== 200 || !r.data || !r.data.sessionId) throw new Error(tr('新会话失败'));
        if (!current()) return;
        st.sessionId = String(r.data.sessionId);
        showSession();
      }
      const first = !st.rows.length;
      const currentDoc = st.saved || st.cur;
      const editPrompt = st.format ? buildDocEditPrompt : buildEditPrompt;
      const text = first ? editPrompt(ref, currentDoc, intent) : intent;
      const r = typeof f.suggestDocument === 'function'
        ? await f.suggestDocument(st.sessionId, text)
        : await f.send(st.sessionId, text, 'queue');
      if (!r || r.status !== 200) { msg(tr('发送失败：') + String((r && r.data && r.data.error) || (r && r.status) || tr('网络'))); return; }
      if (ta) ta.value = '';
      accepted = true;
      msg('');
    } catch (e) { msg(String((e && e.message) || e)); }
    finally {
      sending = false;
      if (accepted) void refresh().catch(() => {});
      else if (sendBtn) sendBtn.disabled = false;
    }
  };
  const sendBtn = el.querySelector('[data-objs-send]');
  if (sendBtn) sendBtn.addEventListener('click', send);
  const ta = el.querySelector('[data-objs-text]');
  if (ta) ta.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' && !ev.shiftKey && !ev.isComposing) { ev.preventDefault(); send(); }
  });
  const stopBtn = el.querySelector('[data-objs-stop]');
  if (stopBtn && f && typeof f.stop === 'function') stopBtn.addEventListener('click', () => { if (st.sessionId) f.stop(st.sessionId); });
  el.querySelectorAll('[data-objs-draft]').forEach((b) => b.addEventListener('click', () => {
    st.active = Number(b.dataset.objsDraft) || 0;
    paintEditorPanel(el, ctx, ref, st);
  }));
  const applyBtn = el.querySelector('[data-objs-apply]');
  if (applyBtn) applyBtn.addEventListener('click', () => void applySessionDraft(el, ctx, ref, st));
  if (st.timer) clearInterval(st.timer);
  ctx.signal?.addEventListener('abort', () => clearInterval(st.timer), { once: true });
  st.timer = setInterval(() => {
    if (!current()) { clearInterval(st.timer); return; }
    refresh().catch(() => {});
  }, 1800);
  refresh().catch(() => {});
}

/** Apply 唯一入口=人点；face rv 现读+乐观锁，409 显式不静默重基。 */
function applySessionDraft(el, ctx, ref, st) {
  const session = objSessionModelOf(st.rows, st.cur, st.active, st.saved, st.format);
  if (!session.changed) return;
  const base = st.saved && session.active === 0 ? st.savedRV : st.baseRV;
  return reviewObjectChange(el, ctx, ref, st, st.cur, () => session.next, base, false);
}

function reviewObjectChange(el, ctx, ref, st, original, content, rv, paste) {
  return openDeclarationDialog({
    ref, original, content, paste, format: st.format, signal: ctx.signal,
    ack: applyAckBodyHtml(ref.kind, true),
    reload: async () => {
      const read = await ctx.api.object(ref.kind, ref.scope, ref.name, { editor: true, signal: ctx.signal });
      const doc = read.data;
      if (!read.ok || !doc || doc.editable === false || doc.source === 'design-repo' ||
          doc.resourceVersion == null || typeof doc.content !== 'string' ||
          (doc.draftable !== false) !== st.draftable) {
        throw Error(tr('无法读取最新版本，请保留修改并重新打开对象'));
      }
      rv = Number(doc.resourceVersion);
      ref = { ...ref, rv };
      return { content: doc.content, ref };
    },
    save: (next, ack) => saveObjectChange(ctx, ref, st.draftable, next, rv, ack),
    saved: async (result) => {
      if (st.timer) clearInterval(st.timer);
      objSessionState.delete(objSessionStateKey(ref));
      invalidateBrief(ref.kind, ref.scope || 'global', ref.name);
      await renderEditor(el, ctx, ref);
      if (!ctx.signal?.aborted) {
        const note = result.data?.schemeUpdated ? ' · ' + tr('scheme 已热刷新（Replace 内存态）') : '';
        toast(tr('已保存版本 ') + (result.data?.rv ?? '') + note, 'accent');
        void refreshSnapshot(ctx);
      }
    },
  });
}

export async function saveObjectChange(ctx, ref, draftable, next, rv, ack) {
  if (ctx.signal?.aborted || Number(rv) !== Number(ref.rv)) throw Object.assign(Error(tr('版本不一致，请基于当前版本修改')), { status: 409 });
  const designAck = isDesignFirstKind(ref.kind) && ack;
  if (isDesignFirstKind(ref.kind) && !designAck) throw Error(tr('请先确认设计文档'));
  const fieldManager = 'console:obj-session';
  const reasonRef = 'obj-session:' + ref.name;
  const r = draftable
    ? await applyWithDraftSupersede(ctx, ref, next, {
      rv, fieldManager, reasonRef, designAck,
      summary: tr('对象工作台改草稿：') + ref.kind + '/' + (ref.scope || 'global') + '/' + ref.name,
    })
    : await ctx.api.apply({
      kind: ref.kind, scope: ref.scope, name: ref.name, content: next,
      resourceVersion: rv, fieldManager, reasonRef, designAck,
    });
  if (!r.ok) {
    if (r.status === 409 && r.data && r.data.reason === 'design-first') {
      const dd = r.data.designDoc || designDocDefaultFor(ref.kind);
      throw Error(tr('请先确认设计文档') + ' #/' + designDocRouteOf(dd.repo, dd.path));
    }
    if (r.status === 409) throw Object.assign(Error(tr('版本不一致，请基于当前版本修改')), { status: 409 });
    throw Error(tr('Apply 失败：') + String(r.error || r.status));
  }
  return r;
}

export function renderChatEdit(el, ctx) {
  const { kind, scope = 'global', name } = listStateOf();
  if (!kind || !name) {
    el.innerHTML = emptyBox(tr('请选择要编辑的对象'), '', chipGo(tr('对象工作台'), 'objlist', 'primary', false));
    return;
  }
  return render(el, { ...ctx, params: { kind, scope, name }, objectEditing: true, objectChat: true });
}

/** 路由入口（兼容旧 #/obj）：#/objlist=清单；#/obj/:kind/:scope/:name=单对象编辑。 */
export function render(el, ctx) {
  const p = (ctx && ctx.params) || {};
  if (ctx && ctx.route === 'objlist') return renderList(el, ctx);
  if (!p.kind || !p.name) return renderList(el, ctx); // 旧 #/obj /#/obj/:kind → 清单（不丢旧链接）
  const objs = ctx && ctx.store ? ctx.store.objects() : [];
  const ref = objs.find((o) => o.kind === p.kind && o.name === p.name && (!p.scope || (o.scope || 'global') === p.scope)) ||
    (p.scope ? { kind: p.kind, scope: p.scope, name: p.name } : null);
  if (!ref) {
    el.innerHTML = '<div class="view-inner">' + screenHead(tr('对象工作台'), tr('按类型、作用域、标签定位对象，点一行进入编辑')) +
      emptyBox(p.kind + '/' + p.name + tr(' 不在册'), tr('链接指向的对象不在当前快照——回清单重新定位。'),
        chipGo(tr('回对象清单'), 'objlist', 'primary', false)) + '</div>';
    return;
  }
  return renderEditor(el, ctx, ref);
}

export function renderEdit(el, ctx) {
  return render(el, { ...ctx, objectEditing: true });
}

/** 添加 Provider 表单（2026-11-27 用户指令；R-UX-10 二次收紧：表单=手填降级通路——点击弹窗，不占页面）——
 * 组装 Provider 对象 YAML（auth.secret 引用式零明文）apply 创建；默认 provider 名可自定。 */
async function hydrateProviderCreate(el, ctx) {
  const slot = el.querySelector('[data-provider-create]');
  const btn = el.querySelector('[data-add-provider]');
  if (!slot || !btn) return;
  btn.addEventListener('click', () => {
    const form = document.createElement('div');
    form.innerHTML = '<div  class="kx-display-grid kx-grid-template-columns-repeat-auto-fit-minmax-200px-1fr kx-gap-10px">' +
      '<div><div class="small faint">' + esc(tr('Provider 类型 (spec.kind)')) + '</div>' +
      '<select class="inp w-100" data-prov-new="kind">' +
      '<option value="openai">openai（大模型账号包）</option>' +
      '<option value="network">network（网络出口：代理/DNS/镜像源）</option></select></div>' +
      prow('name', 'openai-2', tr('对象名（如 openai-2）')) +
      '</div>' +
      '<div data-prov-new-openai  class="kx-display-grid kx-grid-template-columns-repeat-auto-fit-minmax-200px-1fr kx-gap-10px kx-margin-top-10px">' +
      '<label class="small faint">' + esc(tr('模型连接器')) + '<select class="inp w-100" data-prov-new="profile">' +
        '<option value="">' + esc(tr('兼容接口')) + '</option></select></label>' +
      prow('account', 'openai-main', tr('账号标识 (auth.account)')) +
      prow('secretSrc', 'secret:llm/openai-key', tr('密钥引用 (auth.secret.source)——零明文')) +
      prow('baseUrl', 'https://api.openai.com/v1', tr('Base 地址 (config.baseUrl)')) +
      prow('lowModel', 'flash-tier', tr('Low 档模型')) +
      prow('stdModel', 'standard-tier', tr('Standard 档模型')) +
      prow('highModel', 'reasoning-tier', tr('High 档模型')) +
      '</div>' +
      '<div data-prov-new-network  class="kx-display-none kx-grid-template-columns-repeat-auto-fit-minmax-200px-1fr kx-gap-10px kx-margin-top-10px">' +
      prow('proxyHttp', 'http://127.0.0.1:7890', tr('HTTP 代理 (config.proxy.http)')) +
      prow('proxyHttps', 'http://127.0.0.1:7890', tr('HTTPS 代理 (config.proxy.https)')) +
      prow('noProxy', 'localhost,127.0.0.1,::1', tr('NO_PROXY（逗号分隔）')) +
      prow('dnsServers', '<DNS_IP_A>,<DNS_IP_B>', tr('DNS servers（逗号分隔）')) +
      prow('dockerRegistry', '', tr('Docker registry mirror')) +
      prow('npm', '', tr('npm registry')) +
      prow('go', '', tr('Go module proxy')) +
      prow('apt', '', tr('apt mirror')) +
      '</div><div class="mt-25 d-flex gap-2 align-items-center">' +
      '<button type="button" class="btn btn-secondary sm" data-prov-create>' + esc(tr('创建 Provider')) + '</button>' +
      '<span class="small faint" data-prov-create-msg></span></div>';
    const profile = form.querySelector('[data-prov-new="profile"]');
    if (ctx.api.modelProfiles) void ctx.api.modelProfiles().then(r => {
      if (!r.ok || !form.isConnected) return;
      for (const p of r.data.profiles || []) {
        const option = document.createElement('option');
        option.textContent = p.title + ' · ' + (p.installed ? p.auth : tr('待安装'));
        option.value = p.id;
        option.disabled = !p.installed;
        option.profile = p;
        profile.append(option);
      }
    }).catch(() => {});
    profile.addEventListener('change', () => {
      const p = profile.selectedOptions[0]?.profile;
      const field = k => form.querySelector('[data-prov-new="' + k + '"]');
      field('baseUrl').value = p ? p.baseUrl || '' : 'https://api.openai.com/v1';
      field('baseUrl').parentElement.hidden = !!p && (p.auth !== 'bearer' || p.id === 'cursor');
      field('secretSrc').value = 'secret:llm/' + (p?.id || 'openai') + '-key';
      for (const k of ['lowModel','stdModel','highModel']) field(k).value = '';
    });
    const kindSel = form.querySelector('[data-prov-new="kind"]');
    if (kindSel) kindSel.addEventListener('change', () => {
      const net = kindSel.value === 'network';
      const a = form.querySelector('[data-prov-new-openai]');
      const b = form.querySelector('[data-prov-new-network]');
      if (a) a.style.display = net ? 'none' : 'grid';
      if (b) b.style.display = net ? 'grid' : 'none';
    });
    const createBtn = form.querySelector('[data-prov-create]');
    if (createBtn) createBtn.addEventListener('click', () => createProvider(el, ctx, form));
    htmlModal({ title: tr('添加 Provider'), wide: true, node: form, holder: slot });
  });
}

function prow(key, def, label) {
  return '<div><div class="small faint">' + esc(label) + '</div>' +
    '<input class="inp mono w-100" data-prov-new="' + key + '" value="' + esc(def) + '"  /></div>';
}

async function createProvider(el, ctx, slot) {
  const get = (k) => { const n = slot.querySelector('[data-prov-new="' + k + '"]'); return n ? String(n.value || '').trim() : ''; };
  const msg = slot.querySelector('[data-prov-create-msg]');
  const name = get('name');
  if (!name) { if (msg) msg.textContent = tr('对象名必填'); return; }
  const kind = get('kind') || 'openai';
  const profile = slot.querySelector('[data-prov-new="profile"]')?.selectedOptions[0]?.profile;
  const needsURL = !profile || (profile.auth === 'bearer' && profile.id !== 'cursor');
  if (kind !== 'network' && (!/^secret:[^\s]+$/.test(get('secretSrc')) ||
      (needsURL && !/^https:\/\//.test(get('baseUrl'))))) {
    msg.textContent = tr('请输入密钥引用和所需的 HTTPS 地址');
    return;
  }
  const tiers = Object.fromEntries([['low',get('lowModel')],['standard',get('stdModel')],['high',get('highModel')]].filter(([,v]) => v));
  const yaml = kind === 'network'
    ? networkProviderYaml(name, {
      proxyHttp: get('proxyHttp'), proxyHttps: get('proxyHttps'), noProxy: netListOf(get('noProxy')),
      dnsServers: netListOf(get('dnsServers')), dockerRegistry: get('dockerRegistry'),
      npm: get('npm'), go: get('go'), apt: get('apt'),
    })
    : dumpYaml({
      apiVersion: 'core/v1', kind: 'Provider', metadata: { name, scope: 'global' },
      spec: {
        kind: profile?.operation ? 'cli' : 'llm',
        ...(profile ? { connector: 'ConnectorOps/global/' + profile.connector } : {}),
        auth: { scheme: profile?.auth || 'bearer', account: get('account'),
          secret: { source: get('secretSrc'), rotation: 'manual' } },
        config: {
          ...(needsURL ? { baseUrl: get('baseUrl') } : {}),
          defaultModel: tiers.standard || '', models: [...new Set(Object.values(tiers))], modelTiers: tiers,
        },
      },
    });
  if (msg) msg.textContent = tr('正在创建 Provider…');
  const r = await ctx.api.apply({
    kind: 'Provider', scope: 'global', name, resourceVersion: 0,
    content: yaml, fieldManager: 'console:provider-create', reasonRef: 'provider-create:' + name,
  });
  if (msg) msg.textContent = r.ok
    ? tr('Provider 已创建生效 (rv=' + ((r.data && r.data.rv) != null ? r.data.rv : '?') + ')——刷新后可在切换器看到')
    : (tr('创建失败：') + String(r.error || r.status));
}

/** Agent 默认 Provider 绑定（scheme Agent spec.defaultProvider）——R-UX-10 二次收紧：
 * 默认=只读当前一行（值+修改按钮）；表单编辑收「修改绑定」弹窗（手改降级通路）。
 * 现读对象 YAML defaultProvider 行→下拉选在册 Provider→apply 更新（rv 乐观锁）。 */
async function hydrateAgentProviderBinding(el, ctx, ref) {
  const slot = el.querySelector('[data-agent-binding]');
  if (!slot) return;
  const res = await ctx.api.object('Agent', ref.scope, ref.name);
  if (!res.ok || !el.isConnected) { slot.innerHTML = '<div class="small faint">' + esc(tr('Provider 绑定暂不可读')) + '</div>'; return; }
  const raw = String((res.data && res.data.content) || '');
  const rv = (res.data && res.data.resourceVersion != null) ? Number(res.data.resourceVersion) : 0;
  const m = raw.match(/defaultProvider:\s*([^\n#]+)/);
  const cur = m ? m[1].trim().replace(/^["']|["']$/g, '') : 'openai-default';
  const provs = (ctx.store.objects() || []).filter((o) => o.kind === 'Provider');
  // 默认只读行（当前绑定值+修改按钮——表单不占页面）
  slot.innerHTML = '<div class="ob-ctx">' + chip(tr('默认 Provider: ') + cur, 'ok') + ' ' +
    '<button type="button" class="btn btn-secondary sm" data-bind-open>' + esc(tr('修改绑定')) + '</button> ' +
    '<span class="small faint">rv=' + esc(String(rv)) + '</span></div>';
  const openBtn = slot.querySelector('[data-bind-open]');
  if (!openBtn) return;
  openBtn.addEventListener('click', () => {
    const opts = provs.map((p) => '<option value="' + esc(p.name) + '"' + (p.name === cur ? ' selected' : '') + '>' + esc(p.name) + '</option>').join('');
    const form = document.createElement('div');
    form.innerHTML = '<div class="d-flex gap-3 align-items-center flex-wrap">' +
      '<span class="small faint">' + esc(tr('spec.defaultProvider（缺省 openai-default；不同 Agent 可绑不同 Provider）')) + ':</span>' +
      '<select class="inp kx-max-width-220px" data-bind-pick ><option value="">' + esc(tr('— 选择在册 Provider（') + provs.length + tr(' 在册）')) + ' —</option>' + opts + '</select>' +
      '<input class="inp mono w-170" data-bind-free  placeholder="' + esc(tr('或手填 provider 名')) + '" />' +
      '<button type="button" class="btn btn-secondary sm" data-bind-save>' + esc(tr('保存绑定')) + '</button>' +
      '<span class="small faint" data-bind-msg></span></div>';
    const pick = form.querySelector('[data-bind-pick]');
    const free = form.querySelector('[data-bind-free]');
    if (pick) pick.addEventListener('change', () => { if (free) free.value = String(pick.value || ''); });
    const save = form.querySelector('[data-bind-save]');
    if (save) save.addEventListener('click', async () => {
      const msg = form.querySelector('[data-bind-msg]');
      const val = String((free && free.value) || '').trim().replace(/^["']|["']$/g, '');
      if (!val) { if (msg) msg.textContent = tr('provider 名必填'); return; }
      const next = m && m[1] !== undefined
        ? raw.replace(/defaultProvider:\s*[^\n#]*/, 'defaultProvider: ' + val)
        : raw.replace(/(spec:\n)/, '$1  defaultProvider: ' + val + '\n');
      if (msg) msg.textContent = tr('正在保存绑定…');
      const r = await ctx.api.apply({
        kind: 'Agent', scope: ref.scope, name: ref.name, resourceVersion: rv,
        content: next, fieldManager: 'console:agent-provider-bind', reasonRef: 'agent-bind:' + ref.name,
      });
      if (msg) msg.textContent = r.ok
        ? tr('绑定已保存生效 (rv=' + ((r.data && r.data.rv) != null ? r.data.rv : '?') + ')——该 Agent 后续调用改用此 Provider')
        : (tr('保存失败：') + String(r.error || r.status));
    });
    htmlModal({ title: tr('修改 Provider 绑定 · ') + ref.name, wide: true, node: form, holder: slot });
  });
}
