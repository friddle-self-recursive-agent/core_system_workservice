/* session-log-view.js —— #333 SessionLog raw 会话页重构与「会话」维度清单。
 *
 * 用户六点裁决（2026-12-07，28477 走查）：
 *   1. 会话正文（prompt/回复/工具循环）按对话轮次渲染；metadata/run/node 折叠为页头徽章；
 *      pid 锚无正文的显式「未捕获正文」态（对齐 #331/#312 词形，不渲染 YAML）；
 *   2. 去文档编辑结构——无「正文/原文」双 tab、无右侧三面板（草稿/历史/AI 修文档）；
 *      保留：页头（run/workflow/node/phase 可点跳 run）、会话正文、ref 关联区；
 *   3. raw/已结束会话默认只读禁 AI 修改、不渲染 Apply 面板；显式解锁须填审计原因留痕；
 *   4. 默认视图=格式化会话视图；scheme YAML 收进底部「原始数据」折叠块（不作首屏）；
 *   5. SessionLog raw 从文档库/对象维度分离，统一归入「会话」入口（#/chatlist），支持按 run/节点过滤；
 *   6. 消费落稿时写入的结构化 spec.refs（run/workflow/node/phase/involved/issue/commits/docs）
 *      渲染格式化关联区，点击跳 run/doc/issue，不再从文件名猜 run 号。
 *
 * 纯函数零 DOM（node --test 直测）；所有动态文本经 esc 或 renderMarkdown 消毒。 */

import { esc, trunc, relAge, safeHref } from '../core/format.js';
import { chip, chipGo, emptyBox, kindBadge, docRoute, objRoute } from '../render/chips.js';
import { renderMarkdown, loadYaml } from '../render/md.js';
import { t as tr } from '../core/i18n.js';
import { htmlModal } from './modal.js';
/* #359 装配上下文折叠与锚词形链接化原语（R-ENG-7 拆分——依赖单向：本模块 ← session-log-ctxpack）。 */
import {
  firstUserTurnOf,
  ctxPackBannerHtml,
  anchorRowHtml,
  objRouteFromInvolved,
  primeDesignDocIndex,
  designDocIndexReady,
} from './session-log-ctxpack.js';
/* #359 ④ re-export：锚测/同族模块经本门面取词形（session-log-view 仍是 SessionLog 页唯一入口）。 */
export { estimateTokens, primeDesignDocIndex } from './session-log-ctxpack.js';

const TERMINAL_STATUSES = new Set(['completed', 'ended', 'failed', 'done', 'converged', 'canceled', 'error']);
const ACTIVE_STATUSES = new Set(['running', 'active', 'in_progress', 'dispatched']);

/** 判定对象是否为 raw SessionLog（用于从文档库/对象列表分离并归入「会话」维度，#333 ⑤）。 */
export function isRawSessionLogObject(o) {
  if (!o || typeof o !== 'object') return false;
  if (String(o.kind || '') !== 'SessionLog') return false;
  return true;
}

/** 判定 SessionLog 是否已处于终态（completed/ended/failed 等——默认只读禁 AI 修改，#333 ③）。 */
export function isTerminalSessionStatus(status, capturedAt) {
  const s = String(status || '').trim().toLowerCase();
  if (ACTIVE_STATUSES.has(s)) return false;
  if (TERMINAL_STATUSES.has(s)) return true;
  // 历史 raw SessionLog 在会话退出后才落稿，缺 status 但有 capturedAt（或已落库）均按已结束只读处理。
  return true;
}

