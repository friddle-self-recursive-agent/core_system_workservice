/* objects-create-gate.js —— #316 通用新建表单的 design 先行确认闸单点。
 * issue #316（115 页面实操 2026-12-06）：「+ 新建 → 改用表单新建」创建 Workflow 被
 * 409 design-first 闸死——错误词指引「确认后随请求带 designAck=true 重放」，但表单
 * 没有任何确认控件，用户只能放弃。本文件收口三类通路：
 *   ① 对象工作台对话新建（objectCreateChatHtml/applyDraft——preAck 勾选词随首发上行）；
 *   ② 通用表单新建（openObjectCreate——同款勾选词 + design-first 409 原词形回显直达设计仓）；
 *   ③ applySessionDraft 同款闸词（objects.js 复用本文件 applyAckBodyHtml（同词形确认词））。
 * 后端闸零翻转（internal/apply/designfirst.go kind∈{Workflow,Scheme}——词形对齐
 * scheme_tunable.go 同族闸）；新建场景无 rv 冲突（rv=0），错误词形按类别分词形（docCreateErrorOf）。
 * 单一真相：新建分类/骨架/apply 载荷构造器从这里单源（objects.js/workflows.js re-export
 * 既有测试契约）；design 先行同词形=designDocDefaultFor/designDocRouteOf 一处维护。
 * R-ENG-7 拆分：objects.js >800 行红线在案，本文件按职责拆屏零语义变化。
 * 纯函数零 DOM（node 直测）；动态文本一律 esc。 */

import { esc } from '../core/format.js';
import { htmlModal } from './modal.js';
import { transcriptRows, rowsHtmlOf } from './doc-chat.js';
import { sessionDraftsOf, crudMsg, refreshSnapshot } from './objects.js';
import { diffLines, renderDiff, hunksOf } from '../render/diff.js';
import { t as tr } from '../core/i18n.js';

/** apply 载荷构造器（新建 rv=0，编辑 rv=face 现值——乐观锁恒显式，零静默重基）。 */
export function applyPayloadOf(ref, content, fieldManager, reasonRef, designAck = false) {
  const o = ref || {};
  return {
    kind: String(o.kind || ''), scope: String(o.scope || 'global'), name: String(o.name || ''),
    resourceVersion: Number(o.rv) || 0,
    content: String(content == null ? '' : content),
    fieldManager: String(fieldManager || 'console:object'),
    reasonRef: String(reasonRef || ''),
    designAck: !!designAck, // #316：design 先行确认词随 apply 上行（非闸 kind 恒 false——闸词形不变）
  };
}

/** YAML 标量（引号包裹——名字含空格/冒号也不破 YAML）。 */
function yamlScalar(v) { return JSON.stringify(String(v == null ? '' : v)); }

/** 通用新建骨架：kind/scope/name 显式，spec 留空由 scheme 校验；分类定义在场时把
 * requiredSections 作为注释提示（scheme 生成默认 spec 的可读降级——不编造字段）。 */
export function objectSkeleton(kind, scope, name, kindReg) {
  const k = String(kind || '');
  const s = String(scope || 'global') || 'global';
  const n = String(name || '');
  const lines = [
    '# 新对象骨架：按分类定义补全 spec 后点「Apply 创建」',
    'apiVersion: core/v1',
    'kind: ' + k,
    'metadata:',
    '  name: ' + yamlScalar(n),
    '  scope: ' + yamlScalar(s),
  ];
  const reg = kindReg && typeof kindReg === 'object' ? kindReg : null;
  const reqs = reg && Array.isArray(reg.requiredSections) ? reg.requiredSections : [];
  if (reqs.length) lines.push('  # 分类定义的必填章节: ' + reqs.join(', '));
  lines.push('spec: {}');
  return lines.join('\n') + '\n';
}
/* ---------- #123 R-UX-1 对话新建（描述 → AI 起草 → 确认 → Apply；表单=显式降级） ----------
 * 主通路=对话，产物与表单新建同一 apply 写通路（applyPayloadOf rv=0）——零双源。
 * 纯函数先行（node 直测）：首条指令 / 草稿提取 / 预览 HTML；真会话走 chatFaces。 */

