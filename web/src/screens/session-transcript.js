import { esc, safeHref } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { mdCodeBlock, renderMarkdown } from '../render/md.js';
import { jsonOutputHtml } from '../render/json-output.js';
import { CTXPACK_HEADER_RE, SESSION_RAW_PROMPT_RE, ctxAnchorRoute, ctxPackBannerHtml } from './session-log-ctxpack.js';
import { messageFilesHtml } from './chat-files.js';

const normalize = (value) => String(value || '').replace(/\r\n?/g, '\n').trim();

function markedLines(content) {
  let fence = '';
  return content.split('\n').map((line) => {
    const opener = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(line);
    const fenced = Boolean(fence || opener);
    if (fence) {
      if (opener && opener[1][0] === fence[0] && opener[1].length >= fence.length && !opener[2].trim()) {
        fence = '';
      }
    } else if (opener) {
      fence = opener[1];
    }
    return { line, fenced };
  });
}

function speaker(line, format) {
  switch (format) {
    case 'bare': return /^(User|Assistant|Tool|System)[ \t]*$/.exec(line);
    case 'bracket': return /^【(user|assistant|system|tool)】[ \t]*$/.exec(line);
    default: return /^(user|assistant|tool|result|system)[ \t]*:[ \t]*(.*)$/i.exec(line);
  }
}

function assistantTurn(content, format) {
  const text = [];
  const reasoning = [];
  const tools = [];
  for (const { line, fenced } of markedLines(content)) {
    // These conventions belong to the archived bracket/prefix formats.
    const simple = fenced || format === 'bare' ? '' : line.trim();
    if (simple.startsWith('（思考）')) {
      reasoning.push(simple.slice('（思考）'.length).trim());
    } else if (simple.startsWith('⚙ ')) {
      const [, name, args] = /^⚙\s+(\S+)(?:\s+(.*))?$/.exec(simple) || [];
      if (name) tools.push({ name, args: args || '' });
    } else {
      text.push(line);
    }
  }
  return { role: 'assistant', text: text.join('\n').trim(), reasoning: reasoning.join('\n'), tools };
}

function readTranscript(src, prompt) {
  const meta = /^<!--\s*([\w-]+ session [^\r\n]*?)\s*-->\s*/.exec(src);
  const text = meta ? src.slice(meta[0].length) : src;
  const bare = /^User[ \t]*(?:\n|$)/.test(text);
  // The exact archived prompt disambiguates standalone role titles inside that prompt.
  const afterHeader = text.slice(text.indexOf('\n') + 1);
  const promptEnd = bare && prompt && (afterHeader === prompt || afterHeader.startsWith(prompt + '\n\n'))
    ? prompt.split('\n').length : 0;
  const lines = promptEnd
    ? markedLines(text.split('\n').slice(0, promptEnd + 1).join('\n'))
      .concat(markedLines(afterHeader.slice(prompt.length).replace(/^\n/, '')))
    : markedLines(text);
  let format = bare ? 'bare' : '';
  let current = null;
  const preface = [];
  const turns = [];
  function finish() {
    const content = current?.lines.join('\n').trim();
    if (content) turns.push(current.role === 'assistant'
      ? assistantTurn(content, format) : { role: current.role, text: content });
  }
  for (const [index, { line, fenced }] of lines.entries()) {
    let match;
    if (!fenced && (!bare || index === 0 || (index > promptEnd && !lines[index - 1].line.trim()))) {
      if (!format) {
        if (speaker(line, 'bracket')) format = 'bracket';
        else if (speaker(line, 'prefix')) format = 'prefix';
      }
      if (format) match = speaker(line, format);
    }
    if (match) {
      finish();
      const role = match[1].toLowerCase();
      current = { role: role === 'result' ? 'tool' : role, lines: match[2] ? [match[2]] : [] };
    } else if (current) {
      current.lines.push(line);
    } else {
      preface.push(line);
    }
  }
  finish();
  const prefaceText = preface.join('\n').trim();
  if (turns.length && prefaceText) turns.unshift({ role: 'output', text: prefaceText });
  return { turns, sessionMeta: meta?.[1].trim() || '' };
}

function jsonOf(content) {
  if (!content.startsWith('{') && !content.startsWith('[')) return null;
  try { return JSON.parse(content); } catch { return null; }
}

