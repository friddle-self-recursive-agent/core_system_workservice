/* wf-design-edit.js —— #387 workflow 定义页/对象页「编辑设计」按钮 + YAML 展示面收口单点。
 *
 * 用户裁决（2026-12-09，workflow 定义页/gh-issue-trigger 实证）：
 *   ① 两页加「编辑设计」按钮——直达该 workflow 对应设计文档的编辑页
 *      （designdoc/<repo>/<path>/edit，三栏对话修改+diff+人审 Apply 既有通路 #163/#277）；
 *      设计文档 Apply 后 spec.designRef 指回本文，design-first 闸投影 scheme 变更（留痕可溯）。
 *   ② YAML 展示面收敛——rawYaml 只在 workflow 定义页「scheme 声明」折叠只读块出现一处；
 *      对象页 YAML 全文卡降级为指针，手改面板收进管理员折叠区（编辑一律走设计文档）。
 *   ③ 按钮按 approvalGate 策略鉴权——human 档需显式确认后进入编辑器（词形沿用 scheme
 *      runtime.workflows.adapters.approvalGate：human|agent|auto，缺省 human）。
 *
 * 单源纪律：锚解析与 designfirst.go parseDesignRefWord / designDocDefaultFor 同词形；
 * 路由词形与 objects-create-gate.js designDocRouteOf / design-facet.js 补齐链同族。
 * 纯函数零 DOM（node 直测）；绑定层只做确认→ctx.go，零旁路写路径。 */

import { esc } from '../core/format.js';
import { chipGo } from '../render/chips.js';
import { confirmModal, toast } from './modal.js';
import { t as tr } from '../core/i18n.js';

export const WF_DESIGN_ANCHOR_DEFAULT = Object.freeze({ repo: 'core_design', path: 'concepts/workflow.md' });

/** 设计仓名字集合（docs 行形 {repo,path}——显式仓词形只认在册仓，避免把 concepts/ 误拆成仓）。 */
export function designRepoNamesOf(docs) {
  const names = new Set(['core_design']);
  for (const d of (Array.isArray(docs) ? docs : [])) {
    const repo = String((d && d.repo) || '');
    if (repo) names.add(repo);
  }
  return [...names];
}

/** spec.designRef 原词 → {repo,path}（与 designfirst.go parseDesignRefWord 同口径：
 *  core_design/<path>#<锚> 或裸 <path>；首段=在册仓名才拆，# 锚只做展示不参与解析）。 */
export function parseWfDesignRef(word, docs = []) {
  const raw = String(word == null ? '' : word).trim().split('#')[0].trim();
  if (!raw) return { repo: '', path: '' };
  const known = new Set(designRepoNamesOf(docs));
  const slash = raw.indexOf('/');
  const first = slash > 0 ? raw.slice(0, slash) : '';
  if (first && known.has(first)) return { repo: first, path: raw.slice(slash + 1).replace(/^\/+/, '') };
  return { repo: 'core_design', path: raw.replace(/^\/+/, '') };
}

/** 该 workflow 对应的设计文档锚：显式 spec.designRef 优先 → 设计仓 <name>-design.md 命中 →
 *  canonical concepts/workflow.md（缺省锚，诚实标注为通用文档——不冒充该 workflow 的专文档）。 */
export function wfDesignDocAnchorOf(name, designRef, docs = []) {
  const explicit = parseWfDesignRef(designRef, docs);
  if (explicit.repo && explicit.path) return explicit;
  const needle = String(name == null ? '' : name).toLowerCase();
  const hit = needle && (Array.isArray(docs) ? docs : []).find((d) => {
    const p = String((d && d.path) || '').toLowerCase();
    return p.includes(needle) && p.endsWith('-design.md');
  });
  if (hit) return { repo: String(hit.repo || 'core_design'), path: String(hit.path || '') };
  return { repo: WF_DESIGN_ANCHOR_DEFAULT.repo, path: WF_DESIGN_ANCHOR_DEFAULT.path };
}

/** 编辑页深链（单段整码 %2F——designdocEdit 路由词形同 objects-create-gate.js）。 */
export function wfDesignEditRouteOf(anchor) {
  const repo = String((anchor && anchor.repo) || '');
  const path = String((anchor && anchor.path) || '');
  if (!repo || !path) return '';
  return 'designdoc/' + encodeURIComponent(repo) + '/' + encodeURIComponent(path) + '/edit';
}

/** approvalGate 判读（scheme 缺省 human——spec.approval.mode 缺席按 human 档收口，不静默放行）。 */
export function wfDesignGateOf(spec) {
  const s = spec && typeof spec === 'object' ? spec : {};
  const gate = (s.approvalGate && typeof s.approvalGate === 'object') ? s.approvalGate : (s.approval || {});
  const modeRaw = String(gate.mode || '').trim().toLowerCase();
  const mode = modeRaw || 'human';
  return { mode, needsApproval: mode === 'human', word: mode === 'human' ? tr('human 档需审批') : tr(mode + ' 档自动裁定') };
}

