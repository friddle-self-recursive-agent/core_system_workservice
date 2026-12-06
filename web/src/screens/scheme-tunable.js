/* scheme-tunable.js —— scheme 可调字段纯函数库（issue #290；#304 起独立页退役）。
 *
 * #304（2026-12-06 用户令）：「首先能编辑就行。就在对象编辑器一起编辑。不需要单独出来。」
 * —— 独立页 #/scheme-tunable 退役（导航零入口、访问重定向 #/obj/Scheme/builtin/default），
 * 编辑权威入口=对象工作台 Scheme 对象编辑器（apply/designAck 闸 + sch.Replace 热刷新）。
 * 本文件保留：①白名单键元信息表纯函数 schemeTunableMetaHtml（对象编辑器侧栏复用，
 * 数据源仍=GET /v1/scheme/tunable——当前值/生效（热/装配期）/说明）；②tunable diff/
 * 收集纯函数与 GET/POST 词形文档（后端 tunable API 保留不删——闸与审计照旧）。
 *
 * #290 原始词形（API 契约，后端照旧）：「scheme 中如何修改 6 个核心开发的并发……用浏览器
 * 操作」——taskScheduler.perService/perRepo/maxConcurrent 等可调字段此前只能 ssh sed
 * scheme-runtime.yaml + pkill cored 红线重启。本屏把编辑入口搬到浏览器：
 *   ① GET /v1/scheme/tunable 白名单表单（int 输入/bool 勾选、当前值预填、
 *      热生效 vs 需重启徽标、desc 说明）；
 *   ② save 只 POST 变更字段（diff 快照——进入时快照初值，提交时只带差异叶子）；
 *   ③ 结果 note 显示 applied 数 + backup 路径 + 生效词形（下一拍生效零重启）；
 *   ④ 405 只读错误原样呈现（不静默）；writable=false 禁用输入并明示原因；
 *      GET 失败显示诚实错误（不冒充空表单） */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { toast } from './modal.js';
import { bindSchemeCoverage, coverageTableHtml } from './design-facet.js';

export const SCHEME_TUNABLE_ROUTE = 'scheme-tunable';

/* 白名单叶词形（与后端 schemeTunableWhitelist 同源——后端是唯一权威，本表只做渲染顺序） */
const LEAVES = ['enabled', 'maxConcurrent', 'perService', 'perRepo', 'maxAttempts'];