function userTurn(turn) {
  const text = turn.text;
  if (SESSION_RAW_PROMPT_RE.test(text)) {
    return { ...turn, text: '', ctxPack: true, contextText: text };
  }
  const rows = markedLines(text);
  const contextIndex = rows.findIndex(({ line, fenced }) =>
    !fenced && line.startsWith('【装配上下文') && CTXPACK_HEADER_RE.test(line));
  const message = contextIndex < 0 ? rows : rows.slice(0, contextIndex);
  let prompt = message.map(({ line }) => line).join('\n').trim();
  let workflowContext = '';
  const inputIndex = message.findIndex(({ line, fenced }) => !fenced && line.trim() === 'Workflow context (JSON):');
  if (inputIndex >= 0) {
    const data = jsonOf(message.slice(inputIndex + 1).map(({ line }) => line).join('\n').trim());
    if (typeof data?.workflow === 'string' && typeof data.node === 'string') {
      workflowContext = JSON.stringify(data, null, 2);
      prompt = message.slice(0, inputIndex).map(({ line }) => line).join('\n').trim();
    }
  }

  return {
    ...turn, text: prompt,
    ...(workflowContext ? { workflowContext } : {}),
    ...(contextIndex >= 0 ? { ctxPack: true, contextText: rows.slice(contextIndex).map(({ line }) => line).join('\n') } : {}),
  };
}

export function parseSessionTurns(model) {
  const m = model || {};
  const prompt = normalize(m.prompt);
  const transcript = normalize(m.transcript);
  const raw = normalize(m.raw);
  const { turns, sessionMeta } = readTranscript(transcript || raw, prompt);
  if (!turns.length && (transcript || raw)) {
    turns.push({ role: transcript ? 'assistant' : 'output', text: transcript || raw });
  }
  if (prompt) {
    const first = turns.find(({ role }) => role === 'user');
    // Some older YAML scalars stored only the text preceding an inline comment.
    if (!first || !(first.text === prompt || first.text.startsWith(prompt + '\n') || first.text.startsWith(prompt + ' #'))) {
      turns.unshift({ role: 'user', text: prompt });
    }
  }
  if (turns.length) {
    return { turns: turns.map((turn) => turn.role === 'user' ? userTurn(turn) : turn),
      uncaptured: false, uncapturedReason: '', sessionMeta };
  }
  // 2026-12-17 用户实证（run761「会话输入」未捕获正文）：briefing 留档（spec.briefing/
  // contextPackText，#353）无 prompt/transcript 形态——结构化字段转轮次呈现，不再「未捕获」。
  const briefing = m.briefing && typeof m.briefing === 'object' ? m.briefing : null;
  if (briefing) {
    const bTurns = [];
    if (normalize(briefing.identity)) bTurns.push({ role: 'system', text: '【身份】\n' + briefing.identity });
    if (normalize(briefing.issue)) bTurns.push({ role: 'user', text: normalize(briefing.issue) });
    if (normalize(briefing.job)) bTurns.push({ role: 'user', text: '【任务】\n' + briefing.job });
    if (normalize(briefing.prompt)) bTurns.push({ role: 'user', text: normalize(briefing.prompt) });
    const cp = normalize(m.contextPackText);
    if (cp) bTurns.push({ role: 'output', text: cp });
    if (bTurns.length) {
      return { turns: bTurns, uncaptured: false, uncapturedReason: '', sessionMeta };
    }
  }
  const sid = String(m.sessionId || '').trim();
  const reason = sid.startsWith('pid:')
    ? tr('transcript 未捕获（原因：会话锚 ') + sid + tr(' 仅记录进程元数据，未捕获对话正文）')
    : tr('transcript 未捕获（原因：未记录会话正文内容）');
  return { turns: [], uncaptured: true, uncapturedReason: m.transcriptNote || reason, sessionMeta };
}