/* ---------- #316 design 先行确认闸（通用新建/编辑表单的同款确认通路） ----------
 * 后端闸词形零翻转（internal/apply/designfirst.go kind∈{Workflow,Scheme}，designAck=true
 * 确认重放；程序化写豁免）；前端职责=把「确认」做成显式控件而不是让用户被 409 闸死。 */

/** design-first 闸覆盖的 kind（与 internal/apply/designfirst.go designFirstKinds 同清单；
 * 前端零后端词形依赖——清单按 kind 声明面判定，scheme 增删闸面时本表随行）。 */
export function isDesignFirstKind(kind) {
  return kind === 'Workflow' || kind === 'Scheme';
}

/** 该 kind 的缺省设计文档锚（与 designfirst.go 缺省锚词形同族——workflow=concepts/workflow.md；
 * scheme=tunable 闸锚 concepts/scheme.md；其余 kind 不进闸返回空 repo）。 */
export function designDocDefaultFor(kind) {
  if (kind === 'Workflow') return { repo: 'core_design', path: 'concepts/workflow.md' };
  if (kind === 'Scheme') return { repo: 'core_design', path: 'concepts/scheme.md' };
  return { repo: '', path: '' };
}

/** designdoc 编辑器深链（repo/path 两段——词形 designdoc/<repo>/<path>/edit，#/%2F 整段单段编码；
 * kind 词形走缺省锚表，raw 词形=后端 designDoc{repo,path}。锚缺席=空串不编造路由）。 */
export function designDocRouteOf(kindOrRepo, rawPath) {
  const dd = rawPath != null
    ? { repo: String(kindOrRepo || ''), path: String(rawPath || '') }
    : designDocDefaultFor(kindOrRepo);
  if (!dd.repo || !dd.path) return '';
  return 'designdoc/' + encodeURIComponent(dd.repo) + '/' + encodeURIComponent(dd.path) + '/edit';
}

/** design 先行确认词（闸 kind 同款交互——Scheme 编辑器 applySessionDraft 同词形；其余 kind 空串）。 */
export function applyAckBodyHtml(kind) {
  if (!isDesignFirstKind(kind)) return '';
  const dd = designDocDefaultFor(kind);
  return '<label class="small" style="display:block;margin-top:8px"><input type="checkbox" data-apply-designack /> ' +
    esc(tr('design 先行：我已先改/确认设计文档（' + dd.repo + '/' + dd.path + '）——不勾选保存将被拒绝')) + '</label>';
}

/** 确认词勾选状态（confirmModal 落 DOM 后读；change 即时记——resolve 前面板已移除事后查不可得）。 */
export function readApplyAckOf(root) {
  const box = typeof root !== 'undefined' && root && typeof root.querySelector === 'function'
    ? root.querySelector('[data-apply-designack]')
    : null;
  return !!(box && box.checked);
}

/** 创建失败词形按类别拆分（#316 之 2——409 design-first 与版本冲突分词形；新建 rv=0 无版本冲突）：
 * design-first=原后端词面 + 直达设计仓的确认出口（原词保留不静默合并）；版本冲突=显式「对象已存在/版本已变」
 * 人话词形（不再拼「重读后再试」误导串）；其余=后端原词面原样。 */
export function docCreateErrorOf(r, kind) {
  const status = Number((r && r.status) || 0);
  const backend = String((r && (r.error || '')) || '') || String(status || tr('网络'));
  if (status === 409 && r && r.data && r.data.reason === 'design-first') {
    const raw = r.data.designDoc && r.data.designDoc.repo ? r.data.designDoc : designDocDefaultFor(kind);
    const route = designDocRouteOf(raw.repo, raw.path);
    return backend + tr(' ——先落设计文档再创建：') + (route ? ' #/' + route : '');
  }
  if (status === 409) return backend + tr(' ——该对象已存在且版本已变（按当前值更新，不要新建）。');
  return backend;
}

