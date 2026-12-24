import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { loadYaml, splitFrontmatter } from '../render/md.js';
import { frontMetaOf } from '../render/meta-header.js';
import { REF_KINDS } from '../render/refs.js';
import { bindReferencePreviews, referenceLink, referenceTarget } from './reference-preview.js';
import { schemeGroupHtml } from './settings-scheme-view.js';

const array = value => value == null ? [] : Array.isArray(value) ? value : [value];
const objectKey = ref => [ref.kind, ref.scope || 'global', ref.name].join('/');
function refText(value, scope) {
  if (typeof value === 'string') return value.trim();
  if (value?.kind && value.name) return objectKey({ scope, ...value });
  return String(value?.doc || value?.id || value?.ref || '');
}

// Servers predating the field projection still expose the ChatMode declarations.
const legacyFields = {
  designRef: ['DesignDoc'], refRules: ['DesignDoc', 'Rule', 'RuleDoc', 'RuleScheme'],
  refDocs: ['DesignDoc', 'Doc', 'Goal', 'Desc', 'RuleDoc', 'PlanDoc', 'ImplDoc', 'VerifyDoc', 'Runbook'],
};

export function documentRefs(content, data = {}, { object = false, repo = data.repo } = {}) {
  const { fm, body } = splitFrontmatter(content);
  const root = loadYaml(fm || (object ? content : '')) || {};
  const meta = frontMetaOf(content, object ? root.kind : 'DesignDoc');
  const spec = root.spec || {};
  const fields = data.documentRefFields || legacyFields;
  const notes = new Map(), blocked = new Set(), seen = new Map();
  function add(raw, field, allowed) {
    const value = refText(raw, field ? 'global' : meta.scope);
    if (!value) return;
    const target = referenceTarget(value, repo);
    const key = target?.key || value;
    const ref = seen.get(key) || value;
    seen.set(key, ref);
    if (field) {
      const names = notes.get(ref) || new Set();
      names.add(field);
      notes.set(ref, names);
      if (!target || !Array.isArray(allowed) || !allowed.includes(target.kind)) blocked.add(ref);
    }
  }
  const parts = [root, root.metadata, spec, spec.metadata, data.meta, data.metadata,
    ...array(spec.phases), ...array(spec.nodes), ...array(spec.flow?.nodes)];
  for (const part of parts) {
    if (!part || typeof part !== 'object') continue;
    for (const field of Object.keys(part)) {
      if (!Object.hasOwn(fields, field)) continue;
      for (const item of array(part[field])) add(item, field, fields[field]);
    }
    for (const entry of array(part.refs)) add(entry);
  }
  for (const entry of array(data.refs)) add(entry);
  for (const owner of meta.ownerRefs) add(owner);
  if (!object || fm) {
    const inline = new RegExp('\\b(?:' + REF_KINDS + '|NodeExecuteOps|Repository|VerifyDoc)/[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+(?:#\\d+)?', 'g');
    const prose = body.replace(/^(```|~~~)[^\n]*\n[\s\S]*?^\1[^\n]*$/gm, '');
    for (const match of prose.matchAll(inline)) add(match[0].replace(/[.]+$/, ''));
  }
  return { refs: [...seen.values()], notes, blocked };
}

export function refsOfDoc(content, data) {
  return documentRefs(content, data).refs;
}

export function designRefRoute(ref, repo, filters) {
  return referenceTarget(ref, repo, filters)?.route || '';
}

export function referenceRowsHtml(model, repo, filters) {
  return model.refs.map(ref => {
    const note = [...(model.notes?.get(ref) || [])].join(' · ');
    if (model.blocked?.has(ref)) return relationLink(ref, '', note + ' · ' + tr('引用不符合 Scheme'));
    const target = referenceTarget(ref, repo, filters);
    return target ? referenceLink(target, note) : relationLink(ref, externalLink(ref), note, true);
  }).join('');
}

export function referenceGroupHtml(model, repo, filters, open = false) {
  return model.refs.length ? schemeGroupHtml(tr('引用（Ref）'), model.refs.length,
    '<div class="design-relations">' + referenceRowsHtml(model, repo, filters) + '</div>', open) : '';
}

export function bindObjectReferences(host, ctx, content, doc) {
  if (!host) return;
  const model = documentRefs(content, doc, { object: true });
  host.innerHTML = referenceGroupHtml(model);
  void bindReferencePreviews(host, ctx);
}

export function designRelations(content, sidecar = {}) {
  const root = loadYaml(splitFrontmatter(content).fm) || {};
  const meta = frontMetaOf(content, 'DesignDoc');
  const model = documentRefs(content, sidecar);
  const upstream = new Map(), downstream = new Map(), code = new Map();
  for (const part of [root, root.metadata, root.spec, sidecar, sidecar.metadata]) {
    if (!part) continue;
    for (const field of ['implements', 'verifies', 'definedBy', 'implemented_by', 'verified_by']) {
      for (const edge of array(part.trace?.[field])) {
        const doc = refText(edge, meta.scope);
        if (!doc) continue;
        const status = edge?.stale ? 'stale' : edge?.status;
        const group = field.endsWith('_by') ? downstream : upstream;
        group.set(doc, [field, status, ...array(edge.sections)].filter(Boolean).join(' · '));
      }
    }
    for (const field of ['conceptRef', 'defineRef', 'docRef', 'validateRef', 'templateRef', 'designRef', 'goalRef', 'descRef']) {
      const doc = refText(part[field], meta.scope);
      if (doc && !model.refs.includes(doc)) upstream.set(doc, field);
    }
    for (const entry of array(part.codeRefs)) {
      if (typeof entry?.repo !== 'string' || typeof entry.path !== 'string' || !entry.path) continue;
      const label = entry.repo.replace(/^https?:\/\/[^/]+\//, '') + ' / ' + entry.path;
      code.set(label, externalLink(entry.url));
    }
  }
  return { meta, upstream, downstream, code, ...model };
}

// Repository paths alone are labels. Only use an explicit web link.
function externalLink(value) {
  if (typeof value !== 'string' || !/^https:\/\//i.test(value)) return '';
  try {
    const url = new URL(value);
    return !url.username && !url.password ? url.href : '';
  } catch { return ''; }
}

function relationLink(label, href, note = '', external = false) {
  const text = '<span>' + esc(label) + '</span>' + (note ? '<small>' + esc(note) + '</small>' : '');
  return href ? '<a href="' + esc(href) + '"' + (external ? ' target="_blank" rel="noopener noreferrer"' : '') + '>' + text + '</a>'
    : '<span>' + text + '</span>';
}

export function relationGroupsHtml(model, doc, filters) {
  const group = (title, items, open = false) => items.length ? schemeGroupHtml(tr(title), items.length,
    '<div class="design-relations">' + items.join('') + '</div>', open) : '';
  const link = (ref, note) => {
    const target = referenceTarget(ref, doc.repo, filters);
    return target ? referenceLink(target, note) : relationLink(ref, externalLink(ref), note, true);
  };
  const docs = values => [...values].map(([ref, note]) => link(ref, note));
  return group('上游文档', docs(model.upstream)) +
    group('代码目录', [...model.code].map(([label, url]) => relationLink(label, url, '', true))) +
    referenceGroupHtml(model, doc.repo, filters) +
    group('实现与验证', docs(model.downstream));
}