/** 「编辑设计」按钮 HTML（两页同词位，data-nogo 防对象行点击吞事件）。 */
export function wfDesignEditBtnHtml(name, designRef, spec) {
  const gate = wfDesignGateOf(spec);
  return '<button type="button" class="btn btn-chip sm" data-wf-design-edit data-nogo="1" ' +
    'data-wf-design-name="' + esc(String(name == null ? '' : name)) + '" ' +
    'data-wf-design-ref="' + esc(String(designRef == null ? '' : designRef)) + '" ' +
    'title="' + esc(tr('打开该 workflow 的设计文档编辑页（对话修改 → 对比 → 人审 Apply；scheme 随 design-first 投影）') +
      ' · approvalGate: ' + gate.word) + '">' + esc(tr('编辑设计')) + '</button>';
}

/** gate 档位展示 chip（human 档显式「需审批」——auto/agent 档出词形不冒充人审）。 */
export function wfDesignGateChipHtml(spec) {
  const gate = wfDesignGateOf(spec);
  return '<span class="chip ' + (gate.needsApproval ? 'warn' : 'mute') + ' tiny" data-wf-design-gate="' +
    esc(gate.mode) + '" title="' + esc(tr('scheme runtime.workflows.adapters.approvalGate（缺省 human）')) + '">' +
    esc(tr('approvalGate · ') + gate.word) + '</span>';
}

/** 对象页 YAML 全文卡收口为指针（正文不再重复铺 rawYaml——展示唯一在定义页 scheme 声明）。 */
export function wfObjectYamlNoticeHtml(name) {
  return '<div class="small faint" data-wf-yaml-pointer>' +
    esc(tr('Workflow 的 YAML 声明只在定义页「scheme 声明」只读折叠展示；编辑一律走「编辑设计」→ 设计文档 Apply → design-first 投影。')) +
    '</div>' + chipGo(tr('去定义页看 scheme 声明'), 'wf/' + encodeURIComponent(String(name || '')), 'mute', true,
      tr('打开 workflow 定义页的只读 scheme 声明'));
}

/** 定义页唯一 YAML 展示：只读折叠 + 管理员手改降级收起（textarea 只在点开手改入口后才现）。 */
export function wfSchemeDeclHtml(rawYaml) {
  const raw = String(rawYaml == null ? '' : rawYaml);
  const body = raw
    ? '<pre class="wf-scheme-pre mono small" style="white-space:pre-wrap;max-height:320px;overflow:auto">' + esc(raw) + '</pre>'
    : '<div class="small faint">' + esc(tr('此 workflow 无 YAML 原文（纯内置声明）——编辑仍走设计文档。')) + '</div>';
  const admin = raw
    ? '<details class="ex-block wf-admin-yaml" style="margin-top:8px"><summary class="ex-sum small faint" style="cursor:pointer">' +
      esc(tr('管理员手改 scheme（不推荐——编辑一律走设计文档）')) + '</summary>' +
      '<div class="small faint" style="margin:6px 0">' +
      esc(tr('保存按当前版本 r 提交，版本变化报冲突；scheme 手改入口降级收起，常规编辑请点「编辑设计」。')) + '</div>' +
      '<button type="button" class="btn btn-chip sm" data-wf-yaml-btn>' + esc(tr('打开手改入口')) + '</button></details>'
    : '';
  return '<details class="wf-scheme-decl" data-wf-scheme-decl><summary class="ex-sum" style="cursor:pointer">' +
    esc(tr('scheme 声明（只读折叠 · YAML 全文仅此一处）')) + '</summary>' + body + admin + '</details>';
}

/** 链接/按钮绑定：human 档先显式确认（approvalGate 词形），再按锚现读解析进编辑器。
 *  anchors 缺省现读 /v1/design-docs（读失败=按 designRef/缺省锚降级，不冒充已读到专文档）。 */
export async function bindWfDesignEdit(el, ctx, opts = {}) {
  if (!el || typeof el.querySelectorAll !== 'function') return;
  const btns = [...el.querySelectorAll('[data-wf-design-edit]')];
  if (!btns.length) return;
  const o = opts || {};
  let docs = Array.isArray(o.docs) ? o.docs : [];
  if (!docs.length && ctx && ctx.api && typeof ctx.api.designDocs === 'function') {
    try {
      const r = await ctx.api.designDocs();
      if (r && (r.ok || r.status === 200) && r.data && Array.isArray(r.data.docs)) docs = r.data.docs;
    } catch { /* 清单缺席=按 designRef/缺省锚降级（不阻塞按钮） */ }
  }
  for (const btn of btns) {
    btn.addEventListener('click', async () => {
      const name = String(btn.getAttribute('data-wf-design-name') || o.name || '');
      const refWord = btn.hasAttribute('data-wf-design-ref')
        ? String(btn.getAttribute('data-wf-design-ref') || '')
        : String(o.designRef || '');
      const gate = wfDesignGateOf(o.spec || null);
      if (gate.needsApproval) {
        const ok = await confirmModal({
          title: tr('编辑设计 · human 档需审批'),
          confirmText: tr('知道了，去编辑设计'),
          body: esc(tr('该 workflow 的 approvalGate=human：设计改动需经审批后生效。') +
            tr('接下来在设计文档里对话修改 → 对比 → 人审 Apply，改动随 designRef 指回本文，scheme 由 design-first 通路投影。')),
        });
        if (!ok) return;
      }
      const anchor = wfDesignDocAnchorOf(name, refWord, docs);
      const route = wfDesignEditRouteOf(anchor);
      if (!route) { toast(tr('设计文档锚未解析——编辑设计未执行'), 'error'); return; }
      if (ctx && typeof ctx.go === 'function') ctx.go(route);
    });
  }
}