/** 对话新建首条指令：分类/作用域/名 + 骨架 + 描述 → 要求整块 YAML（只补 spec，不改名）。 */
export function buildCreatePrompt(ref, description, skeleton) {
  const o = ref || {};
  return tr('请新建对象 ') + String(o.kind || '') + tr('（作用域 ') + String(o.scope || 'global') +
    tr('，名称 ') + String(o.name || '') + tr('）。需求描述：') + String(description || '') +
    '\n\n' + tr('初始骨架（权威基线，只补全 spec，不改 kind/scope/name）：') +
    '\n```yaml\n' + String(skeleton || '') + '\n```\n' +
    tr('输出要求：给出完整 YAML 声明，放在一个 ```yaml 代码块里；kind/scope/name 与骨架一致；解释放代码块外。');
}

/** 助手回复 → 最后一个合法 ```yaml 草稿（零命中=空串，不冒充草稿）。 */
export function createDraftOf(rows) {
  const drafts = sessionDraftsOf(rows); // 同会话草稿栈（最后一个合法 yaml 块为当前草稿）
  return drafts.length ? drafts[drafts.length - 1] : '';
}

/** 新建预览（纯 HTML）：骨架 → 草稿的逐行差异 + 唯一确认按钮（次操作，主按钮仍在页头）。 */
export function createPreviewHtml(skeleton, draft) {
  const yaml = String(draft || '').trim();
  if (!yaml) return '<div class="small faint" style="margin-top:8px">' +
    esc(tr('最近回复未含 ```yaml 草稿——请让助手给出完整 YAML 声明后点「生成草稿」。')) + '</div>';
  const base = String(skeleton || '');
  const lines = diffLines(base, yaml);
  return '<div class="card" style="margin-top:10px"><div class="card-h"><span class="h-title">' +
    esc(tr('新建预览（') + hunksOf(lines).length + tr(' 处变更）')) + '</span><span class="h-right">' +
    '<button type="button" class="btn btn-secondary sm" data-occ-apply>' + esc(tr('确认 Apply')) + '</button>' +
    '</span></div><div class="card-b" style="max-height:260px;overflow:auto">' + renderDiff(lines) + '</div></div>';
}

/** 对话新建面板 HTML（纯函数）：元信息一行 + 描述框 + 转录 + 预览；降级入口显式可见。 */
export function objectCreateChatHtml(state) {
  const s = state || {};
  const kinds = (s.kindValues || []).map((n) =>
    '<option value="' + esc(n) + '"' + (String(s.kind || '') === String(n) ? ' selected' : '') + '>' + esc(n) + '</option>').join('');
  return '<div class="doc-chat" data-occ-root>' +
    '<div class="ob-ctx" style="margin-bottom:8px">' +
    '<select class="inp" data-occ-kind style="max-width:180px">' + kinds + '</select>' +
    '<input class="inp mono" data-occ-scope value="' + esc(s.scope || 'global') + '" style="width:140px" placeholder="' + esc(tr('作用域')) + '" />' +
    '<input class="inp mono" data-occ-name value="' + esc(s.name || '') + '" style="width:180px" placeholder="' + esc(tr('对象名')) + '" /></div>' +
    '<div class="dc-transcript" data-occ-transcript style="max-height:260px;overflow:auto">' + rowsHtmlOf(s.rows) + '</div>' +
    '<div class="dc-composer" style="padding:8px"><textarea class="inp" data-occ-desc rows="3" placeholder="' +
    esc(tr('描述要新建的对象（用途/关键字段/验收）——AI 起草完整 YAML，确认后 Apply')) + '"></textarea>' +
    '<div class="dc-acts">' +
    '<button type="button" class="btn btn-chip sm" data-occ-send>' + esc(tr('发送描述')) + '</button>' +
    '<button type="button" class="btn btn-chip sm" data-occ-preview-btn>' + esc(tr('生成草稿')) + '</button>' +
    '<button type="button" class="btn btn-ghost sm" data-occ-stop hidden>' + esc(tr('停止')) + '</button>' +
    '<button type="button" class="btn btn-ghost sm" data-occ-form>' + esc(tr('改用表单新建')) + '</button>' +
    '<label class="small" data-occ-designack-row style="display:none"><input type="checkbox" data-occ-designack /> ' +
    esc(tr('design 先行：我已先改/确认设计文档——不勾选保存将被拒绝')) + '</label>' +
    '<span class="small faint" data-occ-msg>' + esc(s.note || '') + '</span></div></div>' +
    '<div data-occ-preview>' + createPreviewHtml(s.skeleton || '', s.draft || '') + '</div></div>';
}

