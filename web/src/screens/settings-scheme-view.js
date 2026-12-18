/* settings-scheme-view.js —— Scheme 展示组件（2026-12-17 用户裁决批）：
 * 双 mount（弹窗 showSettingsScheme / 详情页内嵌 mountSchemeView）共用 schemeViewHtml；
 * 版型=左结构化 / 右文字版：左侧分组 details **默认全部折叠**（逐个点击展开——「东西这么多，
 * 展开看死人」），右侧 scheme YAML 落自适应高度只读 textarea；
 * 值映射：bool→开关形态，ref 形态（Kind/scope/name）→ data-go 链接 chip（跳对象文档页 doc/:kind/:scope/:name）；
 * 「编辑」动作=把 {kind,scope,name} 写 sessionStorage.__CC_CHAT_EDIT_TARGET__ 后跳 #/chat——
 * chat.js 侧 editTargetFromWindow 兜底读同一 key，即进 w4chat-edit 编辑文档模式。 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { dumpYaml } from '../render/md.js';
import { htmlModal } from './modal.js';

export const CORE_SCHEME_REF = 'Scheme/builtin/default';

export function schemeButton(label = '查看 Scheme') {
  return '<button class="btn btn-secondary sm" type="button" data-settings-scheme>' + esc(tr(label)) + '</button>';
}

export function schemePreviewButton() {
  return '<button class="btn btn-secondary sm" type="button" data-settings-preview disabled>' + esc(tr('预览变更')) + '</button>';
}

export function settingsNotes(rows) {
  return '<details class="settings-notes"><summary>' + esc(tr('配置说明')) + '</summary><dl>' +
    rows.map(([title, text]) => '<div><dt>' + esc(tr(title)) + '</dt><dd>' + esc(tr(text)) + '</dd></div>').join('') + '</dl></details>';
}

export function schemeValue(value) {
  if (value === undefined || value === null) return tr('未设置');
  if (value === true) return tr('开启');
  if (value === false) return tr('关闭');
  if (value === '') return tr('空字符串');
  if (Array.isArray(value)) return value.length ? value.join('、') : tr('空列表');
  return String(value);
}

/** scheme 树 → 结构化字段行（标量叶展开到 depth≤3；label=末段路径）。详情页内嵌 mount 用。 */
export function flattenSchemeFields(tree, prefix = '', out = [], depth = 0) {
  if (!tree || typeof tree !== 'object' || Array.isArray(tree) || depth > 3) return out;
  for (const k of Object.keys(tree)) {
    const v = tree[k];
    const path = prefix ? prefix + '.' + k : k;
    if (v && typeof v === 'object' && !Array.isArray(v)) flattenSchemeFields(v, path, out, depth + 1);
    else out.push({ path, label: k, value: Array.isArray(v) ? v.join('、') : v });
  }
  return out;
}

/** ref 形态判据：Kind/scope/name（Kind 大写驼峰、scope 小写词、name 宽松）——命中才画跳转链接。 */function refRouteOf(value) {
  const s = String(value == null ? '' : value);
  const m = s.match(/^([A-Z][A-Za-z0-9]+)\/([a-z0-9][a-z0-9-]*)\/([A-Za-z0-9][A-Za-z0-9._-]*)$/);
  if (!m) return null;
  const seg = (x) => encodeURIComponent(String(x));
  return { route: 'doc/' + m.slice(1).map(seg).join('/'), ref: s };
}

/** 字段值渲染：ref 形态→链接 chip（点击跳对象文档）；其余走 schemeValue 映射纯文本。 */
function valueNodeHtml(value, cls, caption) {
  const ref = refRouteOf(value);
  if (ref) {
    return '<dd' + (cls ? ' class="' + cls + '"' : '') + '><span class="settings-value-caption">' +
      esc(tr(caption || '引用')) + '</span><a class="chip acc tiny click" data-go="' + esc(ref.route) +
      '" href="#/' + esc(ref.route) + '" title="' + esc(tr('打开对象文档')) + '">' + esc(ref.ref) + '</a></dd>';
  }
  return '<dd' + (cls ? ' class="' + cls + '"' : '') + '><span class="settings-value-caption">' +
    (caption ? esc(tr(caption)) : '') + '</span>' + esc(schemeValue(value)) + '</dd>';
}

/** 字段按路径首段（group）分层：一层组 summary，二层字段值。空组不渲染。 */
function groupFields(rows) {
  const groups = new Map();
  for (const row of rows) {
    const head = String(row.path || '').split('.')[0] || tr('其他');
    if (!groups.has(head)) groups.set(head, []);
    groups.get(head).push(row);
  }
  return groups;
}

