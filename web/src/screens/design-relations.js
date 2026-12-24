import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { objRoute } from '../render/chips.js';
import { loadYaml, splitFrontmatter } from '../render/md.js';
import { frontMetaOf } from '../render/meta-header.js';
import { REF_KINDS } from '../render/refs.js';
import { designDocRoute, withDesignOrigin } from './design-navigation.js';
import { schemeGroupHtml } from './settings-scheme-view.js';

const array = value => value == null ? [] : Array.isArray(value) ? value : [value];
const objectKey = ref => [ref.kind, ref.scope || 'global', ref.name].join('/');
function refText(value, scope) {
  if (typeof value === 'string') return value.trim();
  if (value?.kind && value.name) return objectKey({ scope, ...value });
  return String(value?.doc || value?.id || value?.ref || '');
}

export function refsOfDoc(content, sidecar = {}) {
  const { fm, body } = splitFrontmatter(content);
  const root = loadYaml(fm) || {};
  const meta = frontMetaOf(content);
  const refs = new Set(meta.ownerRefs.map(objectKey));
  for (const part of [root, root.metadata, root.spec, sidecar, sidecar.metadata]) {
    for (const entry of array(part?.refs)) refs.add(refText(entry, meta.scope));
  }
  const inline = new RegExp('\\b(?:' + REF_KINDS + '|NodeExecuteOps|Repository|VerifyDoc)/[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+(?:#\\d+)?', 'g');
  for (const match of body.matchAll(inline)) refs.add(match[0].replace(/[.]+$/, ''));
  return [...refs].filter(Boolean);
}

// Only repository-relative Markdown paths and explicit object keys can turn into console routes.
export function designRefRoute(ref, repo, filters) {
  const raw = String(ref || '').replace(/#.*$/, '');
  const doc = raw.replace(/^DesignDoc\//, '').replace(/^(core|self):\/\//, '$1/');
  if (/\.md$/i.test(doc) && !doc.includes(':') && !doc.split('/').some(s => !s || s === '..' || s === '.')) {
    const parts = doc.split('/');
    const explicit = parts.length > 1 && (parts[0] === repo || ['core', 'self', 'cored-builtin'].includes(parts[0]));
    const target = explicit ? parts.shift() : repo;
    return target ? withDesignOrigin(designDocRoute({ repo: target, path: parts.join('/') }), filters) : '';
  }
  if (/\.md$/i.test(doc)) return '';
  const key = /^([A-Z][A-Za-z0-9]*)\/([^?#\s]+)\/([\w.-]+)$/.exec(raw);
  return key ? objRoute(key[1], key[2], key[3]) : '';
}

export function designRelations(content, sidecar = {}) {
  const root = loadYaml(splitFrontmatter(content).fm) || {};
  const meta = frontMetaOf(content);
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
      if (doc) upstream.set(doc, field);
    }
    for (const entry of array(part.codeRefs)) {
      if (typeof entry?.repo !== 'string' || typeof entry.path !== 'string' || !entry.path) continue;
      const label = entry.repo.replace(/^https?:\/\/[^/]+\//, '') + ' / ' + entry.path;
      code.set(label, externalLink(entry.url));
    }
  }
  return { meta, upstream, downstream, code, refs: refsOfDoc(content, sidecar) };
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
    const route = designRefRoute(ref, doc.repo, filters);
    return relationLink(ref, route ? '#/' + route : externalLink(ref), note, !route);
  };
  const docs = values => [...values].map(([ref, note]) => link(ref, note));
  return group('上游文档', docs(model.upstream)) +
    group('代码目录', [...model.code].map(([label, url]) => relationLink(label, url, '', true))) +
    group('引用（Ref）', model.refs.map(ref => link(ref))) +
    group('实现与验证', docs(model.downstream));
}