/** 写成功后现读快照：docCache 全量失效 + 快照现读（切换器与快照同拍收敛）。
 * 规则/归属索引清空=objects.js 模块态——hooks 由 objects.js 单向注入（setupObjectCreateDeps），
 * 注入缺省=零翻转（只清 docCache，规则索引随快照 store.init 收敛）。 */


function closeTopModal() {
  if (typeof document === 'undefined') return;
  const x = document.querySelector('.chat-modal [data-cc-modal-x]');
  if (x) x.click();
}

/** 新建分类登记（对话入口与表单降级共用同一来源——零双源）：kinds 面现读优先，缺席=快照名字。 */
async function createKindRegistry(ctx) {
  const regByName = new Map();
  try {
    const r = await ctx.api.kinds();
    if (r.ok && r.data && Array.isArray(r.data.kinds)) {
      r.data.kinds.forEach((k) => { if (k && (k.name || k.kind)) regByName.set(String(k.name || k.kind), k); });
    }
  } catch { /* kinds 面缺席=降级用快照 schemeKinds */ }
  const names = regByName.size
    ? Array.from(regByName.keys())
    : ctx.store.kinds().map((k) => String(k && k.name ? k.name : k)).filter(Boolean);
  return { byName: regByName, names };
}

/** 表单确认词现读（openObjectCreate 表单 data-oc-designack 勾选态）。 */
function formAckOf(form) {
  const box = form && typeof form.querySelector === 'function' ? form.querySelector('[data-oc-designack]') : null;
  return !!(box && box.checked);
}

/** 通用新建：kind 来自 scheme 在册分类，scope 显式；骨架=scheme 默认 spec（缺席=空 spec），
 * Apply 与编辑器同一写通路（rv=0+校验闸门），成功后切换器即时可见并深链到新对象。
 * R-UX-1 §6：本函数只作为显式降级通路（「表单新建」按钮），默认入口=openObjectCreateChat。 */