/** 「在 chat 编辑文档」动作目标：ref → {kind,scope,name}；编造不出真 kind 即不画编辑钮。 */
export function schemeEditTargetOf(ref) {
  const m = String(ref || '').match(/^([A-Z][A-Za-z0-9]+)\/([A-Za-z0-9][A-Za-z0-9._/-]*)\/([A-Za-z0-9][A-Za-z0-9._-]*)$/);
  return m ? { kind: m[1], scope: m[2], name: m[3], path: m[3], label: String(ref) } : null;
}

/** 组件本体：左结构化（全折叠）/ 右 YAML 自适应 textarea + 编辑跳转。compare 模式=只列变更字段。 */
export function schemeViewHtml({ ref, description, fields, document, route, routeLabel = '打开完整对象', compare = false, title } = {}) {
  const rows = compare ? fields.filter(({ value, next }) => JSON.stringify(value) !== JSON.stringify(next)) : fields;
  const rowHtml = ({ path, label, value, next, help, hotReload }) => '<div><dt>' + esc(tr(label)) +
    '<code>' + esc(path) + '</code></dt>' + valueNodeHtml(value, '', '当前值') +
    (compare ? valueNodeHtml(next, 'settings-value-next', '修改值') : '') +
    (help || hotReload != null ? '<dd class="settings-scheme-help">' + esc(tr(help || '')) +
      (hotReload == null ? '' : ' <span class="chip tiny ' + (hotReload ? 'ok' : 'warn') + '">' +
        esc(tr(hotReload ? '保存后自动生效' : '重启后生效')) + '</span>') + '</dd>' : '') + '</div>';
  const groups = groupFields(rows);
  // 左侧：分组 details 默认全部折叠——逐个点击才展开。
  const layers = Array.from(groups, ([name, items]) => '<details class="settings-scheme-group"><summary>' +
    esc(name) + ' <span class="faint">(' + items.length + ')</span></summary>' +
    '<dl class="settings-scheme-fields' + (compare ? ' settings-scheme-compare' : '') + '">' +
    items.map(rowHtml).join('') + '</dl></details>').join('');
  // 右侧：文字版 YAML——自适应高度只读 textarea（mount 时按 scrollHeight 撑开）。
  const yaml = document ? dumpYaml(document) : '';
  const right = '<div class="scheme-view-right"><div class="scheme-yaml-head"><span class="small faint">' +
    esc(tr(compare ? '修改后 Scheme 全文' : 'Scheme 文字版')) + '</span>' +
    '<button type="button" class="btn btn-ghost sm" data-scheme-copy>' + esc(tr('复制')) + '</button></div>' +
    '<textarea class="scheme-yaml-text" readonly spellcheck="false" data-scheme-yaml>' + esc(yaml) + '</textarea></div>';
  const editTarget = schemeEditTargetOf(ref);
  const editBtn = editTarget && !compare
    ? '<button type="button" class="btn btn-secondary sm" data-scheme-edit=\'' + esc(JSON.stringify(editTarget)) + '\'>' +
      esc(tr('在会话中编辑')) + '</button>'
    : '';
  const objectLink = route
    ? '<a class="btn btn-secondary sm" data-settings-object-link href="#/' + esc(route) + '">' + esc(tr(routeLabel)) + '</a>'
    : '';
  return '<div class="scheme-view">' +
    '<div class="scheme-view-head"><p class="settings-scheme-ref"><code>' + esc(ref || '') + '</code></p>' +
    (description ? '<p class="scheme-view-desc">' + esc(description) + '</p>' : '') +
    '<div class="scheme-view-acts">' + editBtn + objectLink + '</div></div>' +
    '<div class="scheme-view-cols">' +
    '<div class="scheme-view-left">' +
    (layers ? '<div class="settings-scheme-layers">' + layers + '</div>'
      : '<p class="small faint">' + esc(tr(compare ? '当前没有待保存的变更。' : '本组暂无可展示的字段。')) + '</p>') + '</div>' +
    right + '</div></div>';
}

/** mount 共用接线：textarea 自适应高度 + 复制 + ref 链接关弹窗 + 编辑跳 chat。 */
function wireSchemeView(root) {
  const ta = root.querySelector('[data-scheme-yaml]');
  if (ta) {
    const grow = () => { ta.style.height = 'auto'; ta.style.height = Math.max(ta.scrollHeight, 120) + 'px'; };
    grow();
    if (typeof window !== 'undefined') window.addEventListener('resize', grow, { passive: true });
  }
  const copy = root.querySelector('[data-scheme-copy]');
  if (copy && ta) copy.addEventListener('click', async () => {
    try { await navigator.clipboard.writeText(ta.value); copy.textContent = tr('已复制'); setTimeout(() => { copy.textContent = tr('复制'); }, 1600); } catch { /* 剪贴板缺席=按钮态不变 */ }
  });
  root.querySelectorAll('[data-go]').forEach((a) => a.addEventListener('click', () => {
    root.closest('[data-cc-modal]')?.querySelector('[data-cc-modal-x]')?.click();
  }));
  const edit = root.querySelector('[data-scheme-edit]');
  if (edit) edit.addEventListener('click', () => {
    try {
      const target = JSON.parse(edit.getAttribute('data-scheme-edit') || 'null');
      if (target && typeof sessionStorage !== 'undefined') {
        sessionStorage.setItem('__CC_CHAT_EDIT_TARGET__', JSON.stringify(target));
        root.closest('[data-cc-modal]')?.querySelector('[data-cc-modal-x]')?.click();
        if (typeof location !== 'undefined') location.hash = '#/chat';
      }
    } catch { /* 目标损坏=不动 */ }
  });
  root.querySelector('[data-settings-object-link]')?.addEventListener('click', () => {
    root.closest('[data-cc-modal]')?.querySelector('[data-cc-modal-x]')?.click();
  });
}