/** 屏主体 HTML（纯函数，测试直投）。data 为 GET /v1/scheme/tunable 载荷；err 为读取失败词形。 */
export function schemeTunableScreenHtml(data, opts = {}) {
  const head = '<div class="screen-head"><h2>' + esc(tr('scheme 可调字段')) + '</h2>' +
    '<div class="small faint">#290 · spec.runtime.taskScheduler 白名单 · ' +
    esc(tr('调度器每拍热读，保存后下一拍生效零重启')) + '</div></div>';
  if (opts.error) {
    /* GET 失败=诚实错误态（不冒充空表单——「不会把缺失伪装成空」口径）。 */
    return head + '<div class="note error" data-st-error>' +
      esc(tr('scheme 可调字段读取失败：') + opts.error) + '</div>';
  }
  if (!data) {
    return head + '<div class="small faint" data-st-loading>' + esc(tr('现读中…')) + '</div>';
  }
  const writable = data.writable !== false;
  const values = (data.values && data.values.taskScheduler) || {};
  const fields = Array.isArray(data.fields) ? data.fields : [];
  const rows = fields.map((f) => {
    const leaf = f.path ? f.path.replace(/^taskScheduler\./, '') : '';
    const v = values[leaf];
    const hot = f.hotReload
      ? '<span class="pill" data-st-hot title="' + esc(tr('调度器每拍 ConfigOf 现读，保存即下一拍生效')) + '">' + esc(tr('热生效')) + '</span>'
      : '<span class="pill faint" data-st-cold>' + esc(tr('需重启')) + '</span>';
    let input;
    if (f.type === 'bool') {
      input = '<input type="checkbox" data-st-leaf="' + esc(leaf) + '" data-st-type="bool"' +
        (v === true ? ' checked' : '') + (writable ? '' : ' disabled') + ' />';
    } else {
      input = '<input type="number" class="input" min="' + (f.min != null ? f.min : 1) + '" step="1"' +
        ' data-st-leaf="' + esc(leaf) + '" data-st-type="int"' +
        ' value="' + (v == null ? '' : esc(String(v))) + '"' + (writable ? '' : ' disabled') + ' />';
    }
    return '<tr data-st-row="' + esc(leaf) + '">' +
      '<td>' + esc(f.path || leaf) + '</td><td>' + input + '</td><td>' + hot + '</td>' +
      '<td class="small faint">' + esc(f.desc || '') + '</td></tr>';
  }).join('');
  const readOnlyNote = writable ? '' :
    '<div class="note error" data-st-readonly>' + esc(data.readOnlyReason || tr('只读部署：写面未开启')) + '</div>';
  return head +
    '<div class="small faint" data-st-source>' + esc(tr('来源：') + (data.source || tr('（内存态，无落盘来源）'))) + '</div>' +
    readOnlyNote +
    '<div class="note" data-st-note hidden></div>' +
    /* #277 验收 3：全 kind 设计覆盖盘点（缺哪补哪——补齐按钮直达 designdoc 编辑器）。 */
    '<section class="card" style="margin-bottom:12px" data-scheme-coverage-card><div class="card-h"><span class="h-title">' +
    esc(tr('设计覆盖盘点（每 kind：设计文档 + template + 示例）')) + '</span></div>' +
    '<div class="card-b"><div data-scheme-coverage><div class="small faint">' + esc(tr('覆盖盘点现读中…')) + '</div></div></div></section>' +
    '<table class="table" data-st-table><thead><tr>' +
    '<th>' + esc(tr('字段')) + '</th><th>' + esc(tr('当前值')) + '</th><th>' + esc(tr('生效')) + '</th><th>' + esc(tr('说明')) + '</th></tr></thead>' +
    '<tbody>' + rows + '</tbody></table>' +
    /* #277 验收 4：design 先行闸——保存前确认已先落设计文档（concepts/scheme.md）。 */
    '<label class="small" style="display:block;margin-top:8px" data-st-designack-row>' +
    '<input type="checkbox" data-st-designack /> ' +
    esc(tr('design 先行：我已先改/确认设计文档（concepts/scheme.md）——不勾选保存将被 409 design-first 拒绝')) +
    '</label>' +
    '<div class="row gap" style="margin-top:8px">' +
    '<button class="btn btn-primary" data-st-save' + (writable ? '' : ' disabled') + '>' + esc(tr('保存变更')) + '</button>' +
    '<button class="btn btn-secondary" data-st-reload' + (writable ? '' : ' disabled') + '>' + esc(tr('重新现读')) + '</button>' +
    '</div>';
}

/** diff 快照：base=进入时 GET 的 values.taskScheduler 快照，now=表单现值——只收变更叶子
 * （save 只 POST 变更字段，#290）。int 叶做空串跳过（未填=不动该叶）。 */
export function tunableDiffValues(base, now) {
  const out = {};
  for (const leaf of LEAVES) {
    if (!(leaf in now)) continue;
    const b = base ? base[leaf] : undefined;
    const n = now[leaf];
    if (n === '' || n == null) continue; // 未填=不动该叶
    if (leaf === 'enabled') {
      if (b !== n) out[leaf] = n; // bool：翻转才算变更
    } else {
      const bn = Number(n); // int：数值化比对（表单词形恒字符串，GET 快照是数字）
      if (!Number.isFinite(bn) || Number(b) === bn) continue;
      out[leaf] = bn;
    }
  }
  return out;
}