export async function openObjectCreate(el, ctx) {
  const { byName: regByName, names } = await createKindRegistry(ctx);
  if (!names.length) {
    crudMsg(el, esc(tr('新建暂不可用：分类定义在册为空（scheme 快照缺席）。')));
    return;
  }
  const holder = document.createElement('div');
  holder.hidden = true;
  el.appendChild(holder);
  const form = document.createElement('div');
  form.innerHTML = '<div style="display:grid;gap:10px">' +
    '<div><div class="small faint">' + esc(tr('对象分类')) + '</div><select class="inp" data-oc-kind style="width:100%">' +
    names.map((n) => '<option value="' + esc(n) + '">' + esc(n) + '</option>').join('') + '</select></div>' +
    '<div style="display:flex;gap:10px;flex-wrap:wrap">' +
    '<div><div class="small faint">' + esc(tr('作用域')) + '</div><input class="inp mono" data-oc-scope value="global" style="width:180px" /></div>' +
    '<div><div class="small faint">' + esc(tr('对象名')) + '</div><input class="inp mono" data-oc-name placeholder="my-object" style="width:220px" /></div></div>' +
    '<div><div class="small faint">' + esc(tr('YAML 声明（可手改；保存走同一校验闸门）')) + '</div>' +
    '<textarea class="inp mono" data-oc-yaml rows="12" spellcheck="false" style="width:100%;font-size:12px"></textarea></div>' +
    '<label class="small" data-oc-designack-row style="display:none"><input type="checkbox" data-oc-designack /> ' +
    esc(tr('design 先行：我已先改/确认设计文档——不勾选保存将被拒绝')) + '</label>' +
    '<div style="display:flex;gap:8px;align-items:center"><button type="button" class="btn btn-primary sm" data-oc-apply>' + esc(tr('Apply 创建')) + '</button>' +
    '<span class="small faint" data-oc-msg></span></div></div>';
  const kindSel = form.querySelector('[data-oc-kind]');
  const scopeIn = form.querySelector('[data-oc-scope]');
  const nameIn = form.querySelector('[data-oc-name]');
  const ta = form.querySelector('[data-oc-yaml]');
  const msg = form.querySelector('[data-oc-msg]');
  const sync = () => {
    ta.value = objectSkeleton(kindSel.value, scopeIn.value, nameIn.value, regByName.get(kindSel.value));
    // #316：design 先行确认词只对闸 kind 出现（Workflow/Scheme）——锚=该 kind 的权威设计文档路径。
    const row = form.querySelector('[data-oc-designack-row]');
    if (row) {
      const gated = isDesignFirstKind(kindSel.value);
      row.style.display = gated ? '' : 'none';
      row.querySelector('[data-oc-designack]').checked = false;
      const dd = designDocDefaultFor(kindSel.value);
      row.querySelector('[data-oc-designack]').parentElement.setAttribute('title', dd.repo + '/' + dd.path);
    }
  };
  sync();
  [kindSel, scopeIn, nameIn].forEach((n) => n.addEventListener('change', sync));
  nameIn.addEventListener('input', sync);
  form.querySelector('[data-oc-apply]').addEventListener('click', async () => {
    const kind = String(kindSel.value || '');
    const scope = String(scopeIn.value || 'global').trim() || 'global';
    const name = String(nameIn.value || '').trim();
    if (!name) { msg.textContent = tr('对象名必填'); return; }
    msg.textContent = tr('正在创建…');
    // #316：design-first 闸 kind 确认词随 apply 上行（勾选=我已知该 kind 改动须先落设计文档）；
    // 409 design-first=原表单原词保留，追加直达设计仓的落稿出口（不静默合并、不误导）。
    const r = await ctx.api.apply(applyPayloadOf({ kind, scope, name, rv: 0 }, ta.value,
      'console:object-create', 'object-create:' + name, formAckOf(form)));
    if (!r.ok) { msg.textContent = tr('创建失败：') + docCreateErrorOf(r, kind); return; }
    const ok = await refreshSnapshot(ctx);
    closeTopModal();
    if (!ok) { crudMsg(el, esc(tr('对象已创建，但快照刷新失败——重进页面即可见。'))); return; }
    crudMsg(el, esc(tr('对象已生效（') + kind + '/' + scope + '/' + name + tr('）。')));
    const cb = pendingCreateCb; pendingCreateCb = null;
    if (typeof cb === 'function') { try { cb(kind, scope, name); } catch { /* 回调失败不吞主链成功 */ } return; }
    ctx.go(objRoute(kind, scope, name));
  });
  htmlModal({ title: tr('新建对象（通用）——显式降级通路'), wide: true, node: form, holder });
}

/** R-UX-1 新建默认入口：描述 → AI 起草 → 确认 → Apply（与表单同一 applyPayloadOf 写通路，
 * 产物同源、零双源）。真会话走 chatFaces（create/send/transcript/state）；通路缺席=显式降级提示，
 * 绝不假装起草成功。Apply 唯一人点入口，rv=0 且乐观锁由同一校验闸门把关。 */