/** mount ②：详情页内嵌版（无弹窗）——host.innerHTML=组件并接线。 */
export function mountSchemeView(host, options) {
  if (!host) return null;
  host.innerHTML = schemeViewHtml(options);
  wireSchemeView(host);
  return host.firstChild;
}

/** mount ①：弹窗版（既有调用面保持 back-compat）。 */
export function showSettingsScheme(options) {
  const node = document.createElement('div');
  node.innerHTML = schemeViewHtml(options);
  wireSchemeView(node);
  return htmlModal({ title: tr(options.title || (options.compare ? '预览变更' : '配置 Scheme')), node, wide: true });
}

/** back-compat 旧入口：旧调用方（若有）仍拿同版型。 */
export function schemeDetailsHtml(options = {}) {
  return schemeViewHtml(options);
}

/** 载荷挂载助手：纯函数 HTML（refDetailHtml）里的 data-scheme-view-mount 载荷 → 组件实例。
 * innerHTML 注入侧注入后调用一次即完成组件化（零散落 mount）。 */
export function mountSchemeViewPayloads(root) {
  if (!root || !root.querySelectorAll) return;
  root.querySelectorAll('[data-scheme-view-mount][data-scheme-payload]').forEach((el) => {
    try {
      const p = JSON.parse(el.getAttribute('data-scheme-payload') || 'null');
      if (p) mountSchemeView(el, p);
    } catch { /* 载荷损坏=留装载占位 */ }
  });
}

/** [data-obj-chat-edit] 统一接线：sessionStorage 一次性投递 → #/chat（edit-doc 三段式）。
 * 任何屏（objects/tags/清单行…）的 chat 编辑钮都走这里——零散落实现。 */
export function wireChatEditEntry(root) {
  if (!root || root.__ccChatEditWired) return;
  root.__ccChatEditWired = true;
  root.addEventListener('click', (ev) => {
    const b = ev.target && ev.target.closest ? ev.target.closest('[data-obj-chat-edit]') : null;
    if (!b || !root.contains(b)) return;
    try {
      const target = JSON.parse(b.getAttribute('data-obj-chat-edit') || 'null');
      // Workflow revisions require the live object and its resource version.
      if (target?.kind === 'Workflow' && target.scope && target.name && typeof location !== 'undefined') {
        location.hash = '#/obj/Workflow/' + encodeURIComponent(target.scope) + '/' + encodeURIComponent(target.name) + '/edit';
        return;
      }
      if (target && typeof sessionStorage !== 'undefined') {
        sessionStorage.setItem('__CC_CHAT_EDIT_TARGET__', JSON.stringify(target));
        if (typeof location !== 'undefined') location.hash = '#/chat';
      }
    } catch { /* 目标损坏=不动 */ }
  });
}

/** 「编辑」入口单源（2026-12-17 用户裁决：默认所有文档/scheme 编辑走 chat 对话界面）：
 * 主钮=编辑（data-obj-chat-edit 形态，staged 一次性投递 → #/chat edit-doc 三段式；
 * Apply 前 scheme validate 必经——服务端 apply 准入即 scheme 校验，错误逐字段回显）；
 * 降级钮=表单编辑（原 /edit 路由，btn-ghost）。 */
export function editEntryHtml(ref, label = '编辑', primary = true) {
  const t = schemeEditTargetOf([ref.kind, ref.scope || 'global', ref.name].join('/'));
  if (!t) return '';
  /* 2026-12-17 再裁决：唯一「编辑」=chat 对话编辑（独立 /edit 表单页已删——编辑统一会话内）；
   * Apply 前 scheme validate 必经（服务端 apply 准入即校验，错误逐项回显）。 */
  return '<button type="button" class="btn ' + (primary ? 'btn-primary' : 'btn-secondary') + ' sm" data-obj-chat-edit=\'' +
    esc(JSON.stringify({ kind: ref.kind, scope: ref.scope || 'global', name: ref.name, path: ref.name, label: [ref.kind, ref.scope || 'global', ref.name].join('/') })) +
    '\' title="' + esc(tr('通过对话修改，预览并确认后生效')) + '">' + esc(tr(label)) + '</button>';
}

