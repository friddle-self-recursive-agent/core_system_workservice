import { headingsOf, injectHeadingAnchors, tocHtml } from './docs-pane.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { involvedRoute } from '../render/chips.js';
import { dumpYaml, loadYaml, rawDisclosure, renderMarkdown, splitFrontmatter, yamlLayeredHtml, yamlToCards } from '../render/md.js';

const layeredKinds = new Set([
  'Workflow', 'Scheme', 'SessionScheme', 'ChatModeScheme', 'AgentWorkScheme', 'MemoryMode', 'ChatScheme', 'WorkScheme', 'MemoryScheme', 'RuleScheme', 'ChatMode', 'ConnectorOps', 'NodeExecuteOps',
]);

const proseKeys = new Map([
  ['alias', '名称'],
  ['summary', '摘要'], ['description', '说明'], ['body', '内容'], ['acceptance', '验收条件'], ['impact', '影响'],
]);

const formatGroups = {
  report: [
    ['verdict', '结论'], ['result', '结果'], ['findings', '发现'], ['changes', '变更'],
    ['checks', '检查'], ['actions', '处理'], ['evidence', '证据'],
  ],
  connection: [
    ['health', '健康状态'], ['capabilities', '能力'], ['operations', '操作'], ['ops', '操作'],
    ['interfaces', '接口'], ['provides', '提供能力'], ['requires', '依赖'],
  ],
};

export function objectDocumentOf(content, presentation = '') {
  const preferMarkdown = presentation === true || presentation === 'markdown';
  const raw = String(content || '');
  const front = splitFrontmatter(raw.trimStart());
  if (front.fm) return { raw, metadata: loadYaml(front.fm), markdown: front.body, presentation };
  const tree = loadYaml(raw);
  const yaml = tree && !Array.isArray(tree) && (!preferMarkdown ||
    typeof tree.kind === 'string' || typeof tree.apiVersion === 'string' || !!tree.spec);
  return yaml ? { raw, metadata: tree, tree, presentation } : { raw, markdown: raw, presentation };
}

export function objectTitleOf(document, fallback) {
  const root = document.metadata || {};
  const title = root.spec?.alias || root.spec?.title || root.metadata?.title || root.title;
  return typeof title === 'string' && title.trim() ? title.trim() : fallback;
}

function reportFindingHtml(finding) {
  const references = Array.isArray(finding.evidence) ? finding.evidence : [];
  const links = references.map((item) => {
    const route = involvedRoute(item?.ref);
    return route ? '<a class="lk" href="#/' + esc(route) + '">' + esc(item.title || item.id || tr('查看证据')) + '</a>' : '';
  });
  const action = involvedRoute(finding.action?.target);
  if (action) links.push('<a class="lk" href="#/' + esc(action) + '">' + esc(tr(finding.action.kind === 'approve' ? '前往审批' : '查看详情')) + '</a>');
  return '<li><strong>' + esc(finding.title) + '</strong>' +
    (finding.severity ? ' <span class="small faint">' + esc(finding.severity) + '</span>' : '') +
    (finding.why ? '<div>' + esc(finding.why) + '</div>' : '') +
    (links.some(Boolean) ? '<div class="report-finding-links">' + links.join('') + '</div>' : '') + '</li>';
}

export function isLayeredDocument(document) {
  return !!document?.tree && layeredKinds.has(String(document.tree.kind || ''));
}

export function objectDocumentHtml(document, resolveRef) {
  if (!document.raw.trim()) return '<p class="small faint">' + esc(tr('本文档暂无正文。')) + '</p>';
  const { tree, markdown, raw, presentation } = document;
  let html;
  if (tree) {
    if (isLayeredDocument(document)) {
      const layered = yamlLayeredHtml(raw, { dropKeys: ['apiVersion', 'kind', 'metadata', 'status'] });
      return (layered ? '<div class="run-config-document object-document-content">' + layered + '</div>' : '') +
        rawDisclosure(tr('查看原文'), raw);
    }
    const { apiVersion, kind, metadata, spec, ...values } = tree;
    const prose = [];
    const remaining = spec && typeof spec === 'object' && !Array.isArray(spec) ? { ...spec } : null;
    if (remaining) {
      if (typeof remaining.title === 'string') delete remaining.title;
      for (const [key, label] of [...proseKeys, ...(formatGroups[presentation] || [])]) {
        const value = remaining[key];
        let body;
        if (typeof value === 'string' && value.trim()) body = renderMarkdown(value, resolveRef, { codeBlocks: true });
        else if (Array.isArray(value) && value.length && value.every((item) => typeof item === 'string')) {
          body = '<ul>' + value.map((item) => '<li>' + esc(item) + '</li>').join('') + '</ul>';
        }
        else if (presentation === 'report' && key === 'findings' && Array.isArray(value) && value.length &&
          value.every((item) => item && typeof item.title === 'string')) {
          body = '<ul class="report-findings">' + value.map(reportFindingHtml).join('') + '</ul>';
        }
        else if (value && typeof value === 'object' && formatGroups[presentation]?.some(([field]) => field === key)) {
          body = yamlToCards(dumpYaml(Array.isArray(value) ? { [key]: value } : value));
        }
        if (!body) continue;
        prose.push('<section class="object-document-prose"><h3>' + esc(tr(label)) + '</h3>' + body + '</section>');
        delete remaining[key];
      }
      Object.assign(values, remaining);
    } else if (spec !== undefined) {
      values.spec = spec;
    }
    const fields = Object.keys(values).length ? yamlToCards(dumpYaml(values)) : '';
    html = prose.join('') + fields;
  } else {
    const headings = headingsOf(markdown);
    html = tocHtml(headings) + injectHeadingAnchors(renderMarkdown(markdown, resolveRef, { codeBlocks: true }), headings);
  }
  return (html ? '<div class="run-config-document object-document-content">' + html + '</div>' : '') +
    rawDisclosure(tr('查看原文'), raw);
}