/** 对话新建面板确认词现读（data-occ-designack 勾选态）。 */
function preAckOf(node) {
  const box = node && typeof node.querySelector === 'function' ? node.querySelector('[data-occ-designack]') : null;
  return !!(box && box.checked);
}

export async function openObjectCreateChat(el, ctx) {
  const { byName: regByName, names } = await createKindRegistry(ctx);
  if (!names.length) {
    crudMsg(el, esc(tr('新建暂不可用：分类定义在册为空（scheme 快照缺席）。')));
    return;
  }
  const f = (typeof window !== 'undefined' && window.__CC && window.__CC.chatFaces) || null;
  const holder = document.createElement('div');
  holder.hidden = true;
  el.appendChild(holder);
  const node = document.createElement('div');
  node.innerHTML = objectCreateChatHtml({
    kindValues: names, kind: names[0], scope: 'global',
    note: f ? tr('先写需求描述，AI 会起草完整 YAML；确认后才 Apply。') :
      tr('对话通路未注入——请点「改用表单新建」手填。'),
  });
  let sessionId = '';
  let running = false;
  let rows = [];
  let draft = '';
  let timer = null;

  htmlModal({ title: tr('对话新建对象（描述 → AI 起草 → 确认 Apply）'), wide: true, node, holder })
    .then(() => { if (timer) clearInterval(timer); });

  const msg = (text) => { const n = node.querySelector('[data-occ-msg]'); if (n) n.textContent = String(text || ''); };
  const meta = () => {
    const g = (s) => { const n = node.querySelector('[data-occ-' + s + ']'); return n ? String(n.value || '').trim() : ''; };
    return { kind: g('kind'), scope: g('scope') || 'global', name: g('name') };
  };
  const skeletonOf = () => {
    const m = meta();
    // #316：确认词只对 design-first 闸 kind 出现（与表单新建同款交互——分类切换即同步）。
    const row = node.querySelector('[data-occ-designack-row]');
    if (row) {
      row.style.display = isDesignFirstKind(m.kind) ? '' : 'none';
      const box = row.querySelector('[data-occ-designack]');
      if (box) box.checked = false;
    }
    return objectSkeleton(m.kind, m.scope, m.name, regByName.get(m.kind));
  };
  const paintRows = () => {
    const box = node.querySelector('[data-occ-transcript]');
    if (box) { box.innerHTML = rowsHtmlOf(rows); box.scrollTop = box.scrollHeight; }
  };
  const paintPreview = () => {
    const box = node.querySelector('[data-occ-preview]');
    if (!box) return;
    box.innerHTML = createPreviewHtml(skeletonOf(), draft);
    const applyBtn = box.querySelector('[data-occ-apply]');
    if (applyBtn) applyBtn.addEventListener('click', () => void applyDraft());
  };

  const refresh = async () => {
    if (!sessionId || !f || typeof f.transcript !== 'function') return;
    const r = await f.transcript(sessionId, 40);
    if (!(r && r.status === 200 && Array.isArray(r.data && r.data.events))) return;
    rows = transcriptRows(r.data.events);
    paintRows();
    const st = await f.state(sessionId);
    running = !!(st && st.status === 200 && st.data && st.data.running === true);
    const sendBtn = node.querySelector('[data-occ-send]');
    if (sendBtn) sendBtn.disabled = running;
    const stopBtn = node.querySelector('[data-occ-stop]');
    if (stopBtn) stopBtn.hidden = !running;
  };
  const send = async () => {
    const ta = node.querySelector('[data-occ-desc]');
    const description = String((ta && ta.value) || '').trim();
    if (!description) { msg(tr('请先描述要新建的对象')); return; }
    const m = meta();
    if (!m.name) { msg(tr('对象名必填')); return; }
    if (!f || typeof f.send !== 'function') { msg(tr('对话通路未注入——请改用表单新建手填。')); return; }
    if (running) { msg(tr('上一轮仍在运行——可点停止')); return; }
    try {
      if (!sessionId) {
        const r = await f.create();
        if (!(r && r.status === 200 && r.data && r.data.sessionId)) throw new Error(tr('新会话失败'));
        sessionId = String(r.data.sessionId);
      }
      const text = !rows.length ? buildCreatePrompt(m, description, skeletonOf()) : description;
      const r = await f.send(sessionId, text, 'queue');
      if (!(r && r.status === 200)) { msg(tr('发送失败：') + String((r && r.data && r.data.error) || r.status)); return; }
      if (ta) ta.value = '';
      msg(tr('已发送描述——等待助手起草 YAML…'));
      await refresh();
    } catch (e) { msg(String((e && e.message) || e)); }
  };
  const preview = () => {
    draft = createDraftOf(rows);
    if (!draft) msg(tr('最近回复未含 ```yaml 草稿——请让助手给出完整 YAML 声明。'));
    paintPreview();
  };
  const applyDraft = async () => {
    const content = draft || createDraftOf(rows);
    const m = meta();
    if (!content) { msg(tr('没有可 Apply 的草稿——先生成草稿。')); return; }
    if (!m.name) { msg(tr('对象名必填')); return; }
    msg(tr('正在创建…'));
    // 与表单新建共用同一写通路（applyPayloadOf rv=0 + 统一校验闸门）——零双源。
    // #316：design-first 闸 kind（Workflow/Scheme）确认词随首发上行（preAck=勾选词现读——
    // 勾选=我已知该 kind 改动须先落设计文档；后端闸仍按 spec.designRef 现况判定零翻转）。
    const r = await ctx.api.apply(applyPayloadOf({ ...m, rv: 0 }, content,
      'console:object-chat-create', 'object-chat-create:' + m.name, preAckOf(node)));
    if (!r.ok) { msg(tr('创建失败：') + docCreateErrorOf(r, m.kind)); return; }
    const ok = await refreshSnapshot(ctx);
    closeTopModal();
    if (!ok) { crudMsg(el, esc(tr('对象已创建，但快照刷新失败——重进页面即可见。'))); return; }
    crudMsg(el, esc(tr('对象已对话创建生效（') + m.kind + '/' + m.scope + '/' + m.name + tr('）。')));
    ctx.go(objRoute(m.kind, m.scope, m.name));
  };

  node.querySelector('[data-occ-send]').addEventListener('click', () => void send());
  node.querySelector('[data-occ-preview-btn]').addEventListener('click', preview);
  node.querySelector('[data-occ-stop]').addEventListener('click', async () => {
    if (sessionId && f && typeof f.stop === 'function') await f.stop(sessionId);
  });
  node.querySelector('[data-occ-form]').addEventListener('click', () => {
    closeTopModal();
    void openObjectCreate(el, ctx);
  });
  const desc = node.querySelector('[data-occ-desc]');
  if (desc) desc.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' && !ev.shiftKey) { ev.preventDefault(); void send(); }
  });
  timer = setInterval(() => { refresh().catch(() => {}); }, 1800);
  refresh().catch(() => {});
}
/** 通用新建（复用 openObjectCreate 的 kind/scope/name+骨架+Apply 链——传入宿主根节点
 * 用于回执与挂载；onCreated(kind, scope, name)=成功回调（深链/重绘由调用方定）。 */
export function openDocCreateModal(rootEl, ctx, onCreated) {
  const host = rootEl || (typeof document !== 'undefined' ? document.querySelector('.cc-app') : null);
  if (!host) return;
  openObjectCreate(host, ctx);
  if (typeof onCreated === 'function') pendingCreateCb = onCreated;
}
/* 新建/删除成功后的跨屏回调（单槽——最近一次调用生效；docs/tags 屏用它做重绘/深链）。 */
let pendingCreateCb = null;
let pendingDeleteCb = null;
