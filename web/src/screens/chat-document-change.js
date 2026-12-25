import { humanScope, humanWord } from '../core/human-words.js';
import { t as tr } from '../core/i18n.js';

export function completedPreview(nodes) {
  const last = nodes.at(-1);
  if (last?.kind !== 'turntail' || !['completed', 'complete', 'end_turn'].includes(last.reason)) return;
  const reply = nodes.at(-2);
  if (reply?.kind === 'assistant' && reply.documentPreview) return reply;
}

export function previewRoute(sessionId, seq) {
  return 'session/' + encodeURIComponent(sessionId) + '/document/' + seq;
}

export function previewTarget(doc, state) {
  const scope = doc.scope || state?.chatMode?.scope || 'global';
  return { kind: 'Doc', scope, label: tr(humanWord('Doc')) + ' / ' + tr(humanScope(scope)) };
}

// The display target is scoped to one reply. Permission is checked again
// by the service on validation and on confirmation.
export function editablePreview(session) {
  const route = session.state?.chatMode;
  if (!session.sessionId || session.readOnly || session.state?.archived) return false;
  if (!route?.modes) return true; // State may still be loading. Both POSTs recheck the session.
  return Array.isArray(route.modes) && (!route.fixed || route.fixed === 'doc-edit') && route.modes.some(m =>
    m.name === 'doc-edit' && m.enabled && m.capabilities?.['doc-edit'] && m.tools?.includes('document.edit'));
}

export function docHeader(source) {
  if (!source.startsWith('---')) return '';
  const match = /^---[ \t]*\r?\n[\s\S]*?^---[ \t]*(?:\r?\n|$)/m.exec(source);
  return match?.index === 0 ? match[0] : '';
}

function validateInput({ sessionId, previewSeq, repo, path, content, operation }) {
  if (!sessionId || !Number.isSafeInteger(previewSeq) || previewSeq < 1) throw Error(tr('找不到可编辑的会话草稿'));
  if (!repo || /[\\/\s]/.test(repo) || ['.', '..', 'cored-builtin'].includes(repo)) {
    throw Error(tr('请填写可写的设计文档仓库。'));
  }
  if (!path.endsWith('.md') || /[\\\r\n\0]/.test(path) || path.split('/').some(s => ['', '.', '..', '.git'].includes(s))) {
    throw Error(tr('请填写仓库内的相对路径，以 .md 结尾。'));
  }
  if (!['create', 'update'].includes(operation)) throw Error(tr('请指定新建或更新。'));
  if (!content.slice(docHeader(content).length).trim()) throw Error(tr('请填写文档正文。'));
}

async function post(api, payload, dryRun, signal) {
  const result = await api.request('v1/design-docs/apply', {
    method: 'POST', signal, body: dryRun ? { ...payload, dryRun } : { ...payload, dryRun, designConfirmed: true },
  });
  const data = result.data;
  if (!result.ok) {
    if (result.status === 409 && data?.current != null) {
      throw Error(tr(payload.baseSha ? '原文已变化，请重新校验并核对差异。' : '路径已存在。请改用其他路径，或选择更新已有文档。'));
    }
    throw Error(result.error || tr('请求失败，请稍后重试。'));
  }
  const action = payload.baseSha ? 'update' : 'create';
  const valid = data?.dryRun === dryRun && data.previewSeq === payload.previewSeq &&
    data.resource === 'DesignDoc/' + payload.repo + '/' + payload.path &&
    (dryRun ? data.action === 'dry-run' && data.sha === payload.baseSha
      : [action, 'noop'].includes(data.action) && typeof data.sha === 'string' && data.sha);
  if (!valid) throw Error(tr(dryRun ? '校验回执不匹配，请刷新后重试。' : '未收到有效回执，请先查看目标文档。'));
  return data;
}

export async function checkPreview(api, input, signal) {
  validateInput(input);
  const { sessionId, previewSeq, repo, path, operation, docType } = input;
  let original = '', baseSha = '', content = input.content;
  if (operation === 'update') {
    const result = await api.designDoc(repo, path, signal);
    const doc = result.data;
    if (!result.ok) throw Error(result.error || tr('无法读取原文，请检查仓库和路径。'));
    if (doc?.readOnly || !doc?.sha || typeof doc.content !== 'string' ||
        (doc.repo && doc.repo !== repo) || (doc.path && doc.path !== path)) {
      throw Error(tr('文档只读或缺少版本信息，无法更新。'));
    }
    original = doc.content;
    baseSha = doc.sha;
    // A prose-only draft must not silently drop the target's metadata.
    const header = docHeader(original);
    if (header && !docHeader(content)) content = header.trimEnd() + '\n\n' + content;
  } else if (docType && !docHeader(content)) {
    content = '---\ndocType: ' + JSON.stringify(docType) + '\n---\n\n' + content;
  }
  const payload = Object.freeze({ repo, path, content, baseSha, sessionId, previewSeq, fieldManager: 'console:chat' });
  await post(api, payload, true, signal);
  return { original, payload };
}

export function applyPreview(api, checked) {
  return post(api, checked.payload, false);
}