/** 从 Repository/<scope>/<repo>#<n> 派生 issue 锚（结构化 involved 推导，不猜文件名）。 */
export function issueFromInvolved(involved) {
  const m = /^Repository\/[^/]+\/([^#\s]+)#(\d+)$/.exec(String(involved || '').trim());
  if (!m) return null;
  return { repo: m[1], number: Number(m[2]), key: m[2], url: '' };
}

function normalizeIssueRef(raw, involved) {
  if (raw && typeof raw === 'object') {
    const repo = String(raw.repo || '').trim();
    const num = Number(raw.number) || 0;
    const key = String(raw.key || (num > 0 ? String(num) : '')).trim();
    const url = String(raw.url || '').trim();
    if (repo || num > 0 || key) return { repo, number: num, key, url };
  }
  return issueFromInvolved(involved);
}

function normalizeCommitRef(c) {
  if (!c || typeof c !== 'object') return null;
  const sha = String(c.sha || '').trim();
  if (!sha) return null;
  const short = String(c.short || sha.slice(0, 7)).trim();
  return {
    sha,
    short,
    repo: String(c.repo || '').trim(),
    branch: String(c.branch || '').trim(),
    message: String(c.message || '').trim(),
    url: String(c.url || '').trim(),
    files: Array.isArray(c.files) ? c.files.map((x) => String(x || '').trim()).filter(Boolean) : [],
  };
}

function normalizeDocRef(d) {
  if (!d || typeof d !== 'object') return null;
  const kind = String(d.kind || '').trim();
  const name = String(d.name || '').trim();
  if (!kind || !name) return null;
  return {
    kind,
    scope: String(d.scope || 'global').trim() || 'global',
    name,
    role: String(d.role || '').trim(),
  };
}

/** 解析 SessionLog YAML 正文为结构化视图模型（纯函数；绝不从文件名猜 run 号）。 */
export function parseSessionLog(yamlText, ref) {
  const r = ref && typeof ref === 'object' ? ref : {};
  const parsed = loadYaml(String(yamlText || ''));
  const doc = parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : {};
  const meta = doc.metadata && typeof doc.metadata === 'object' ? doc.metadata : {};
  const spec = doc.spec && typeof doc.spec === 'object' ? doc.spec : {};
  const rawRefs = spec.refs && typeof spec.refs === 'object' && !Array.isArray(spec.refs) ? spec.refs : null;

  const runNum = Number(rawRefs && rawRefs.run != null ? rawRefs.run : spec.run) || 0;
  const workflow = String((rawRefs && rawRefs.workflow) || spec.workflow || '').trim();
  const node = String((rawRefs && rawRefs.node) || spec.node || '').trim();
  const phase = String((rawRefs && rawRefs.phase) || spec.phase || '').trim();
  const involved = String((rawRefs && rawRefs.involved) || spec.involved || '').trim();
  const sessionId = String(spec.sessionId || '').trim();
  const capturedAt = String(spec.capturedAt || '').trim();
  const status = String(spec.status || (doc.status && doc.status.phase) || '').trim();
  const terminal = isTerminalSessionStatus(status, capturedAt);

  const commits = Array.isArray(rawRefs && rawRefs.commits)
    ? rawRefs.commits.map(normalizeCommitRef).filter(Boolean)
    : [];
  const docs = Array.isArray(rawRefs && rawRefs.docs)
    ? rawRefs.docs.map(normalizeDocRef).filter(Boolean)
    : [];
  const issue = normalizeIssueRef(rawRefs && rawRefs.issue, involved);
  const runTitle = String((rawRefs && rawRefs.title) || '').trim(); // #359 run 任务名（落稿随行）

  return {
    ref: {
      kind: 'SessionLog',
      scope: String(r.scope || meta.scope || 'global'),
      name: String(r.name || meta.name || ''),
      rv: Number(r.rv) || 0,
    },
    run: runNum,
    workflow,
    node,
    phase,
    status: status || (terminal ? 'ended' : 'running'),
    terminal,
    sessionId,
    format: String(spec.format || '').trim(),
    capturedAt,
    sourcePath: String(spec.sourcePath || '').trim(),
    promptPath: String(spec.promptPath || '').trim(),
    transcriptPath: String(spec.transcriptPath || '').trim(),
    prompt: String(spec.prompt || ''),
    transcript: String(spec.transcript || ''),
    raw: String(spec.raw || ''),
    transcriptNote: String(spec.transcriptNote || '').trim(),
    hasStructuredRefs: !!rawRefs,
    runTitle,
    refs: { run: runNum, workflow, node, phase, involved, issue, commits, docs, title: runTitle },
  };
}

/** 拆解单段 assistant 正文中的（思考）/⚙ 工具调用/回复文本。 */
function parseAssistantBody(body) {
  const lines = String(body || '').split('\n');
  const reasoning = [];
  const tools = [];
  const text = [];
  for (const ln of lines) {
    const trimmed = ln.trim();
    if (trimmed.startsWith('（思考）')) {
      reasoning.push(trimmed.slice('（思考）'.length).trim());
    } else if (trimmed.startsWith('⚙ ')) {
      const rest = trimmed.slice(2).trim();
      const sp = rest.indexOf(' ');
      if (sp > 0) tools.push({ name: rest.slice(0, sp), args: rest.slice(sp + 1).trim() });
      else tools.push({ name: rest || 'tool', args: '' });
    } else {
      text.push(ln);
    }
  }
  return {
    reasoning: reasoning.join('\n').trim(),
    tools,
    text: text.join('\n').trim(),
  };
}

/** 按【user】/【assistant】标记拆出轮次（#312 extractDshSessionTranscript 同词形）。 */
function parseBracketedTranscript(src) {
  const text = String(src || '');
  let sessionMeta = '';
  const metaMatch = /^<!--\s*dsh session ([^->]+?)\s*-->\s*/.exec(text.trim());
  const cleaned = metaMatch ? text.trim().slice(metaMatch[0].length) : text;
  if (metaMatch) sessionMeta = metaMatch[1].trim();

  const re = /(?:^|\n)【(user|assistant|system|tool)】\s*\n/g;
  const hits = [];
  let m;
  while ((m = re.exec(cleaned)) !== null) {
    hits.push({ role: m[1], start: m.index, bodyStart: m.index + m[0].length });
  }
  if (!hits.length) return { turns: [], sessionMeta };

  const turns = [];
  for (let i = 0; i < hits.length; i++) {
    const end = i + 1 < hits.length ? hits[i + 1].start : cleaned.length;
    const body = cleaned.slice(hits[i].bodyStart, end).trim();
    if (!body) continue;
    const role = hits[i].role;
    if (role === 'assistant') {
      const parts = parseAssistantBody(body);
      turns.push({ role: 'assistant', text: parts.text, reasoning: parts.reasoning, tools: parts.tools });
    } else {
      turns.push({ role, text: body });
    }
  }
  return { turns, sessionMeta };
}

/** 按行首 user:/assistant:/tool:/result: 拆出轮次（文本日志常见词形）。 */
function parsePrefixedRaw(src) {
  const lines = String(src || '').split('\n');
  const turns = [];
  let cur = null;
  const push = () => {
    if (cur && cur.lines.join('\n').trim()) {
      const joined = cur.lines.join('\n').trim();
      if (cur.role === 'assistant') {
        const parts = parseAssistantBody(joined);
        turns.push({ role: 'assistant', text: parts.text, reasoning: parts.reasoning, tools: parts.tools });
      } else {
        turns.push({ role: cur.role, text: joined });
      }
    }
    cur = null;
  };
  const roleRe = /^(user|assistant|tool|result|system)\s*:\s*(.*)$/i;
  let matchedRoles = 0;
  for (const ln of lines) {
    const m = roleRe.exec(ln);
    if (m) {
      matchedRoles++;
      push();
      const rawRole = m[1].toLowerCase();
      const role = rawRole === 'result' ? 'tool' : rawRole;
      cur = { role, lines: m[2] ? [m[2]] : [] };
    } else if (cur) {
      cur.lines.push(ln);
    }
  }
  push();
  return matchedRoles > 0 ? turns : [];
}

/** 从解析后的 SessionLog 模型抽取对话轮次，或显式未捕获态（纯函数，#333 ①）。 */
export function parseSessionTurns(model) {
  const m = model && typeof model === 'object' ? model : {};
  const prompt = String(m.prompt || '').trim();
  const transcript = String(m.transcript || '').trim();
  const raw = String(m.raw || '').trim();

  let turns = [];
  let sessionMeta = '';

  if (transcript) {
    const br = parseBracketedTranscript(transcript);
    sessionMeta = br.sessionMeta;
    turns = br.turns.length ? br.turns : parsePrefixedRaw(transcript);
    if (!turns.length) {
      turns = [{ role: 'assistant', text: transcript, reasoning: '', tools: [] }];
    }
  } else if (raw) {
    const br = parseBracketedTranscript(raw);
    sessionMeta = br.sessionMeta;
    if (br.turns.length) {
      turns = br.turns;
    } else {
      const pref = parsePrefixedRaw(raw);
      turns = pref.length ? pref : [{ role: 'output', label: tr('会话输出'), text: raw }];
    }
  }

  // 首轮 prompt 若未在首条 user 轮中重复出现，前置为首轮指令卡（#359：装配上下文词形
  // 命中=折叠为上下文包条，不再整包直出淹没对话；真实用户输入原样保留）。
  if (prompt) {
    const head = firstUserTurnOf(prompt);
    if (head) {
      const firstUser = turns.find((x) => x.role === 'user');
      const dup = firstUser && (firstUser.text === prompt || firstUser.text.includes(prompt.slice(0, 80)));
      if (!dup) turns = [head].concat(turns);
    }
  }

  if (!turns.length) {
    const sid = String(m.sessionId || '').trim();
    const defaultReason = sid.startsWith('pid:')
      ? tr('transcript 未捕获（原因：会话锚 ') + sid + tr(' 仅记录进程元数据，未捕获对话正文）')
      : tr('transcript 未捕获（原因：未记录会话正文内容）');
    return {
      turns: [],
      uncaptured: true,
      uncapturedReason: m.transcriptNote || defaultReason,
      sessionMeta,
    };
  }

  return {
    turns,
    uncaptured: false,
    uncapturedReason: '',
    sessionMeta,
  };
}

export function sessionLogStatusChipHtml(status) {
  const s = String(status || '').toLowerCase();
  if (s === 'completed' || s === 'done' || s === 'converged') return chip(tr('已完成'), 'ok');
  if (s === 'failed' || s === 'error') return chip(tr('失败'), 'esc');
  if (s === 'running' || s === 'active') return chip(tr('运行中'), 'acc');
  return chip(tr('已结束'), 'mute');
}

/** 渲染格式化会话轮次区（或显式未捕获态，绝不渲染 YAML 首屏，#333 ①④）。 */
export function sessionLogTurnsHtml(parsed, model) {
  const p = parsed || { turns: [], uncaptured: true, uncapturedReason: '' };
  const m = model || {};
  if (p.uncaptured) {
    return '<div class="sesslog-uncaptured" data-sesslog-uncaptured>' +
      '<div class="sesslog-uncap-title">' + esc(tr('未捕获正文')) + '</div>' +
      '<div class="sesslog-uncap-reason">' + esc(p.uncapturedReason || tr('transcript 未捕获')) + '</div>' +
      (m.sessionId ? '<div class="small faint mono" style="margin-top:6px">' + esc(tr('会话锚：') + m.sessionId) + '</div>' : '') +
      (m.sourcePath ? '<div class="small faint mono">' + esc(tr('来源路径：') + m.sourcePath) + '</div>' : '') +
      '</div>';
  }

  const cards = p.turns.map((turn, idx) => {
    const role = String(turn.role || 'assistant');
    const roleLabel = turn.label || (role === 'user' ? tr('用户')
      : role === 'assistant' ? tr('助手')
      : role === 'tool' ? tr('工具')
      : role === 'system' ? tr('系统') : tr('输出'));
    const tone = role === 'user' ? 'acc' : role === 'assistant' ? 'ok' : 'mute';

    let bodyHtml = '';
    if (turn.reasoning) {
      bodyHtml += '<details class="sesslog-thinking"><summary class="small faint">' + esc(tr('思考过程')) + '</summary>' +
        '<div class="sesslog-thinking-body small">' + renderMarkdown(turn.reasoning) + '</div></details>';
    }
    if (turn.ctxPack) {
      // #359：装配上下文块折叠为「上下文包」条（锚词形可点），不再整包直出淹没对话。
      bodyHtml += ctxPackBannerHtml(turn);
    } else if (turn.text) {
      bodyHtml += role === 'output' || role === 'tool'
        ? '<pre class="sesslog-pre mono small">' + esc(turn.text) + '</pre>'
        : '<div class="sesslog-md">' + renderMarkdown(turn.text) + '</div>';
    }
    if (Array.isArray(turn.tools) && turn.tools.length) {
      bodyHtml += '<details class="sesslog-tools"><summary class="small faint">' +
        esc(tr('工具调用（') + turn.tools.length + tr('）')) + '</summary>' +
        '<div class="sesslog-tool-list">' + turn.tools.map((tl) =>
          '<div class="sesslog-tool-row mono small"><span class="chip mute tiny">⚙ ' + esc(tl.name) + '</span>' +
          (tl.args ? ' <span class="faint">' + esc(trunc(tl.args, 320)) + '</span>' : '') + '</div>'
        ).join('') + '</div></details>';
    }

    return '<article class="sesslog-turn sesslog-role-' + esc(role) + '" data-sesslog-turn="' + idx + '" data-role="' + esc(role) + '">' +
      '<header class="sesslog-turn-h"><span class="chip ' + tone + ' tiny">' + esc(roleLabel) + '</span>' +
      '<span class="small faint mono">#' + (idx + 1) + '</span></header>' +
      '<div class="sesslog-turn-b">' + (bodyHtml || '<div class="small faint">（空）</div>') + '</div>' +
      '</article>';
  }).join('');

  // 若仅有首轮 prompt 但回复未捕获，给出显式提示（对齐 #331/#312）。
  const partialNote = (!String(m.transcript || '').trim() && !String(m.raw || '').trim() && m.transcriptNote)
    ? '<div class="sesslog-partial-note small" data-sesslog-partial-note>' + esc(m.transcriptNote) + '</div>'
    : '';

  return '<div class="sesslog-turns" data-sesslog-turns>' +
    (p.sessionMeta ? '<div class="small faint mono" style="margin-bottom:8px">' + esc(p.sessionMeta) + '</div>' : '') +
    cards + partialNote + '</div>';
}

/** 渲染结构化 ref 关联区（点击跳 run/workflow/issue/commit/doc，#333 ⑥）。
 * #359 ②④：锚词形行链接化可点（hover title 全名），截断只影响显示词形；无路由=纯文本不编造。 */
export function sessionLogRefsHtml(model) {
  const m = model || {};
  const refs = m.refs || {};
  const runNum = Number(refs.run) || 0;
  const wf = String(refs.workflow || '').trim();
  const node = String(refs.node || '').trim();
  const phase = String(refs.phase || '').trim();
  const issue = refs.issue || null;
  const commits = Array.isArray(refs.commits) ? refs.commits : [];
  const docs = Array.isArray(refs.docs) ? refs.docs : [];

  const runItems = [];
  if (wf && runNum > 0) {
    runItems.push(chipGo('run #' + runNum, 'wf/' + encodeURIComponent(wf) + '/r/' + runNum, 'acc', true, tr('打开对应运行详情')));
  } else if (runNum > 0) {
    runItems.push(chip('run #' + runNum, 'mute'));
  }
  if (wf) {
    runItems.push(chipGo(wf, 'wf/' + encodeURIComponent(wf), 'mute', true, tr('打开工作流')));
  }
  if (node) runItems.push(chip(tr('节点 ') + node, 'mute'));
  if (phase) runItems.push(chip(tr('相位 ') + phase, 'mute'));

  let issueHtml = '<div class="small faint">' + esc(tr('无关联 issue')) + '</div>';
  if (issue) {
    const label = (issue.repo ? issue.repo + '#' : '#') + String(issue.number || issue.key || '');
    const parts = [];
    if (issue.repo && issue.number > 0) {
      parts.push(chipGo(label, 'issues/' + encodeURIComponent(issue.repo) + '/' + issue.number, 'acc', true, tr('打开议题详情')));
    } else {
      parts.push(chip(label, 'acc'));
    }
    const href = safeHref(issue.url);
    if (href) {
      parts.push('<a class="chip mute tiny" href="' + esc(href) + '" target="_blank" rel="noopener">GitHub ↗</a>');
    }
    issueHtml = '<div class="sesslog-ref-chips">' + parts.join(' ') + '</div>';
  } else if (refs.involved) {
    // #359：involved 词形行链接化（结构化锚→对象工作台），纯文本降级兜底不编造。
    const invGo = objRouteFromInvolved(refs.involved);
    issueHtml = '<div class="sesslog-ref-chips">' + (invGo
      ? chipGo(refs.involved, invGo, 'mute', true, refs.involved)
      : '<span class="small mono">' + esc(refs.involved) + '</span>') + '</div>';
  }

  const commitsHtml = commits.length
    ? commits.map((c) => {
      const href = safeHref(c.url);
      const shaChip = href
        ? '<a class="chip acc tiny mono" href="' + esc(href) + '" target="_blank" rel="noopener">' + esc(c.short) + ' ↗</a>'
        : '<span class="chip acc tiny mono">' + esc(c.short) + '</span>';
      const filesHtml = c.files && c.files.length
        ? '<details class="small" style="margin-top:3px"><summary class="faint">' + esc(tr('改动文件（') + c.files.length + tr('）')) + '</summary>' +
          '<div class="mono small">' + c.files.map((f) => '<div>' + esc(f) + '</div>').join('') + '</div></details>'
        : '';
      return '<div class="sesslog-commit-row" data-sesslog-commit="' + esc(c.sha) + '">' +
        shaChip + (c.branch ? ' <span class="chip mute tiny mono">' + esc(c.branch) + '</span>' : '') +
        (c.message ? '<div class="small" style="margin-top:2px">' + esc(trunc(c.message, 100)) + '</div>' : '') +
        filesHtml + '</div>';
    }).join('')
    : '<div class="small faint">' + esc(tr('暂无关联 commit')) + '</div>';

  const docsHtml = docs.length
    ? '<div class="sesslog-ref-chips">' + docs.map((d) => {
      const label = d.kind + '/' + d.name;
      const route = docRoute(d.kind, d.scope || 'global', d.name);
      // #359：截断只影响显示词形——title 恒出全名，点击路由带全名直达。
      return chipGo(trunc(label, 34), route, 'acc', true, label);
    }).join(' ') + '</div>'
    : '<div class="small faint">' + esc(tr('暂无关联文档')) + '</div>';

  const legacyNote = m.hasStructuredRefs
    ? ''
    : '<div class="small faint" style="margin-top:8px">' + esc(tr('旧版落稿未写入 spec.refs——当前仅展示结构化元数据字段。')) + '</div>';

  return '<section class="card sesslog-refs-card" data-sesslog-refs>' +
    '<div class="card-h"><span class="h-title">' + esc(tr('关联锚（Refs）')) + '</span></div>' +
    '<div class="card-b">' +
    '<div class="sesslog-ref-sec"><div class="panel-h">' + esc(tr('运行与节点')) + '</div>' +
    (runItems.length ? '<div class="sesslog-ref-chips">' + runItems.join(' ') + '</div>' : '<div class="small faint">—</div>') + '</div>' +
    '<div class="sesslog-ref-sec"><div class="panel-h">' + esc(tr('关联议题')) + '</div>' + issueHtml + '</div>' +
    '<div class="sesslog-ref-sec"><div class="panel-h">' + esc(tr('关联 Commit')) + '</div>' + commitsHtml + '</div>' +
    '<div class="sesslog-ref-sec"><div class="panel-h">' + esc(tr('关联文档')) + '</div>' + docsHtml + '</div>' +
    legacyNote +
    '</div></section>';
}

/** 渲染完整 raw SessionLog 格式化页面 HTML（纯函数，#333 ①②③④⑥）。
 * #359 ③：标题带 run 任务名（issue 锚人读名）——优先显式传入的 runTitle（trace 载荷
 * run.title=#339 全链路任务名），缺席由 issue 锚合成「#N <repo>」，都不在=回退既有词形。 */
export function sessionLogViewHtml(model, rawYaml, opts) {
  const m = model || {};
  const o = opts || {};
  const parsed = parseSessionTurns(m);
  const taskTitle = String(o.runTitle || m.runTitle || '').trim();
  const titleWords = [];
  if (m.node) {
    titleWords.push(m.node);
    if (m.run > 0) titleWords.push('run #' + m.run);
  } else if (m.ref && m.ref.name) {
    titleWords.push(m.ref.name);
  } else {
    titleWords.push('SessionLog');
  }
  // 任务名（人读）追加：显式 title 优先，issue 锚合成兜底（repo#N）；去重防同词重复。
  const issueAnchor = m.refs && m.refs.issue && m.refs.issue.repo
    ? m.refs.issue.repo + '#' + String(m.refs.issue.number || m.refs.issue.key || '')
    : '';
  const taskWord = taskTitle || issueAnchor;
  if (taskWord && !titleWords.includes(taskWord)) titleWords.push(taskWord);
  const title = titleWords.join(' · ');

  // 页头锚点徽章（metadata/run/node 折叠为页头徽章；点击跳 run / workflow / headless 会话）。
  const badges = [];
  if (m.workflow && m.run > 0) {
    badges.push(chipGo('run #' + m.run, 'wf/' + encodeURIComponent(m.workflow) + '/r/' + m.run, 'acc', true, tr('跳转到运行详情')));
  } else if (m.run > 0) {
    badges.push(chip('run #' + m.run, 'mute'));
  }
  if (m.workflow) badges.push(chipGo(m.workflow, 'wf/' + encodeURIComponent(m.workflow), 'mute', true, tr('打开工作流')));
  if (m.node) badges.push(chip(m.node, 'mute'));
  if (m.phase) badges.push(chip(m.phase, 'mute'));
  if (m.sessionId) {
    if (/^session[-_]/i.test(m.sessionId)) {
      badges.push(chipGo(m.sessionId, 'headless/' + encodeURIComponent(m.sessionId), 'llm', true, tr('打开执行会话')));
    } else {
      badges.push('<span class="chip mute tiny mono">' + esc(m.sessionId) + '</span>');
    }
  }
  if (m.format) badges.push(chip(m.format, 'mute'));
  if (m.capturedAt) {
    badges.push('<span class="small faint mono" title="' + esc(m.capturedAt) + '">' + esc(relAge(m.capturedAt) || m.capturedAt.slice(0, 19).replace('T', ' ')) + '</span>');
  }

  const unlocked = !!o.unlocked;
  const unlockReason = String(o.unlockReason || '').trim();
  const lockControls = m.terminal
    ? (unlocked
      ? '<span class="chip warn tiny" data-sesslog-unlocked>' + esc(tr('已显式解锁')) + '</span>' +
        '<button type="button" class="btn btn-secondary sm" data-sesslog-relock>' + esc(tr('重新锁定')) + '</button>'
      : '<span class="chip mute tiny" data-sesslog-readonly title="' + esc(tr('已结束的 raw 会话默认只读且禁止 AI 修改')) + '">' + esc(tr('已结束 · 只读（禁 AI 修改）')) + '</span>' +
        '<button type="button" class="btn btn-ghost sm" data-sesslog-unlock>' + esc(tr('显式解锁只读…')) + '</button>')
    : '<span class="chip mute tiny" data-sesslog-readonly>' + esc(tr('raw 会话（禁 AI 修改）')) + '</span>';

  const unlockEditor = unlocked
    ? '<section class="card sesslog-unlock-box" data-sesslog-unlock-editor>' +
      '<div class="card-h"><span class="h-title">' + esc(tr('显式解锁修订（审计留痕）')) + '</span>' +
      '<span class="small faint">' + esc(tr('原因：') + unlockReason) + '</span></div>' +
      '<div class="card-b">' +
      '<textarea class="doc-editor mono small" data-sesslog-edit-ta spellcheck="false">' + esc(String(rawYaml || '')) + '</textarea>' +
      '<div style="display:flex;gap:8px;justify-content:flex-end;margin-top:8px">' +
      '<button type="button" class="btn btn-secondary sm" data-sesslog-relock>' + esc(tr('取消并锁定')) + '</button>' +
      '<button type="button" class="btn btn-primary sm" data-sesslog-audit-save>' + esc(tr('保存修订（写审计留痕）')) + '</button>' +
      '</div></div></section>'
    : '';

  const noticeHtml = o.notice ? '<div class="sesslog-notice small" data-sesslog-notice>' + esc(o.notice) + '</div>' : '';

  return '<div class="view-inner sesslog-screen" data-sesslog-screen>' +
    '<header class="sesslog-head" data-sesslog-head>' +
    '<div class="sesslog-head-top">' +
    '<div class="sesslog-title-row">' +
    '<h1 class="sesslog-title">' + esc(title) + '</h1>' +
    kindBadge('SessionLog') + sessionLogStatusChipHtml(m.status) +
    '</div>' +
    '<div class="sesslog-actions">' +
    chipGo('← ' + tr('会话列表'), 'chatlist', 'mute', false, tr('回到会话入口')) +
    lockControls +
    '</div></div>' +
    '<div class="sesslog-meta-badges" data-sesslog-badges>' + badges.join(' ') + '</div>' +
    '</header>' +
    noticeHtml +
    unlockEditor +
    '<div class="sesslog-grid">' +
    '<main class="sesslog-main" data-sesslog-body>' + sessionLogTurnsHtml(parsed, m) + '</main>' +
    '<aside class="sesslog-aside">' + sessionLogRefsHtml(m) + '</aside>' +
    '</div>' +
    '<details class="sesslog-raw-details" data-sesslog-raw-yaml>' +
    '<summary class="small faint">' + esc(tr('原始数据（调试用 YAML）')) + '</summary>' +
    '<pre class="sesslog-yaml-pre mono small">' + esc(String(rawYaml || '')) + '</pre>' +
    '</details>' +
    '</div>';
}

/* ---------- DOM 挂载：SessionLog 详情屏与显式解锁审计 ---------- */

const UNLOCK_STATE = new Map(); // key → { unlocked, reason }

function openUnlockAuditModal(keyStr, onUnlock) {
  const node = document.createElement('div');
  node.innerHTML = '<div class="small" style="margin-bottom:8px">' +
    esc(tr('已结束的 raw 会话默认只读且禁止 AI 修改。如需手工修正历史记录，请填写审计原因（将随保存请求记入 reasonRef 留痕）：')) +
    '</div>' +
    '<input class="inp" data-unlock-reason placeholder="' + esc(tr('必填：填写解锁修改的审计原因…')) + '" style="width:100%;margin-bottom:8px">' +
    '<div class="small" data-unlock-err style="color:var(--err,#c33);min-height:18px"></div>' +
    '<div style="display:flex;gap:8px;justify-content:flex-end;margin-top:8px">' +
    '<button type="button" class="btn btn-secondary sm" data-unlock-cancel>' + esc(tr('取消')) + '</button>' +
    '<button type="button" class="btn btn-primary sm" data-unlock-confirm>' + esc(tr('确认解锁（审计留痕）')) + '</button>' +
    '</div>';
  const holder = document.createElement('div');
  const close = () => {
    const m = node.closest('.chat-modal');
    const x = m && m.querySelector('[data-cc-modal-x]');
    if (x) x.click();
  };
  node.querySelector('[data-unlock-cancel]')?.addEventListener('click', close);
  node.querySelector('[data-unlock-confirm]')?.addEventListener('click', () => {
    const reason = String(node.querySelector('[data-unlock-reason]')?.value || '').trim();
    if (!reason) {
      const err = node.querySelector('[data-unlock-err]');
      if (err) err.textContent = tr('必须填写审计原因后才可解锁只读会话。');
      return;
    }
    UNLOCK_STATE.set(keyStr, { unlocked: true, reason });
    close();
    onUnlock(reason);
  });
  htmlModal({ title: tr('显式解锁已结束会话'), node, holder });
}

/** 渲染并挂载 SessionLog 详情屏（供 editor.js #/doc/SessionLog/... 与 objects.js #/obj/SessionLog/... 共享）。 */
export async function renderSessionLogScreen(el, ctx, ref) {
  if (!el || !ref) return;
  const scope = ref.scope || 'global';
  const name = ref.name || '';
  const keyStr = 'SessionLog|' + scope + '|' + name;
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  // #359 ③：run 任务名（trace 读面 run.title=#339 全链路任务名）——缺席留空由 issue 锚合成兜底。
  let runTitle = '';

  const paint = (rawYaml, rv, noticeText) => {
    if (!el.isConnected || (typeof location !== 'undefined' && location.hash !== stamp)) return;
    const model = parseSessionLog(rawYaml, { kind: 'SessionLog', scope, name, rv });
    const u = UNLOCK_STATE.get(keyStr) || { unlocked: false, reason: '' };
    el.innerHTML = sessionLogViewHtml(model, rawYaml, {
      unlocked: u.unlocked,
      unlockReason: u.reason,
      notice: noticeText || '',
      runTitle,
    });
    el.querySelector('[data-sesslog-unlock]')?.addEventListener('click', () => {
      openUnlockAuditModal(keyStr, () => paint(rawYaml, rv, tr('已显式解锁只读态（审计原因已登记）；AI 修改仍禁用。')));
    });
    el.querySelectorAll('[data-sesslog-relock]').forEach((b) => b.addEventListener('click', () => {
      UNLOCK_STATE.delete(keyStr);
      paint(rawYaml, rv, tr('已重新锁定为只读态。'));
    }));
    el.querySelector('[data-sesslog-audit-save]')?.addEventListener('click', async (ev) => {
      const btn = ev.currentTarget;
      const ta = el.querySelector('[data-sesslog-edit-ta]');
      const next = ta ? ta.value : rawYaml;
      const curU = UNLOCK_STATE.get(keyStr);
      if (!curU || !curU.reason) return;
      btn.disabled = true;
      const res = ctx && ctx.api && typeof ctx.api.apply === 'function'
        ? await ctx.api.apply({
          kind: 'SessionLog',
          scope,
          name,
          content: next,
          baseResourceVersion: rv || 0,
          fieldManager: 'console:sessionlog-unlock',
          reasonRef: 'sessionlog-unlock:' + curU.reason,
        })
        : { ok: false, error: 'apply 接口不可用' };
      btn.disabled = false;
      if (!res || !res.ok) {
        paint(next, rv, tr('保存失败（') + String((res && (res.error || res.status)) || tr('网络')) + '）');
        return;
      }
      const nextRV = Number(res.data && res.data.rv) || rv;
      UNLOCK_STATE.delete(keyStr);
      if (ctx && ctx.store && typeof ctx.store.cacheDoc === 'function') {
        ctx.store.cacheDoc('SessionLog', scope, name, nextRV, next);
      }
      paint(next, nextRV, tr('修订已保存并写入审计留痕（rv=') + nextRV + '），已自动重新锁定。');
    });
  };

  const cached = ctx && ctx.store && typeof ctx.store.cachedDoc === 'function'
    ? ctx.store.cachedDoc('SessionLog', scope, name, ref.rv) : null;
  // #359 ③：run 任务名现读（旧代落稿无 refs.title 时的兜底——trace 读面缺席/失败=留空，
  // 由 issue 锚合成兜底；新代落稿 refs.title 随文即有，不额外发请求）。
  let painted = false;
  if (cached && cached.content) {
    painted = true;
    paint(cached.content, ref.rv || 0, '');
  }
  // #359 ②：设计仓文档索引现读（装配块锚词形 → designdoc 精确路由）——新装填且屏还在=重绘补链接。
  if (!designDocIndexReady() && ctx && ctx.api) {
    primeDesignDocIndex(ctx.api).then((filled) => {
      if (filled && painted && el.isConnected &&
          (typeof location === 'undefined' || location.hash === stamp)) {
        paint(cached.content, ref.rv || 0, '');
      }
    }).catch(() => {});
  }
  if (ctx && ctx.api && typeof ctx.api.workflowRunTrace === 'function') {
    const probeRun = parseSessionLog((cached && cached.content) || '', { kind: 'SessionLog', scope, name, rv: ref.rv }).run
      || Number(ref && ref.run) || 0;
    if (probeRun > 0) {
      try {
        const tr1 = await ctx.api.workflowRunTrace(probeRun);
        const t = String((((tr1 || {}).data || {}).run || {}).title || '').trim();
        if (t && t !== runTitle) {
          runTitle = t;
          if (painted) paint(cached.content, ref.rv || 0, ''); // 旧代文档补名后重绘
        }
      } catch { /* 任务名缺席=留空，不阻会话正文渲染 */ }
    }
  }
  if (painted) return;

  el.innerHTML = '<div class="view-inner"><div class="small faint">' + esc(tr('会话记录现读中…')) + '</div></div>';
  if (!ctx || !ctx.api || typeof ctx.api.object !== 'function') {
    paint('', ref.rv || 0, '');
    return;
  }
  const r = await ctx.api.object('SessionLog', scope, name);
  if (!el.isConnected || (typeof location !== 'undefined' && location.hash !== stamp)) return;
  if (!r || !r.ok) {
    el.innerHTML = '<div class="view-inner">' +
      emptyBox(tr('会话记录读取失败（') + String((r && (r.error || r.status)) || tr('网络')) + '）',
        tr('请稍后重试或返回会话列表。'),
        chipGo('← ' + tr('会话列表'), 'chatlist', 'primary', false)) + '</div>';
    return;
  }
  const data = r.data && typeof r.data === 'object' ? r.data : {};
  const content = data.content != null ? String(data.content) : (typeof r.data === 'string' ? r.data : '');
  const rv = Number(data.rv || ref.rv) || 0;
  if (ctx.store && typeof ctx.store.cacheDoc === 'function') {
    ctx.store.cacheDoc('SessionLog', scope, name, rv, content);
  }
  paint(content, rv, '');
}