function bodyHtml(text) {
  if (!text) return '';
  const json = jsonOf(text);
  if (json) return mdCodeBlock(JSON.stringify(json, null, 2), 'JSON');
  if (/^(?:---\s*\n)?apiVersion:[^\n]+\nkind:/.test(text)) return mdCodeBlock(text, 'YAML');
  if (/^(?:diff --git |--- [^\n]+\n\+\+\+ )/.test(text)) return mdCodeBlock(text, 'Diff');
  const resolveLink = (href, kind) => {
    const safe = safeHref(href);
    if (safe) return safe;
    const route = kind === 'link' ? ctxAnchorRoute(href) : '';
    return route ? '#/' + route : '';
  };
  return '<div class="chat-md sesslog-md">' + renderMarkdown(text, resolveLink, { codeBlocks: true }) + '</div>';
}

function disclosure(label, html, className = '') {
  return '<details class="sesslog-disclosure ' + className + '"><summary>' + esc(label) +
    '</summary><div class="sesslog-disclosure-body">' + html + '</div></details>';
}

function turnHtml(turn, idx, renderAssistant) {
  const { role } = turn;
  const speaker = { user: '用户', assistant: '助手', tool: '工具输出', system: '系统消息', output: '会话输出' };
  const label = tr(turn.workflowContext ? '工作流指令' : turn.ctxPack && !turn.text ? '装配上下文' : speaker[role]);
  let body = '';
  if (turn.reasoning) body += disclosure(tr('思考过程'), bodyHtml(turn.reasoning));
  if (turn.tools?.length) {
    const tools = turn.tools.map(({ name, args }) => '<div class="sesslog-tool-row">' +
      '<strong>' + esc(name) + '</strong>' + (args ? '<pre class="sesslog-pre">' + esc(args) + '</pre>' : '') + '</div>').join('');
    body += disclosure(tr('工具调用（') + turn.tools.length + tr('）'), tools);
  }
  if (turn.text) {
    const content = (role === 'assistant' && (renderAssistant?.(turn.text, idx) ||
      jsonOutputHtml(turn.text, bodyHtml))) || bodyHtml(turn.text);
    if (role === 'tool' || role === 'system' || role === 'output') {
      body += disclosure(label, role === 'tool' || role === 'output' ? '<pre class="sesslog-pre">' + esc(turn.text) + '</pre>' : content);
    } else {
      body += role === 'user' ? '<div class="chat-bubble">' + content + '</div>' : content;
    }
  }
  if (turn.workflowContext) body += disclosure(tr('工作流上下文'), mdCodeBlock(turn.workflowContext, 'JSON'), 'sesslog-workflow-context');
  if (turn.ctxPack) body += ctxPackBannerHtml({ text: turn.contextText });

  return '<article class="sesslog-turn sesslog-role-' + esc(role) + '" data-sesslog-turn="' + idx +
    '" data-role="' + esc(role) + '" aria-label="' + esc(label) + '">' +
    (role === 'user' || role === 'assistant' ? '<header class="sesslog-turn-h">' + esc(label) + '</header>' : '') +
    '<div class="sesslog-turn-b">' + body + '</div></article>';
}

export function sessionLogTurnsHtml(parsed, model, { renderAssistant } = {}) {
  const p = parsed || { uncaptured: true };
  const m = model || {};
  const attachments = messageFilesHtml(m.attachments);
  if (p.uncaptured) {
    return '<div class="sesslog-uncaptured" data-sesslog-uncaptured>' +
      '<div class="sesslog-uncap-title">' + esc(tr('未捕获正文')) + '</div>' +
      '<div class="sesslog-uncap-reason">' + esc(p.uncapturedReason || tr('transcript 未捕获')) + '</div>' +
      (m.sessionId ? '<div class="small faint mono">' + esc(tr('会话锚：') + m.sessionId) + '</div>' : '') +
      (m.sourcePath ? '<div class="small faint mono">' + esc(tr('来源路径：') + m.sourcePath) + '</div>' : '') +
      '</div>' + attachments;
  }

  const note = m.transcriptNote
    ? '<p class="sesslog-partial-note small faint" data-sesslog-partial-note>' + esc(m.transcriptNote) + '</p>' : '';
  const meta = p.sessionMeta
    ? disclosure(tr('会话来源'), '<pre class="sesslog-pre">' + esc(p.sessionMeta) + '</pre>') : '';
  return '<div class="sesslog-turns" data-sesslog-turns>' + p.turns.map((turn, idx) => turnHtml(turn, idx, renderAssistant)).join('') + attachments + note + meta + '</div>';
}
