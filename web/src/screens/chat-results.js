import { documentPreviewArticle, setDocumentPreview } from './chat-document-preview.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { btn } from '../ui/kit.js';
import { renderMarkdown, splitFrontmatter } from '../render/md.js';
import { htmlModal, toast } from './modal.js';
import { CHAT } from './chat-state.js';
import { completedPreview, editablePreview, previewRoute, previewTarget } from './chat-document-change.js';
import { wfRunRouteOf } from './workflow-actions.js';

const modeNames = { chat: '对话', 'chat-edit': '文档编辑', 'chat-install-system': '安装组件', 'chat-system-control': '系统状态', talk: '对话', direct: '直接交互', task: '任务与工作流', 'doc-edit': '文档编辑', install: '安装', debug: '调试' };
export const modeName = name => tr(Object.hasOwn(modeNames, name) ? modeNames[name] : name);

export function intentHtml(n) {
  return '<div class="chat-intent">' + esc(modeName(n.from)) +
    '<span aria-hidden="true">→</span><strong>' + esc(modeName(n.mode)) + '</strong></div>';
}

function card(label, name, action) {
  return '<section class="chat-receipt"><div><span>' + esc(tr(label)) +
    '</span><strong dir="auto">' + esc(name) + '</strong></div>' + action + '</section>';
}

/** 卡片目标路由（纯函数）：设计文档、对象、服务、任务与运行都可点击打开。 */
export function cardHref(c) {
  const kind = String(c?.kind || '').toLowerCase();
  const ref = String(c?.ref || '').trim();
  const enc = (v) => encodeURIComponent(String(v == null ? '' : v));
  const design = (value) => {
    const m = /^DesignDoc\/([^/]+)\/(.+)$/.exec(String(value || '').trim());
    return m ? '#/designdoc/' + enc(m[1]) + '/' + enc(m[2]) : '';
  };
  if (ref) {
    const d = design(ref);
    if (d) return d;
    const parts = ref.split('/');
    if (parts.length === 3 && /^[A-Z]/.test(parts[0])) return '#/obj/' + enc(parts[0]) + '/' + enc(parts[1]) + '/' + enc(parts[2]);
  }
  if (kind === 'surface') {
    const id = String(c.surfaceId || c.ref || '').trim();
    return /^srf_[A-Za-z0-9_-]{6,80}$/.test(id) ? '?surface=' + enc(id) : '';
  }
  if (kind === 'run' || kind === 'workflow' || kind === 'task') {
    if (c.workflow && Number(c.run) > 0) return '#/wf/' + enc(c.workflow) + '/r/' + Number(c.run);
    if (kind === 'workflow' && (c.name || c.title)) return '#/wf/' + enc(c.name || c.title);
  }
  if (kind === 'doc') {
    const d = design(ref);
    if (d) return d;
    if (c.name) return '#/obj/' + enc(c.kindName || 'Doc') + '/' + enc(c.scope || 'global') + '/' + enc(c.name);
    return '#/designdoc';
  }
  if (c.name) return '#/obj/' + enc(c.kindName || (kind === 'service' ? 'ServiceDesc' : 'Doc')) + '/' + enc(c.scope || 'global') + '/' + enc(c.name);
  if (c.workflow && Number(c.run) > 0) return '#/wf/' + enc(c.workflow) + '/r/' + Number(c.run);
  return '';
}

/** 内部文档、服务、任务与运行的点击卡片组。 */
export function cardsHtml(cards) {
  const rows = (Array.isArray(cards) ? cards : []).filter((c) => c && typeof c === 'object').slice(0, 20);
  if (!rows.length) return '';
  return '<div class="chat-cards">' + rows.map((c) => {
    const kind = String(c.kind || 'object');
    const title = String(c.title || c.name || c.ref || c.workflow || kind);
    const sub = [c.summary, c.workflow && c.run ? c.workflow + ' #' + c.run : ''].filter(Boolean).join(' · ');
    const kindLabel = { doc: '文档', service: '服务', task: '任务', run: '运行', workflow: '工作流', object: '对象', surface: '界面' }[kind] || kind;
    const inner = '<span class="chat-card-kind">' + esc(tr(kindLabel)) + '</span>' +
      '<span class="chat-card-title">' + esc(title) + '</span>' +
      (sub ? '<span class="chat-card-sub">' + esc(sub) + '</span>' : '');
    const href = cardHref(c);
    return href ? '<a class="chat-card" href="' + esc(href) + '">' + inner + '</a>'
      : '<div class="chat-card">' + inner + '</div>';
  }).join('') + '</div>';
}

function modeProposalHtml(p) {
  const target = String(p.mode || '');
  const title = modeName(target);
  const doc = p.doc && typeof p.doc === 'object' ? p.doc : null;
  const docRef = doc && (doc.ref || (doc.repo && doc.path ? 'DesignDoc/' + doc.repo + '/' + doc.path : '')) || '';
  return '<section class="chat-receipt chat-mode-ask"><div><span>' + esc(tr('建议切换模式')) +
    '</span><strong dir="auto">' + esc(title) + '</strong>' +
    (docRef ? '<div class="small faint" data-cc-mode-doc-label>' + esc(String(doc.path || docRef)) + '</div>' : '') +
    (p.reason ? '<div class="small faint">' + esc(String(p.reason)) + '</div>' : '') + '</div>' +
    '<button type="button" class="btn btn-primary sm" data-cc-mode-switch="' + esc(target) +
    '" data-cc-mode-reason="' + esc(String(p.reason || '')) + '"' +
    (docRef ? ' data-cc-mode-doc="' + esc(docRef) + '"' : '') + '>' + esc(tr('切换到')) + ' ' + esc(title) + '</button></section>';
}

