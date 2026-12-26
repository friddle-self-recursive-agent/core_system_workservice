import { mapTranscript } from './chat-nodes.js';
import { validDocumentPath } from './document-scope.js';
import { humanScope, humanWord } from '../core/human-words.js';
import { t as tr } from '../core/i18n.js';

export function completedPreview(nodes) {
  const last = nodes.at(-1);
  if (last?.kind !== 'turntail' || !['completed', 'complete', 'end_turn'].includes(last.reason)) return;
  const reply = nodes.at(-2);
  if (reply?.kind === 'assistant' && reply.documentPreview) return reply;
}

// 旧会话仅在开头的元信息里记录基线。正文引用、代码示例和多个候选都不能决定写入目标。
function legacyBaseline(content) {
  const hits = [];
  const start = content.slice(docHeader(content).length).split(/\r?\n/, 12);
  for (const line of start) {
    if (/^\s*(?:```|~~~|#{2,}\s)/.test(line)) break;
    const plain = line.replace(/\*\*|`/g, '').trim();
    const match = /^(?:[-*+]\s+)?(?:基线|目标文档|原文档|Baseline)\s*[:：]\s*(DesignDoc\/[^\s]+?\.md)(?:\s*@\s*([a-f\d]{7,64}))?\s*(?:[（(][^)]*[）)]。?)?$/i.exec(plain);
    if (match) hits.push({ ref: match[1], baseSha: match[2] });
  }
  return hits.length === 1 ? hits[0] : null;
}

export function previewFiles(doc) {
  if (typeof doc?.content !== 'string' || !doc.content.trim() || doc.repo || doc.path) return [];
  const main = doc.ref ? doc : legacyBaseline(doc.content);
  const related = doc.related ?? [];
  if (!main || !Array.isArray(related) || related.length > 19) return [];
  const files = [];
  for (const item of [{ ...main, content: doc.content }, ...related]) {
    const match = /^DesignDoc\/([^/\\\s]+)\/(.+)$/.exec(item?.ref);
    if (!match || ['.', '..', 'cored-builtin'].includes(match[1]) || !validDocumentPath(match[2]) ||
        typeof item.content !== 'string' || !item.content.trim() || (item.baseSha && (typeof item.baseSha !== 'string' || !/^[a-f\d]{7,64}$/i.test(item.baseSha)))) return [];
    const [, repo, path] = match;
    if (files.some(f => f.repo !== repo || f.path === path)) return [];
    files.push({ repo, path, content: item.content, baseSha: item.baseSha || '' });
  }
  return files;
}

export function previewRoute(sessionId, seq, doc) {
  const [main] = previewFiles(doc);
  if (main) {
    return 'designdoc/' + encodeURIComponent(main.repo) + '/' + encodeURIComponent(main.path) +
      '/edit?' + new URLSearchParams({ draftSession: sessionId, draftSeq: seq });
  }
  return 'session/' + encodeURIComponent(sessionId) + '/document/' + seq;
}

// 只传会话和回复编号。刷新或打开历史链接也要以当前权限回读同一条回复。
export async function readPreview({ api, signal }, sessionId, seq) {
  if (!sessionId || ['.', '..'].includes(sessionId) || !(seq === 'latest' || /^[1-9]\d*$/.test(seq))) throw Error(tr('找不到可编辑的会话草稿'));
  const endpoint = 'v1/chat/sessions/' + encodeURIComponent(sessionId);
  const [transcript, state] = await Promise.all([
    api.request(endpoint, { signal }), api.request(endpoint + '/state', { signal }),
  ]);
  if (!state.ok || !transcript.ok) throw Error(state.error || transcript.error || tr('无法读取会话。'));
  const nodes = mapTranscript(transcript.data.events || []);
  const node = nodes.findLast(n => n.kind === 'assistant' && (seq === 'latest' || n.seq === Number(seq)) &&
    n.documentPreview?.content && !n.documentPreview.path && !n.documentPreview.repo);
  if (!node || state.data.sessionId !== sessionId || transcript.data.sessionId !== sessionId) {
    throw Error(tr('找不到可编辑的会话草稿'));
  }
  if (!editablePreview({ sessionId, state: state.data })) throw Error(tr('当前会话只读'));
  return { node, state: state.data };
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
  const fixed = route.fixed === 'doc-edit' ? 'chat-edit' : route.fixed;
  return Array.isArray(route.modes) && (!fixed || fixed === 'chat-edit') && route.modes.some(m =>
    (m.name === 'chat-edit' || m.name === 'doc-edit') && m.enabled && m.capabilities?.['doc-edit'] === true);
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
  if (!validDocumentPath(path)) {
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
