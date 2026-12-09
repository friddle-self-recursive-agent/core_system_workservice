/* editor-detail.js —— #134 对象页 scheme 分节细节编辑（modal 内的紧凑表单）。
 * 纯函数 + HTML 构造，零 DOM：node 单测直测；一切动态值 esc 后入 HTML（零原文直插）。
 * 口径：默认首屏=纯文本 textarea 全文（editor raw 视图）；「编辑」才进 modal 按顶层键分节，
 * 每行 label 与 input 同行（不堆叠长卡），保存=写回工作副本→草稿→Apply（校验/乐观锁照走）。 */

import yaml from 'js-yaml';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { dumpYaml } from '../render/md.js';

/** scheme 行数（首屏「共 N 行」投影——与 yamlTextView 同口径）。 */
export function schemeLineCount(content) {
  const s = String(content == null ? '' : content);
  return s ? s.split('\n').length : 0;
}

/** YAML → 映射对象（失败/非映射=null——诚实空态，不装假）。 */
export function parseScheme(content) {
  try {
    const v = yaml.load(String(content == null ? '' : content));
    return v && typeof v === 'object' && !Array.isArray(v) ? v : null;
  } catch { return null; }
}

/** 标量 → 输入文本（bool/number/null 归一为字符串；null=空）。 */
function scalarText(v) {
  return v == null ? '' : String(v);
}

/** 一节的紧凑行：标量=同行单值输入；对象/数组=同行 YAML 文本域（分节不堆叠长卡）。 */
export function schemeEditSections(content) {
  const tree = parseScheme(content);
  if (!tree) return [];
  return Object.keys(tree).map((top) => {
    const v = tree[top];
    const rows = [];
    if (v && typeof v === 'object' && !Array.isArray(v)) {
      Object.keys(v).forEach((k) => {
        const child = v[k];
        rows.push(child && typeof child === 'object'
          ? { path: top + '.' + k, label: k, value: dumpYaml(child), multiline: true }
          : { path: top + '.' + k, label: k, value: scalarText(child), multiline: false });
      });
    }
    if (!rows.length) {
      rows.push(Array.isArray(v)
        ? { path: top, label: top, value: dumpYaml(v), multiline: true }
        : { path: top, label: top, value: scalarText(v), multiline: false });
    }
    return { title: top, path: top, rows };
  });
}

/** 分节表单 HTML（label 与 input 同行；一切值 esc；data-scheme-path=写回路径）。 */
export function schemeEditHtml(content) {
  const sections = schemeEditSections(content);
  if (!sections.length) {
    return '<div class="small faint">' + esc(tr('没有可编辑的结构化字段（原文不可解析为对象）。')) + '</div>';
  }
  return '<div class="scheme-edit">' + sections.map((s) =>
    '<div class="scheme-sec"><div class="scheme-sec-h">' + esc(s.title) + '</div>' +
    '<div class="scheme-sec-b">' + s.rows.map((r) =>
      '<label class="scheme-row"><span class="scheme-k">' + esc(r.label) + '</span>' +
      (r.multiline
        ? '<textarea class="inp mono scheme-v" data-scheme-path="' + esc(r.path) +
          '" data-scheme-multiline="1" rows="3" spellcheck="false">' + esc(r.value) + '</textarea>'
        : '<input class="inp scheme-v" data-scheme-path="' + esc(r.path) +
          '" value="' + esc(r.value) + '" spellcheck="false">') +
      '</label>').join('') + '</div></div>').join('') + '</div>';
}

/** 标量输入文本 → 值（JSON 字面量还原 bool/number/null，其余=原字符串）。 */
function parseScalar(s) {
  if (s === '') return '';
  try { return JSON.parse(s); } catch { return s; }
}

function setPath(obj, parts, value) {
  let cur = obj;
  for (let i = 0; i < parts.length - 1; i++) {
    const k = parts[i];
    if (!cur[k] || typeof cur[k] !== 'object') cur[k] = {};
    cur = cur[k];
  }
  cur[parts[parts.length - 1]] = value;
}

/** 写回编辑值 → 新 YAML（解析失败/无编辑=原样返回；单个文本域 YAML 解析失败=跳过该字段不冒充）。
 * edits: { 'metadata.name': {value, multiline}, 'spec.phases': {...} }。 */
export function schemeApplyEdits(content, edits) {
  const tree = parseScheme(content);
  if (!tree || !edits || !Object.keys(edits).length) return content;
  Object.keys(edits).forEach((path) => {
    const e = edits[path];
    if (!e || typeof e.value !== 'string' || !path) return;
    let v;
    if (e.multiline) {
      try { v = yaml.load(e.value); } catch { return; } // 坏 YAML 不回写该字段
    } else {
      v = parseScalar(e.value);
    }
    setPath(tree, path.split('.'), v);
  });
  return dumpYaml(tree) || content;
}
