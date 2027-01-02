import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chip, docRoute } from '../render/chips.js';
import { loadYaml, renderMarkdown } from '../render/md.js';
import { runStatusWord } from './run-identity.js';

const titles = new Map([['bootstrap', '初始化'], ['development', '开发'], ['operations', '维护'], ['deployment', '发布'], ['verification', '独立验收']]);
const states = new Map([['Succeeded', '已完成'], ['Running', '进行中'], ['Failed', '失败'],
  ['AwaitingApproval', '等待审批'], ['Pending', '等待执行'], ['Skipped', '已跳过']]);
const ref = /^ChangePlan\/([\w.-]+)\/([\w.-]+)$/;
const path = run => '#/wf/' + encodeURIComponent(run.workflow) + '/r/' + run.run;

function matches(stage, run, plan) {
  return run?.involved === plan && stage.run === run.run &&
    stage.workflow === 'Workflow/' + (run.workflowScope || 'global') + '/' + run.workflow;
}

function narrative(trace) {
  const artifacts = trace?.artifacts || trace?.run?.nodeArtifacts || [];
  for (const a of [...artifacts].reverse()) {
    if (a.kind !== 'NodeResult' && a.kind !== 'AgentSessionReceipt') continue;
    try {
      const { summary } = JSON.parse(a.summary);
      if (typeof summary !== 'string') continue;
      const text = summary.split(/(?:^|\n)\s*(?:\{"|\[decision:)/, 1)[0].trim();
      if (text) return text;
    } catch { /* A partial diagnostic is available in the node view. */ }
  }
  return '';
}

async function getObject(api, ...args) {
  try {
    const result = await api.object(...args);
    return result?.ok ? loadYaml(result.data?.content) : null;
  } catch { return null; }
}

// The evidence is a digest of the original Markdown, not the rendered HTML.
async function readArchive(api, run, findings) {
  const row = findings.find(f => f.rule === 'cases' && f.severity === 'pass');
  const digest = /^evidence sha256=([0-9a-f]{64})$/.exec(row?.message || '')?.[1];
  if (!digest) return null;
  const doc = await getObject(api, 'AcceptanceDoc', 'global', 'acceptance-run' + run.run);
  if (!doc) return { missing: true };
  const s = doc.spec;
  if (doc.kind !== 'AcceptanceDoc' || (doc.metadata?.scope && doc.metadata.scope !== 'global') ||
      (doc.metadata?.name && doc.metadata.name !== 'acceptance-run' + run.run) || s?.run !== run.run || s.workflow !== run.workflow ||
      s.plan !== run.involved || typeof s.markdown !== 'string' || !s.markdown) return { mismatch: true };
  if (!globalThis.crypto?.subtle) return { unavailable: true };
  const bytes = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(s.markdown));
  const actual = Array.from(new Uint8Array(bytes), b => b.toString(16).padStart(2, '0')).join('');
  if (digest !== actual) return { mismatch: true };
  return { document: doc, markdown: s.markdown, digest, synopsis: typeof s.synopsis === 'string' ? s.synopsis : '',
    summary: typeof s.summary === 'string' ? s.summary : '', pages: Array.isArray(s.pages) ? s.pages : [] };
}

function parseJSON(raw) {
  if (typeof raw !== 'string') return raw && typeof raw === 'object' ? raw : null;
  const text = raw.trim();
  try { return JSON.parse(text); } catch { /* Receipts sometimes append a decision marker. */ }
  const body = text.replace(/\n\s*\[decision:[^\]]*\]\s*$/, '').trim();
  if (body !== text) {
    try { return JSON.parse(body); } catch { return null; }
  }
  return null;
}

function textOf(...values) {
  for (const value of values) {
    if (typeof value === 'string' && value.trim()) return value.trim();
  }
  return '';
}

function screenshotSrc(ref) {
  const raw = String(ref || '').trim();
  if (!raw) return '';
  if (/^https?:\/\//i.test(raw)) return raw;
  if (raw.startsWith('/v1/assets/')) return raw;
  const rel = (raw.startsWith('file://') ? raw.slice(7) : raw).replace(/^\/+/, '');
  return '/v1/assets/' + rel.split('/').map(encodeURIComponent).join('/');
}

export function screenshotGalleryHtml(refs, title = '') {
  const list = (Array.isArray(refs) ? refs : []).map(v => String(v || '').trim()).filter(Boolean);
  if (!list.length) return '';
  const figures = list.map((ref, i) => {
    const caption = title ? title + (list.length > 1 ? ' · ' + (i + 1) : '') : tr('截图') + (list.length > 1 ? ' ' + (i + 1) : '');
    const src = screenshotSrc(ref);
    if (!src) return '';
    if (/^https?:\/\//i.test(src)) {
      return '<figure class="pa-shot"><a class="lk" href="' + esc(src) + '" target="_blank" rel="noopener noreferrer">' +
        esc(caption) + '</a></figure>';
    }
    return '<figure class="pa-shot"><a href="' + esc(src) + '" target="_blank" rel="noopener noreferrer">' +
      '<img loading="lazy" src="' + esc(src) + '" alt="' + esc(caption) + '"></a>' +
      '<figcaption class="small faint mono">' + esc(caption) + '</figcaption></figure>';
  }).filter(Boolean);
  if (!figures.length) return '';
  return '<div class="plan-screenshots" data-plan-screenshots><div class="ra-jump-h">' + esc(tr('浏览器页面截图')) +
    '</div><div class="plan-screenshot-grid">' + figures.join('') + '</div></div>';
}

function verdictChip(value) {
  const raw = String(value || '').toLowerCase();
  const word = raw === 'ok' || raw === 'pass' || raw === 'passed' ? '通过' :
    raw === 'fail' || raw === 'failed' || raw === 'error' ? '未通过' :
    raw === 'evidence_missing' ? '缺少证据' : raw === 'design_missing' ? '缺少设计依据' : raw || '未知';
  return chip(tr(word), raw === 'ok' || raw === 'pass' || raw === 'passed' ? 'ok' :
    raw === 'fail' || raw === 'failed' || raw === 'error' ? 'danger' : 'warn');
}

function normalizeFindings(list) {
  return (Array.isArray(list) ? list : []).filter(f => f && typeof f === 'object').map(f => ({
    rule: textOf(f.rule, f.id, f.dimension),
    severity: textOf(f.severity, f.level, f.verdict),
    what: textOf(f.what, f.title, f.name),
    evidence: textOf(f.evidence, f.detail, f.reason),
    message: textOf(f.message, f.note),
    acceptance: textOf(f.acceptance),
    designRef: textOf(f.designRef, f.ref),
  }));
}

function normalizeDocPages(pages) {
  return (Array.isArray(pages) ? pages : []).filter(page => page && typeof page === 'object').map(page => ({
    route: textOf(page.route, page.path, page.url),
    verdict: textOf(page.verdict, page.status),
    reasons: (Array.isArray(page.reasons) ? page.reasons : []).map(v => String(v || '').trim()).filter(Boolean),
    findings: normalizeFindings(page.findings),
    screenshot: textOf(page.screenshot),
    screenshots: (Array.isArray(page.screenshots) ? page.screenshots : []).map(v => String(v || '').trim()).filter(Boolean),
  }));
}

function validEvidenceDoc(doc, run, archive, ref) {
  if (!doc || doc.kind !== ref.kind || (doc.metadata?.scope && doc.metadata.scope !== ref.scope) ||
      (doc.metadata?.name && doc.metadata.name !== ref.name)) return false;
  const s = doc.spec && typeof doc.spec === 'object' ? doc.spec : {};
  if (s.run != null && Number(s.run) !== Number(run.run)) return false;
  if (s.plan && s.plan !== run.involved) return false;
  if (s.workflow && run.workflow && s.workflow !== run.workflow) return false;
  if (doc.kind === 'AcceptanceDoc' && (archive?.mismatch || archive?.unavailable)) return false;
  return true;
}

async function readEvidenceDocs(api, run, trace, archive, inlineArchive = false) {
  const artifacts = [...(trace?.artifacts || []), ...(trace?.run?.nodeArtifacts || [])];
  const refs = [];
  const seen = new Set();
  const add = (kind, scope, name) => {
    if (!name || (kind !== 'AcceptanceDoc' && kind !== 'VerifyReport')) return;
    const key = kind + '/' + (scope || 'global') + '/' + name;
    if (seen.has(key)) return;
    seen.add(key);
    refs.push({ kind, scope: scope || 'global', name });
  };
  for (const a of artifacts) {
    if (a && (a.kind === 'AcceptanceDoc' || a.kind === 'VerifyReport')) add(a.kind, a.scope, a.name);
  }
  add('AcceptanceDoc', 'global', 'acceptance-run' + run.run);
  const docs = [];
  for (const ref of refs) {
    const canonical = ref.kind === 'AcceptanceDoc' && ref.scope === 'global' && ref.name === 'acceptance-run' + run.run;
    // Render the exact bytes that were checked, even if the document changes during the request.
    const doc = canonical && archive ? archive.document : await getObject(api, ref.kind, ref.scope, ref.name);
    if (!validEvidenceDoc(doc, run, archive, ref)) continue;
    const s = doc.spec && typeof doc.spec === 'object' ? doc.spec : {};
    const markdown = typeof s.markdown === 'string' && s.markdown.trim() ? s.markdown : '';
    const counts = [['pages','页面'],['ok','通过'],['fail','未通过']].filter(([k]) => Number.isInteger(s.summary?.[k]))
      .map(([k, label]) => tr(label) + ' ' + s.summary[k]).join(' · ');
    docs.push({
      kind: doc.kind,
      scope: ref.scope,
      name: ref.name,
      synopsis: textOf(s.synopsis, s.summaryText, typeof s.summary === 'string' ? s.summary : counts),
      markdown: canonical && archive?.markdown && !inlineArchive ? '' : markdown,
      pages: normalizeDocPages(s.pages),
      target: textOf(s.target, s.plan),
    });
  }
  return docs;
}

function deploymentNarrative(trace) {
  const artifacts = [...(trace?.artifacts || []), ...(trace?.run?.nodeArtifacts || [])];
  for (const a of [...artifacts].reverse()) {
    if (!a || (a.kind !== 'NodeResult' && a.kind !== 'AgentSessionReceipt' && a.kind !== 'AgentReport')) continue;
    const outer = parseJSON(a.summary);
    if (!outer || typeof outer !== 'object') continue;
    const nested = typeof outer.summary === 'string' ? parseJSON(outer.summary) : null;
    const info = nested && typeof nested === 'object' ? nested : outer;
    const deployments = info.deployments && typeof info.deployments === 'object' ? Object.entries(info.deployments) : [];
    if (!deployments.length && !info.commit) continue;
    const parts = deployments.map(([system, value]) => {
      if (!value || typeof value !== 'object') return '';
      const health = value.health != null ? '（健康 ' + value.health + '）' : '';
      return system + (value.ok === false ? ' 部署异常' : ' 部署正常') + health;
    }).filter(Boolean);
    if (info.commit) parts.push('提交 ' + String(info.commit).slice(0, 12));
    if (parts.length) return parts.join(' · ');
  }
  return '';
}

function rawSessionLinksHtml(trace) {
  const raws = Array.isArray(trace?.rawSessions) ? trace.rawSessions : [];
  const links = [];
  const seen = new Set();
  for (const raw of raws) {
    const name = textOf(raw?.docName, raw?.name);
    if (!name || seen.has(name)) continue;
    seen.add(name);
    const kind = textOf(raw?.docKind) || 'SessionLog';
    const scope = textOf(raw?.docScope) || 'global';
    links.push('<a class="lk" href="#/' + esc(docRoute(kind, scope, name)) + '">' +
      esc(textOf(raw?.node) ? tr('原始会话') + ' · ' + raw.node : tr('原始会话')) + '</a>');
  }
  return links.length ? '<div class="plan-raw-sessions small">' + links.join(' · ') + '</div>' : '';
}

function pageDetailsHtml(page) {
  const parts = [];
  if (page.reasons.length) {
    parts.push('<ul class="plan-page-reasons">' + page.reasons.map(reason => '<li>' + esc(reason) + '</li>').join('') + '</ul>');
  }
  if (page.findings.length) {
    parts.push('<ul class="plan-page-findings">' + page.findings.map(f => {
      const meta = [f.dimension, f.severity, f.designRef].filter(Boolean).join(' · ');
      const lines = [textOf(f.what, f.message), f.evidence].filter(Boolean).map(line => '<div>' + esc(line) + '</div>').join('');
      return '<li>' + (meta ? '<small class="faint">' + esc(meta) + '</small>' : '') + lines + '</li>';
    }).join('') + '</ul>');
  }
  const shots = [page.screenshot, ...page.screenshots].filter(Boolean);
  if (page.route || page.verdict || parts.length || shots.length) {
    parts.unshift('<div class="plan-page-head"><code>' + esc(page.route || tr('页面')) + '</code> ' + verdictChip(page.verdict) + '</div>');
  }
  if (!shots.length && (page.route || page.verdict)) {
    parts.push('<p class="small plan-missing-screenshot">' + esc(tr('该页面未附浏览器截图，不能作为界面验收的视觉证据。')) + '</p>');
  }
  return '<article class="plan-evidence-page">' + parts.join('') + screenshotGalleryHtml(shots, page.route) + '</article>';
}

function evidenceDocHtml(doc) {
  const label = doc.kind === 'AcceptanceDoc' ? tr('验收报告') : tr('页面验收报告');
  const objectLink = '<a class="small lk" href="#/' + esc(docRoute(doc.kind, doc.scope, doc.name)) + '">' +
    esc(tr('打开对象')) + ' ↗</a>';
  const head = '<header class="plan-evidence-head"><h3>' + esc(label) + (doc.target ? ' · ' + esc(doc.target) : '') +
    '</h3>' + objectLink + '</header>';
  const body = [];
  if (doc.synopsis) body.push('<p>' + esc(trunc(doc.synopsis, 1200)) + '</p>');
  for (const page of doc.pages) body.push(pageDetailsHtml(page));
  if (doc.markdown) {
    body.push('<details class="plan-evidence-markdown"><summary>' + esc(tr('查看报告正文')) + '</summary>' +
      '<div class="chat-md">' + renderMarkdown(doc.markdown) + '</div></details>');
  }
  if (!body.length) body.push('<p class="small faint">' + esc(tr('该验收报告暂无可读明细或截图。')) + '</p>');
  return '<article class="plan-evidence-doc" data-evidence-doc="' + esc(doc.kind + '/' + doc.scope + '/' + doc.name) + '">' +
    head + body.join('') + '</article>';
}

export function acceptanceDocsHtml(docs) {
  const list = (Array.isArray(docs) ? docs : []).filter(doc => doc && (doc.kind === 'AcceptanceDoc' || doc.kind === 'VerifyReport'));
  if (!list.length) return '';
  return '<section class="plan-evidence" data-plan-evidence><h3>' + esc(tr('验收文字与截图证据')) + '</h3>' +
    list.map(evidenceDocHtml).join('') + '</section>';
}

export async function readRunEvidenceDocs(api, trace) {
  const run = trace?.run;
  if (!run?.run) return [];
  const findings = Array.isArray(run.verify?.findings) ? run.verify.findings.filter(Boolean) : [];
  const archive = await readArchive(api, run, findings);
  return readEvidenceDocs(api, run, trace, archive, true);
}

function evidenceSectionHtml(model) {
  const docs = Array.isArray(model.evidenceDocs) ? model.evidenceDocs : [];
  const raw = rawSessionLinksHtml(model.verification?.trace);
  const parts = [];
  if (docs.length) {
    parts.push(acceptanceDocsHtml(docs));
  } else if (!model.archive?.markdown && !model.findings.some(f =>
    (typeof f.evidence === 'string' && f.evidence.trim()) || (Array.isArray(f.screenshots) && f.screenshots.length))) {
    parts.push('<p class="small plan-evidence-empty">' +
      esc(tr('本轮验收未提供可读验收报告或浏览器截图。')) + '</p>');
  }
  if (raw) parts.push(raw);
  return parts.join('');
}

export function reportHeading(root, run) {
  if (!Number.isSafeInteger(run) || run <= 0) return null;
  const pattern = new RegExp('(?:\\brun\\s*#?\\s*|#)' + run + '(?!\\d)', 'i');
  return [...root.querySelectorAll('.plan-archive .chat-md :is(h1,h2,h3,h4,h5,h6)')]
    .find(el => pattern.test(el.textContent)) || null;
}

// Resolve exactly the attempt recorded by this plan. Never pull the latest
// successful verification of a workflow into a different change or unit.
export async function readPlanRunReport(api, trace) {
  const run = trace?.run;
  const match = ref.exec(run?.involved || '');
  if (!match) return null;
  const plan = await getObject(api, 'ChangePlan', match[1], match[2]);
  const rows = plan?.status?.stages;
  if (plan?.kind !== 'ChangePlan' || plan.metadata?.scope !== match[1] ||
      plan.metadata?.name !== match[2] || !Array.isArray(rows)) return null;
  const anchor = rows.find(s => s && matches(s, run, match[0]));
  if (!anchor || !titles.has(anchor.kind)) return null;
  const stages = rows.filter(s => s && s.system === anchor.system && s.unit === anchor.unit && titles.has(s.kind));
  if (new Set(stages.map(s => s.kind)).size !== stages.length) return null;
  const steps = await Promise.all(stages.map(async stage => {
    const workflow = /^Workflow\/[\w.-]+\/([\w.-]+)$/.exec(stage.workflow)?.[1];
    const step = { kind: stage.kind, state: stage.state };
    if (!workflow || !Number.isSafeInteger(stage.run) || stage.run <= 0) return step;
    const linked = { ...step, workflow, run: stage.run };
    try {
      const result = stage === anchor ? { ok: true, data: trace } : await api.workflowRunTrace(stage.run);
      if (!result?.ok || !matches(stage, result.data?.run, match[0])) return linked;
      return { ...linked, trace: result.data };
    } catch { return linked; }
  }));
  const verification = steps.find(s => s.kind === 'verification');
  const verified = verification?.trace?.run;
  const verdict = verified?.verify;
  const findings = Array.isArray(verdict?.findings) ? verdict.findings.filter(Boolean) : [];
  const archive = verified ? await readArchive(api, verified, findings) : null;
  const evidenceDocs = verified ? await readEvidenceDocs(api, verified, verification.trace, archive) : [];
  const verificationNarrative = verified ? deploymentNarrative(verification.trace) : '';
  const failed = steps.find(s => s.state === 'Failed' || s.trace?.run.status === 'failed');
  const passed = !failed && verification?.state === 'Succeeded' && verdict?.ok === true &&
    verified.status === 'converged';
  const work = steps.find(s => s.kind === 'development' || s.kind === 'operations');
  return { run, steps, verification, verdict, findings, archive, evidenceDocs, verificationNarrative, failed, passed,
    summary: archive?.synopsis || narrative(work?.trace), target: plan.spec?.target };
}

function stageHtml(s) {
  const label = esc(tr(titles.get(s.kind))) + (s.run ? ' #' + s.run : '');
  const word = s.trace ? runStatusWord(s.trace.run) : tr(states.get(s.state) || s.state || '未开始');
  return '<li>' + (s.run ? '<a href="' + esc(path(s)) + '">' + label + '</a>' : label) +
    ' <span>' + esc(word) + '</span></li>';
}

function checkHtml(f) {
  const severity = new Map([['pass', '通过'], ['warn', '警告'], ['error', '失败']]);
  const message = String(f.message || '');
  const digest = /^evidence sha256=([0-9a-f]{64})$/.exec(message)?.[1];
  const details = [];
  if (typeof f.evidence === 'string' && f.evidence.trim()) {
    details.push('<div class="plan-check-evidence">' + esc(f.evidence.trim()) + '</div>');
  }
  if (Array.isArray(f.screenshots) && f.screenshots.length) {
    details.push(screenshotGalleryHtml(f.screenshots, f.rule ? String(f.rule) : ''));
  }
  if (digest) {
    details.push('<div class="small faint">' + esc(tr(details.length ? '证据摘要' : '验收器只返回了证据摘要，未附可读文字或截图')) +
      ' <details class="plan-digest"><summary class="mono">' + esc(digest.slice(0, 12)) + '…</summary><code>' + esc(digest) + '</code></details></div>');
  } else if (message) {
    details.push('<div class="small">' + esc(message) + '</div>');
  }
  return '<tr><th scope="row">' + esc(f.rule || '') + '</th><td>' +
    esc(tr(severity.get(f.severity) || f.severity || '未知')) + '</td><td>' + details.join('') + '</td></tr>';
}

export function planReportHtml(model, full = false) {
  if (!model) return '';
  const { run, steps, failed, passed, verdict, archive, findings, verification } = model;
  const rejected = !!failed || verdict?.ok === false;
  const status = passed ? '独立验收通过' : rejected ? '未通过' :
    !verification?.run ? '尚未独立验收' : !verification.trace ? '验收回执暂不可读' : '尚无独立验收结论';
  const reason = failed ? (failed.trace?.run.failureEdge === 'queue-rejected' ? failed.trace.run.failureReason :
    narrative(failed.trace) || failed.trace?.run.failureReason) : rejected && verdict?.note;
  const count = Number.isInteger(verdict?.passChecks) ? ' · ' + verdict.passChecks + ' ' + tr('项检查通过') : '';
  const head = '<section class="plan-result" data-plan-result><header><h2>' +
    esc(tr(full ? '验收报告' : '汇总结果')) + '</h2>' + chip(tr(passed && count ? '独立验收' : status) + count, passed ? 'ok' : rejected ? 'danger' : 'warn') +
    (full ? '' : '<a class="btn btn-secondary sm" href="' + esc(path(run)) + '?tab=acceptance">' + esc(tr('查看验收报告')) + '</a>') +
    '</header><ol>' + steps.map(stageHtml).join('') + '</ol>' +
    (reason ? '<p class="plan-failure">' + esc(reason) + '</p>' : '') +
    (model.verificationNarrative ? '<p class="small plan-verification-fact">' + esc(model.verificationNarrative) + '</p>' : '') +
    (model.summary ? '<p>' + esc(trunc(model.summary, full ? 2000 : 320)) + '</p>' : '') +
    (model.target ? '<small>' + esc(tr('本次变更')) + ' · ' + esc(model.target) + '</small>' : '') + '</section>';
  if (!full) return head;
  const list = findings.length ? '<details class="plan-checks" data-run-section="plan-checks"' +
    (archive?.markdown ? '' : ' open') + '><summary>' + esc(tr('逐项检查与证据')) + ' · ' + findings.length +
    '</summary><table><thead><tr><th>' + esc(tr('检查项')) + '</th><th>' + esc(tr('结果')) +
    '</th><th>' + esc(tr('回执')) + '</th></tr></thead><tbody>' + findings.map(checkHtml).join('') + '</tbody></table></details>' : '';
  const evidence = evidenceSectionHtml(model);
  const body = archive?.markdown ? '<article class="plan-archive" data-plan-archive><header><h2>' +
    esc(tr('验收报告原文')) + ' · #' + verification.run + '</h2><button type="button" class="btn btn-secondary sm" data-report-locate hidden>' +
    esc(tr('定位本轮')) + '</button><button type="button" class="btn btn-secondary sm" data-report-download>' +
    esc(tr('下载 Markdown')) + '</button></header><div class="chat-md">' + renderMarkdown(archive.markdown) + '</div></article>' :
    '<p class="small">' + esc(tr(archive?.mismatch ? '报告与本轮验收回执不一致，已隐藏原文' :
      archive?.unavailable ? '浏览器无法校验报告摘要' : '暂无可读取的验收报告原文')) + '</p>';
  return head + evidence + list + (archive?.markdown || archive?.mismatch || archive?.unavailable || !findings.length ? body : '');
}
