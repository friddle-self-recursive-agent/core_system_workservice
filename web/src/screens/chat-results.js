import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { btn } from '../ui/kit.js';
import { renderMarkdown, splitFrontmatter } from '../render/md.js';
import { htmlModal, toast } from './modal.js';
import { CHAT } from './chat-state.js';
import { completedPreview, editablePreview, previewRoute, previewTarget } from './chat-document-change.js';
import { wfRunRouteOf } from './workflow-actions.js';

const modeNames = { talk: '对话', direct: '直接交互', task: '任务与工作流', 'doc-edit': '文档编辑', install: '安装', debug: '调试' };
export const modeName = name => tr(Object.hasOwn(modeNames, name) ? modeNames[name] : name);

export function intentHtml(n) {
  return '<div class="chat-intent">' + esc(modeName(n.from)) +
    '<span aria-hidden="true">→</span><strong>' + esc(modeName(n.mode)) + '</strong></div>';
}

function card(label, name, action) {
  return '<section class="chat-receipt"><div><span>' + esc(tr(label)) +
    '</span><strong dir="auto">' + esc(name) + '</strong></div>' + action + '</section>';
}

export function receiptHtml(n) {
  if (n.documentPreview) {
    const label = n.documentPreview.path ? tr('设计文档') : previewTarget(n.documentPreview, CHAT.state).label + ' · ' + tr('草稿');
    return card(label, n.documentPreview.title, btn(n.documentPreview.path ? '查看文档' : editablePreview(CHAT) ? '编辑草稿' : '预览草稿', { attrs: 'data-cc-preview-document="' + Number(n.seq) + '"' }));
  }
  if (n.proposedWorkflow) {
    return card('待确认的工作流', n.proposedWorkflow, btn('填入运行命令', { attrs: 'data-cc-prepare-run="' + Number(n.seq) + '"' }));
  }
  if (n.run && n.workflow) {
    return card('工作流运行', n.workflow + '  #' + n.run, btn('查看运行', { route: wfRunRouteOf(n.workflow, n.run) }));
  }
  return '';
}

export function previewDocument(doc, api, popup = false) {
  if (!doc?.content?.trim() && !(doc?.repo && doc?.path)) return;
  const seq = CHAT.lastNodes.find(n => n.documentPreview === doc)?.seq;
  const editable = !doc.path && seq > 0 && editablePreview(CHAT);
  if (!popup && editable && CHAT.ctx?.go) {
    CHAT.ctx.go(previewRoute(CHAT.sessionId, seq, doc));
    return;
  }
  const node = document.createElement('article');
  node.className = 'chat-md chat-document-preview';
  const render = body => {
    node.innerHTML = renderMarkdown(body);
    const heading = node.querySelector(':scope > h1:first-child');
    if (heading?.textContent.trim() === doc.title.trim()) heading.remove();
  };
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
