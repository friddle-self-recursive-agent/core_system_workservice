import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { diffLines, renderDiff, diffStats } from '../render/diff.js';

const text = value => esc(tr(value));
export const allowBatch = '允许本批全部文件';

export function batchReviewHtml(repo, changes) {
  let add = 0, del = 0;
  const files = changes.map(({path, old, content, next, baseSha}, i) => {
    const lines = diffLines(old ?? content ?? '', next);
    const stats = diffStats(lines);
    add += stats.add;
    del += stats.del;
    const at = path.lastIndexOf('/') + 1;
    return '<details class="doc-batch-file"' + (i === 0 ? ' open' : '') + '><summary>' +
      '<span><b>' + esc(path.slice(at)) + '</b><small>' + esc(path.slice(0,at)) + '</small></span>' +
      '<small>' + (baseSha ? esc(baseSha.slice(0,8)) : text('新增')) + '</small>' +
      '<span class="doc-batch-stats"><ins>+' + stats.add + '</ins><del>−' + stats.del + '</del></span>' +
      '</summary>' + renderDiff(lines, Infinity, Infinity) + '</details>';
  });
  return '<section class="ddedit-review doc-batch-review"><header><strong>' + esc(repo) + '</strong>' +
    '<span>' + changes.length + ' ' + text('份文档') + '</span><span class="doc-batch-stats"><ins>+' + add + '</ins><del>−' + del +
    '</del></span></header><p>' + text('仅允许本批所列版本。下一批需要重新确认。') + '</p>' +
    files.join('') + '<p>' + text('先检查全部文件。保存中遇到冲突会停止，已保存的版本保留。') + '</p></section>';
}

export function batchConfirmation(repo, changes) {
  return {title:tr('核对文档变更'), confirmText:tr(allowBatch), body:batchReviewHtml(repo,changes), initialFocus:'[data-cc-modal-cancel]'};
}

// The review key exists only in this invocation. Never fall back to single
// writes or automatically retry after a partial response.
export async function applyDocumentSet(ctx, repo, changes, sessionId, saved, options = {}) {
  const files = changes.map(({path, baseSha, next, expectedDraftAt}) =>
    ({path, baseSha:baseSha ?? '', content:next, expectedDraftAt}));
  const manifest = {repo, files, sessionId, fieldManager:options.fieldManager || 'console:doc-chat',
    reasonRef:options.reasonRef || 'doc-chat:' + repo};
  const send = extra => ctx.api.request('v1/design-docs/apply-batch', {
    method:'POST', body:{...manifest,...extra}, signal:ctx.signal, timeout:120000,
  });
  const fail = r => new Error((r.data?.path ? r.data.path + ' · ' : '') +
    (r.data?.error || r.error || tr('缺少保存回执，请核对历史')));
  const check = await send({dryRun:true});
  const review = check.data?.review;
  if (!check.ok || !review) throw fail(check);
  await options.beforeWrite?.();
  if (ctx.signal?.aborted) throw new Error(tr('操作已取消'));
  const r = await send({dryRun:false, decision:'allow', review});
  const receipts = r.data?.results || [];
  for (const [i,row] of receipts.entries()) {
    if (!row?.sha || row.path !== files[i]?.path) throw fail(r);
    saved(row.path, files[i].content, row.sha);
  }
  if (!r.ok || r.data?.review !== review || receipts.length !== files.length) throw fail(r);
}

export async function reviewedDraftFiles(ctx, drafts) {
  const repo = drafts[0].scope, changes = [];
  for (const d of drafts) {
    if (d.kind !== 'DesignDoc' || d.scope !== repo || d.stale || d.reasonRef !== drafts[0].reasonRef ||
      d.fieldManager !== drafts[0].fieldManager) throw new Error(tr('文档组已变化，请刷新后重新确认'));
    const [dr,face] = await Promise.all([ctx.api.designDraft(repo,d.name),ctx.api.designDoc(repo,d.name,ctx.signal)]);
    const draft = dr.data;
    const creating = face.status === 404 && draft?.baseSha === '';
    if (!dr.ok || draft?.repo !== repo || draft?.path !== d.name || !draft?.content?.trim() ||
        draft.reasonRef !== d.reasonRef || draft.fieldManager !== d.fieldManager ||
        !draft.updatedAt || (d.updatedAt && draft.updatedAt !== d.updatedAt) ||
        (!creating && (!face.ok || face.data?.readOnly || !face.data?.sha || face.data?.repo !== repo ||
          face.data?.path !== d.name || typeof face.data?.content !== 'string' || (draft.baseSha && draft.baseSha !== face.data.sha)))) {
      throw new Error(tr('请核对原文和草稿版本') + ' · ' + d.name);
    }
    changes.push({path:d.name, old:creating?'':face.data.content, baseSha:creating?'':face.data.sha,
      next:draft.content, expectedDraftAt:draft.updatedAt});
  }
  return changes;
}
