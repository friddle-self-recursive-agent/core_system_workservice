import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { mdCodeBlock } from './md.js';

// A decision line is part of the transcript, never part of the JSON or proof of a transition.
export function jsonOutput(text, allowProse = false) {
  if (typeof text !== 'string') return null;
  const body = text.trim();
  const decision = /\[decision:[\w.-]+\]$/i.exec(body)?.[0] || '';
  const content = decision ? body.slice(0, -decision.length).trimEnd() : body;
  const fence = /^(```|~~~)(?:json)?[ \t]*\r?\n([\s\S]*)\r?\n\1$/i.exec(content);
  let json = fence ? fence[2].trim() : content;
  let before = '', after = '';
  // Only split out a standalone block for display. Leave examples inside other
  // Markdown fences, inline links and incomplete streaming replies alone.
  if (allowProse && !fence && !/^ {0,3}(?:```|~~~)/m.test(content)) {
    const start = content.search(/^[ \t]*(?:\{(?=\s*["}])|\[(?=\s*(?:["{\[\]0-9-]|true|false|null)))/m);
    if (start < 0) return null;
    const block = content.slice(start).trimStart();
    const end = block.lastIndexOf(block[0] === '{' ? '}' : ']') + 1;
    if (!end || !/^[ \t]*(?:\r?\n|$)/.test(block.slice(end))) return null;
    before = content.slice(0, start).trimEnd();
    json = block.slice(0, end);
    after = block.slice(end).trimStart();
  }
  if (!/^[{[]/.test(json)) return null;
  try { return { data: JSON.parse(json), json, before, after, decision }; }
  catch { return null; }
}

// Keep the source if a JS round trip changes tokens (e.g. large IDs or duplicate keys).
function formattedJson(json, data) {
  const compact = s => s.replace(/"(?:[^"\\]|\\.)*"|\s+/g, part => part[0] === '"' ? part : '');
  try {
    const pretty = JSON.stringify(data, null, 2);
    return json === pretty || compact(json) === compact(pretty) ? pretty : json;
  } catch { return json; }
}

export function jsonOutputHtml(text, renderProse, collapse = false) {
  const output = jsonOutput(text, !!renderProse);
  if (!output) return '';
  const { data, json, before, after, decision } = output;
  const pretty = formattedJson(json, data);
  let html = mdCodeBlock(pretty, 'JSON');
  const summary = typeof data.summary === 'string' ? data.summary.trim() : '';
  const marker = decision ? '<code class="small">' + esc(decision) + '</code>' : '';
  if (collapse || summary || pretty.length > 600) {
    const label = tr('结构化输出') + ' · ' + Object.keys(data).length + ' ' + tr('项');
    html = '<details class="sesslog-disclosure run-assistant-output"><summary>' + esc(label) +
      (marker ? ' ' + marker : '') +
      (summary ? '<span class="json-output-summary">' + esc(trunc(summary, 150)) + '</span>' : '') +
      '</summary>' + html + '</details>';
  } else {
    html += marker;
  }
  return (before ? renderProse(before) : '') + html + (after ? renderProse(after) : '');
}