/** 表单现值收集（DOM → {leaf: typed value}；int 收敛为 Number，bool 为布尔）。 */
export function tunableCollectForm(root) {
  const now = {};
  root.querySelectorAll('[data-st-leaf]').forEach((inp) => {
    const leaf = inp.getAttribute('data-st-leaf');
    now[leaf] = inp.getAttribute('data-st-type') === 'bool' ? !!inp.checked : inp.value.trim();
  });
  return now;
}

/** #304 白名单键元信息表（纯函数，测试直投）：对象工作台 Scheme 对象编辑器侧栏复用——
 * 独立页退役后，白名单键的「当前值 / 生效（热/装配期）/ 说明」元信息在此呈现（只读提示，
 * 编辑=在正文 YAML 改后走 Apply 闸）。data=GET /v1/scheme/tunable 载荷；opts.error=读取
 * 失败词形。失败/载荷缺席=诚实词形，不冒充空表。 */
export function schemeTunableMetaHtml(data, opts = {}) {
  const head = '<div class="card-h"><span class="h-title">' + esc(tr('可调字段元信息')) + '</span>' +
    '<span class="small faint">' + esc(tr('白名单键当前值与生效词形——编辑在左侧正文 YAML，Apply 后热刷新')) + '</span></div>';
  if (opts.error) {
    return head + '<div class="note error" data-stm-error>' +
      esc(tr('scheme 可调字段读取失败：') + opts.error) + '</div>';
  }
  if (!data) {
    return head + '<div class="small faint" data-stm-loading>' + esc(tr('可调字段元信息现读中…')) + '</div>';
  }
  const writable = data.writable !== false;
  const values = (data.values && typeof data.values === 'object') ? data.values : {};
  const fields = Array.isArray(data.fields) ? data.fields : [];
  const rows = fields.map((f) => {
    const path = String(f.path || '');
    const dot = path.indexOf('.');
    const sec = dot > 0 ? path.slice(0, dot) : path;
    const leaf = dot > 0 ? path.slice(dot + 1) : '';
    const secVals = (values[sec] && typeof values[sec] === 'object') ? values[sec] : {};
    const v = secVals[leaf];
    const shown = (v == null || v === '')
      ? '<span class="faint">' + esc(tr('（未声明=缺省）')) + '</span>'
      : '<span class="mono">' + esc(String(v)) + '</span>';
    const hot = f.hotReload
      ? '<span class="pill" data-stm-hot title="' + esc(tr('消费点每拍/每次现读——Apply 落库 Replace 后下一拍生效零重启')) + '">' + esc(tr('热生效')) + '</span>'
      : '<span class="pill faint" data-stm-cold title="' + esc(tr('装配期读一次——Apply 后需重启 cored 生效')) + '">' + esc(tr('需重启')) + '</span>';
    return '<tr data-stm-row="' + esc(path) + '"><td class="mono small">' + esc(path) + '</td>' +
      '<td>' + shown + '</td><td>' + hot + '</td>' +
      '<td class="small faint">' + esc(f.desc || '') + '</td></tr>';
  }).join('');
  const w = writable
    ? '<span class="pill" data-stm-writable>' + esc(tr('写面开启')) + '</span>'
    : '<span class="pill faint" data-stm-readonly>' + esc(tr('只读部署：') + (data.readOnlyReason || tr('写面未开启'))) + '</span>';
  return head +
    '<div class="small faint" data-stm-source style="margin-bottom:6px">' + esc(tr('来源：') + (data.source || tr('（内存态，无落盘来源）'))) + ' ' + w + '</div>' +
    '<table class="table" data-stm-table style="margin-top:4px"><thead><tr>' +
    '<th>' + esc(tr('字段')) + '</th><th>' + esc(tr('当前值')) + '</th><th>' + esc(tr('生效')) + '</th><th>' + esc(tr('说明')) + '</th></tr></thead>' +
    '<tbody>' + rows + '</tbody></table>';
}

/* render：先骨架再注水；baseSnapshot=GET 初值快照（diff 基准）；WeakSet 门防重绘叠监听。 */
const ST_WIRED = new WeakSet();