export function receiptHtml(n) {
  const parts = [];
  if (Array.isArray(n.cards) && n.cards.length) parts.push(cardsHtml(n.cards));
  if (n.modeProposal && typeof n.modeProposal === 'object' && n.modeProposal.mode) parts.push(modeProposalHtml(n.modeProposal));
  if (n.modeSwitch && typeof n.modeSwitch === 'object' && n.modeSwitch.mode) {
    parts.push('<div class="chat-mode-note small">' + esc(tr('已切换模式：')) + esc(modeName(n.modeSwitch.mode)) + '</div>');
  }
  if (n.documentPreview) {
    const label = n.documentPreview.path ? tr('设计文档') : previewTarget(n.documentPreview, CHAT.state).label + ' · ' + tr('草稿');
    parts.push(card(label, n.documentPreview.title, btn(n.documentPreview.path ? '查看文档' : editablePreview(CHAT) ? '编辑草稿' : '预览草稿', { attrs: 'data-cc-preview-document="' + Number(n.seq) + '"' })));
  }
  if (n.proposedWorkflow) {
    parts.push(card('待确认的工作流', n.proposedWorkflow, btn('填入运行命令', { attrs: 'data-cc-prepare-run="' + Number(n.seq) + '"' })));
  }
  if (n.run && n.workflow) {
    parts.push(card('工作流运行', n.workflow + '  #' + n.run, btn('查看运行', { route: wfRunRouteOf(n.workflow, n.run) })));
  }
  return parts.join('');
}

export function previewDocument(doc, api, popup = false) {
  if (!doc?.content?.trim() && !(doc?.repo && doc?.path)) return;
  const seq = CHAT.lastNodes.find(n => n.documentPreview === doc)?.seq;
  const editable = !doc.path && seq > 0 && editablePreview(CHAT);
  if (!popup && editable && CHAT.ctx?.go) {
    CHAT.ctx.go(previewRoute(CHAT.sessionId, seq, doc));
    return;
  }
  const node = documentPreviewArticle();
  const render = body => setDocumentPreview(node, renderMarkdown(body), doc.title);
  if (doc.repo && doc.path) {
    node.textContent = tr('正在读取文档…');
    const controller = new AbortController();
    const modal = htmlModal({ title: doc.title, wide: true, node });
    void Promise.resolve().then(() => api.designDoc(doc.repo, doc.path, controller.signal)).then(r => {
      if (controller.signal.aborted) return;
      if (!r?.ok || typeof r.data?.content !== 'string') {
        node.textContent = tr('无法读取文档，请检查权限或稍后重试。');
        return;
      }
      const content = splitFrontmatter(r.data.content).body;
      if (content.trim()) render(content);
      else node.textContent = tr('本文档暂无正文。');
    }).catch(() => { node.textContent = tr('无法读取文档，请检查权限或稍后重试。'); });
    return modal.finally(() => controller.abort());
  }
  render(doc.content);
  const footer = editable ? btn('确认', { variant: 'primary', route: previewRoute(CHAT.sessionId, seq, doc), title: tr('编辑草稿') }) : '';
  return htmlModal({ title: doc.title, wide: true, node, footer });
}

// The initial history read is passive. Only an in-flight send (including the
// home page handoff) or a new turn after the cursor may open a preview.
export function freshDocument(nodes, afterSeq) {
  if (afterSeq == null) return;
  const reply = completedPreview(nodes);
  if (reply && (reply.seq > afterSeq || nodes.at(-1).seq > afterSeq)) return reply.documentPreview;
}

export function prepareRun(root, workflow) {
  const field = root.querySelector('[data-cc-text]');
  if (!field || field.disabled || !workflow) return;
  if (field.value.trim()) {
    const note = root.querySelector('[data-cc-note]');
    if (note) note.textContent = tr('输入框中还有草稿，请先处理。');
  } else {
    field.value = '执行工作流 ' + workflow;
    field.dispatchEvent(new field.ownerDocument.defaultView.Event('input', { bubbles: true }));
  }
  field.focus();
}

// Only structured receipts received while this chat is open may raise a toast.
export function taskNotice(event, previousSeq) {
  const data = event?.data;
  if (event?.type !== 'assistant/task' || !data?.completedEvent || !Number.isSafeInteger(data.run) ||
      data.run < 1 || !Number.isSafeInteger(event.seq) || !Number.isSafeInteger(previousSeq) ||
      event.seq <= previousSeq || !data.workflow) return null;
  const failed = ['failed', 'error'].includes(data.runStatus);
  const canceled = ['cancelled', 'canceled'].includes(data.runStatus);
  if (!failed && !canceled && !['converged', 'done', 'ok', 'success'].includes(data.runStatus)) return null;
  const title = failed ? tr('运行失败') : canceled ? tr('运行已取消') : tr('运行已完成');
  const href = '#' + wfRunRouteOf(data.workflow, data.run);
  return { kind: failed || canceled ? 'error' : 'accent',
    html: esc(title) + ' <a href="' + esc(href) + '" target="_blank" rel="noopener">' +
      esc(tr('查看运行')) + ' #' + data.run + '</a>' };
}

export function showTaskNotices(incoming, previousSeq) {
  if (!Number.isSafeInteger(previousSeq)) return;
  for (const event of incoming) {
    const notice = taskNotice(event, previousSeq);
    if (notice) void toast(notice.html, notice.kind);
  }
}
