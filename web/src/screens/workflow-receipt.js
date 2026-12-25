import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { renderMarkdown } from '../render/md.js';

// Only a whole JSON value is a structured result. A routing annotation in the
// text is never evidence of a transition or of a successful verification.
export function receiptData(value) {
  if (value && typeof value === 'object') return value;
  if (typeof value !== 'string') return null;
  const text = value.trim().replace(/\s*\[decision:[\w.-]+\]$/i, '').trim();
  const json = /^~~~(?:json)?\s*\n([\s\S]+)\n~~~$/i.exec(text)?.[1] ||
    /^\x60{3}(?:json)?\s*\n([\s\S]+)\n\x60{3}$/i.exec(text)?.[1] || text;
  if (!/^[{[]/.test(json)) return null;
  try { return JSON.parse(json); } catch { return null; }
}

const labels = new Map(Object.entries({
  host: '主机', namespace: '命名空间', repository: '代码仓库', branch: '分支', version: '版本',
  previous: '上一版本', commit: '提交', projectId: '项目 ID', run: '运行编号', plan: '变更计划',
  namespaceUIDs: '命名空间 UID', pins: '依赖版本', status: '状态', result: '结果', reason: '原因',
  message: '消息', error: '错误', summary: '摘要', exitCode: '退出码',
  filesTouched: '变更文件', decision: '决策', sessionId: '会话 ID', build: '构建',
}));
const labelOf = key => labels.has(key) ? tr(labels.get(key)) : key;

export function receiptBrief(data) {
  if (Array.isArray(data)) return tr('返回记录') + ' · ' + data.length;
  for (const key of ['error', 'reason', 'message', 'summary']) {
    if (typeof data[key] === 'string' && data[key].trim() && !receiptData(data[key])) return data[key];
  }
  const entries = Object.keys(data);
  return tr('返回字段') + ' · ' + entries.length + (entries.length ? '  ·  ' +
    entries.slice(0, 3).map(labelOf).join(' / ') + (entries.length > 3 ? ' …' : '') : '');
}

function fieldValue(value, id) {
  if (value && typeof value === 'object') {
    const count = Object.keys(value).length;
    return '<details data-run-section="' + esc(id) + '"><summary>' + count + ' ' + esc(tr('项')) +
      '</summary><pre class="mono run-raw-text">' + esc(JSON.stringify(value, null, 2)) + '</pre></details>';
  }
  const text = String(value);
  if (/^[a-f0-9]{32,}$/i.test(text) || text.length > 80) {
    return '<details data-run-section="' + esc(id) + '"><summary title="' + esc(text) + '">' +
      esc(trunc(text, text.length > 80 ? 50 : 12)) + '</summary><code>' + esc(text) + '</code></details>';
  }
  return '<span>' + esc(text === '' ? '""' : text) + '</span>';
}

export function receiptFields(data, key) {
  const entries = Object.entries(data);
  if (!entries.length || Array.isArray(data)) return '<p>' + esc(receiptBrief(data)) + '</p>';
  const preferred = ['error', 'reason', 'message', 'summary', 'verified', 'repository', 'branch', 'host',
    'namespace', 'version', 'previous', 'run', 'projectId'];
  const rank = ([k]) => preferred.includes(k) ? preferred.indexOf(k) : preferred.length;
  entries.sort((a, b) => rank(a) - rank(b));
  const fields = rows => '<dl class="run-facts">' + rows.map(([k, v]) =>
    '<div><dt title="' + esc(k) + '">' + esc(labelOf(k)) + '</dt><dd>' +
    fieldValue(v, key + '-field-' + k) + '</dd></div>').join('') + '</dl>';
  return fields(entries.slice(0, 6)) + (entries.length > 6
    ? '<details class="run-more-fields" data-run-section="' + esc(key) + '-more"><summary>' +
      esc(tr('其他字段')) + ' · ' + (entries.length - 6) + '</summary>' + fields(entries.slice(6, 32)) +
      (entries.length > 32 ? '<small>' + esc(tr('其余字段见原始数据')) + '</small>' : '') + '</details>' : '');
}

export function resultHtml(value, key) {
  const data = receiptData(value);
  if (data) return receiptFields(data, key);
  if (typeof value !== 'string' || !value.trim()) return '';
  const prose = value.replace(/\s*\[decision:[\w.-]+\]\s*$/i, '').trim();
  if (!prose) return '';
  if (/^[{[]/.test(prose) && prose.length > 180) {
    return '<details data-run-section="' + esc(key) + '-text"><summary>' + esc(tr('查看输出原文')) +
      '</summary><pre class="mono run-raw-text">' + esc(value) + '</pre></details>';
  }
  return '<div class="chat-md run-prose">' + renderMarkdown(prose) + '</div>';
}

export function renderAssistant(text) {
  const data = receiptData(text);
  if (!data) return '';
  return '<details class="sesslog-disclosure run-assistant-output"><summary>' + esc(tr('结构化输出')) +
    ' · ' + Object.keys(data).length + ' ' + esc(tr('项')) +
    '</summary><pre class="mono run-raw-text">' + esc(text) + '</pre></details>';
}