export function render(el, ctx) {
  el.innerHTML = schemeTunableScreenHtml(null);
  if (!ST_WIRED.has(el)) {
    ST_WIRED.add(el);
    el.addEventListener('click', (ev) => {
      const hit = ev.target && ev.target.closest
        ? ev.target.closest('[data-st-save],[data-st-reload]') : null;
      if (!hit || !el.contains(hit)) return;
      ev.preventDefault();
      if (hit.hasAttribute('data-st-reload')) { void paint(el, ctx); return; }
      void save(el, ctx);
    });
  }
  void paint(el, ctx);
}

async function paint(el, ctx, note) {
  const r = await ctx.api.request('v1/scheme/tunable');
  if (!el.isConnected) return;
  if (!r.ok) {
    /* GET 失败：原样呈现状态词+错误词面，不冒充空表单。 */
    el.innerHTML = schemeTunableScreenHtml(null, {
      error: String(r.status || 0) + (r.error ? ' · ' + String(r.error) : ''),
    });
    return;
  }
  const data = r.data || {};
  el.innerHTML = schemeTunableScreenHtml(data);
  el.__stBase = (data.values && data.values.taskScheduler) || {}; // diff 快照基准
  void bindSchemeCoverage(ctx, el); // #277 验收 3：覆盖盘点回填
  if (note) {
    const box = el.querySelector('[data-st-note]');
    if (box) { box.hidden = false; box.textContent = note; }
  }
}

async function save(el, ctx) {
  const now = tunableCollectForm(el);
  const base = el.__stBase || {};
  const changes = tunableDiffValues(base, now);
  const noteBox = el.querySelector('[data-st-note]');
  if (!Object.keys(changes).length) {
    if (noteBox) { noteBox.hidden = false; noteBox.textContent = tr('无变更字段——未发送请求'); }
    return;
  }
  if (noteBox) { noteBox.hidden = false; noteBox.textContent = tr('正在保存（') + Object.keys(changes).join(', ') + tr('）…'); }
  /* 写请求主体（#290 后端词形）：values.taskScheduler 只带变更叶子；fieldManager/reasonRef
   * 留痕词形固定 console:scheme-tunable / issue#290。 */
  /* #277 验收 4：design 先行回执随请求上行（未勾选=false——后端 409 design-first 原样呈现）。 */
  const ackBox = el.querySelector('[data-st-designack]');
  const designAck = !!(ackBox && ackBox.checked);
  const r = await ctx.api.request('v1/scheme/tunable', {
    method: 'POST',
    body: { values: { taskScheduler: changes }, fieldManager: 'console:scheme-tunable', reasonRef: 'issue#290', designAck },
  });
  if (!el.isConnected) return;
  if (!r.ok) {
    /* 405 只读 / 400 校验失败 / 409 design-first：错误词面原样呈现，不静默。 */
    let msg = tr('保存失败（') + String(r.status) + '）: ' + String(r.error || '');
    if (r.status === 409 && r.data && r.data.reason === 'design-first') {
      const dd = (r.data.designDoc && (r.data.designDoc.repo + '/' + r.data.designDoc.path)) || 'core_design/concepts/scheme.md';
      msg = tr('design 先行：scheme 字段改动默认必须先触发改设计文档——') +
        ' #/designdoc/' + encodeURIComponent(dd.split('/')[0]) + '/' + encodeURIComponent(dd.split('/').slice(1).join('/')) + '/edit' +
        tr(' 落文档后勾选确认重放。');
    }
    if (noteBox) { noteBox.hidden = false; noteBox.textContent = msg; }
    toast(esc(msg), 'error');
    return;
  }
  const d = r.data || {};
  const msg = tr('已应用 ') + String(d.appliedCount != null ? d.appliedCount : '') + tr(' 个字段 · 备份 ') +
    String(d.backup || '') + ' · ' + String(d.note || tr('下一拍生效零重启'));
  await paint(el, ctx, msg);
}
