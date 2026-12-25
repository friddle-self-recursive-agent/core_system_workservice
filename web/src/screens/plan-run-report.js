import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chip } from '../render/chips.js';
import { loadYaml, renderMarkdown } from '../render/md.js';
import { runStatusWord } from './run-identity.js';

const titles = new Map([['bootstrap', '初始化'], ['development', '开发'], ['operations', '维护'], ['deployment', '发布'], ['verification', '独立验收']]);
const states = new Map([['Succeeded', '已完成'], ['Running', '进行中'], ['Failed', '失败'],
  ['AwaitingApproval', '等待审批'], ['Pending', '等待执行'], ['Skipped', '已跳过']]);
const ref = /^ChangePlan\/([\w.-]+)\/([\w.-]+)$/;
const path = run => '#/wf/' + encodeURIComponent(run.workflow) + '/r/' + run.run;

function matches(stage, run, plan) {
  return run?.involved === plan && stage.run === run.run &&
    stage.workflow === 'Workflow/' + run.workflowScope + '/' + run.workflow;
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
  if (!doc) return null;
  const s = doc.spec;
  if (doc.kind !== 'AcceptanceDoc' || s?.run !== run.run || s.workflow !== run.workflow ||
      s.plan !== run.involved || typeof s.markdown !== 'string' || !s.markdown) return { mismatch: true };
  if (!globalThis.crypto?.subtle) return { unavailable: true };
  const bytes = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(s.markdown));
  const actual = Array.from(new Uint8Array(bytes), b => b.toString(16).padStart(2, '0')).join('');
  if (digest !== actual) return { mismatch: true };
  return { markdown: s.markdown, digest, synopsis: typeof s.synopsis === 'string' ? s.synopsis : '' };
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
  const failed = steps.find(s => s.state === 'Failed' || s.trace?.run.status === 'failed');
  const passed = !failed && verification?.state === 'Succeeded' && verdict?.ok === true &&
    verified.status === 'converged';
  const work = steps.find(s => s.kind === 'development' || s.kind === 'operations');
  return { run, steps, verification, verdict, findings, archive, failed, passed,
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
  return '<tr><th scope="row">' + esc(f.rule) + '</th><td>' +
    esc(tr(severity.get(f.severity) || f.severity || '未知')) + '</td><td><code>' +
    esc(f.message || '') + '</code></td></tr>';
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
    (model.summary ? '<p>' + esc(trunc(model.summary, full ? 2000 : 320)) + '</p>' : '') +
    (model.target ? '<small>' + esc(tr('本次变更')) + ' · ' + esc(model.target) + '</small>' : '') + '</section>';
  if (!full) return head;
  const list = findings.length ? '<details class="plan-checks" data-run-section="plan-checks"' +
    (archive?.markdown ? '' : ' open') + '><summary>' + esc(tr('逐项检查与证据')) + ' · ' + findings.length +
    '</summary><table><thead><tr><th>' + esc(tr('检查项')) + '</th><th>' + esc(tr('结果')) +
    '</th><th>' + esc(tr('回执')) + '</th></tr></thead><tbody>' + findings.map(checkHtml).join('') + '</tbody></table></details>' : '';
  const body = archive?.markdown ? '<article class="plan-archive" data-plan-archive><header><h2>' +
    esc(tr('验收报告原文')) + ' · #' + verification.run + '</h2><button type="button" class="btn btn-secondary sm" data-report-locate hidden>' +
    esc(tr('定位本轮')) + '</button><button type="button" class="btn btn-secondary sm" data-report-download>' +
    esc(tr('下载 Markdown')) + '</button></header><div class="chat-md">' + renderMarkdown(archive.markdown) + '</div></article>' :
    '<p class="small">' + esc(tr(archive?.mismatch ? '报告与本轮验收回执不一致，已隐藏原文' :
      archive?.unavailable ? '浏览器无法校验报告摘要' : '暂无可读取的验收报告原文')) + '</p>';
  return head + list + body;
}
