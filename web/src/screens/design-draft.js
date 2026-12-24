import { t as tr } from '../core/i18n.js';

// Keep requests alive across route changes. A new editor waits for the
// previous editor's final write before reading the same document.
const outstanding = new Map();

export function designDraft(ctx, repo, file, notify, changeSet) {
  if (!ctx.api?.designDraft) return null;
  const key = JSON.stringify([repo, file.path]);
  let revision, stored, timer, writing, fault = '', base = file.sha, dirty = false;
  const update = () => notify(file);
  function accept(content, at) {
    if (!at) throw new Error(tr('未收到草稿版本，请重新打开核对'));
    revision = at;
    stored = content;
    fault = '';
    update();
  }
  async function restore() {
    try {
      await outstanding.get(key);
      const r = await ctx.api.designDraft(repo, file.path);
      if (r?.status === 404) { revision = ''; return false; }
      const d = r?.data;
      if (!r?.ok || d?.repo !== repo || d?.path !== file.path || typeof d.content !== 'string' || !d.updatedAt) {
        throw new Error(r?.error || tr('草稿读取失败'));
      }
      base = d.baseSha || file.sha;
      file.next = d.content;
      accept(d.content, d.updatedAt);
      return true;
    } catch (e) {
      fault = e.message;
      update();
      return false;
    }
  }
  function reset() {
    clearTimeout(timer);
    dirty = false;
    revision = '';
    stored = undefined;
    base = file.sha;
    fault = '';
    update();
  }
  function check(r) {
    if (r?.status === 409) throw new Error(tr('草稿已在别处更改。请保留本页文字，重新打开核对'));
    if (!r?.ok) throw new Error(r?.error || tr('保存草稿失败'));
  }
  function fence() {
    if (revision === undefined) throw new Error(fault || tr('请等草稿读取完成'));
    return {expectedUpdatedAt: revision, baseSha: base};
  }
  async function remove() {
    fence();
    if (revision) {
      const url = 'v1/design-docs/draft/' + encodeURIComponent(repo) + '/' + encodeURIComponent(file.path);
      const r = await ctx.api.request(url + '?expectedUpdatedAt=' + encodeURIComponent(revision), { method: 'DELETE' });
      check(r);
    }
    reset();
  }
  async function drain() {
    while (dirty) {
      const next = file.next;
      dirty = false;
      if (next === file.content && base === file.sha) {
        await remove();
      } else {
        if (!next.trim()) throw new Error(tr('正文为空，已保留上次草稿'));
        const body = {repo, path: file.path, content: next, ...fence(), fieldManager: 'console:editor',
          reasonRef: changeSet?.() || 'design-edit:' + repo + '/' + file.path, summary: tr('编辑中的设计文档')};
        const r = await ctx.api.request('v1/design-docs/draft', {method: 'POST', body, keepalive: true});
        check(r);
        accept(next, r.data?.updatedAt);
      }
      if (file.next !== next) dirty = true;
    }
  }
  function flush() {
    clearTimeout(timer);
    if (writing) return writing;
    if (!dirty) return Promise.resolve(!fault);
    writing = Promise.resolve().then(drain).then(() => true, e => {
      dirty = true;
      fault = e.message;
      return false;
    }).finally(() => {
      if (outstanding.get(key) === writing) outstanding.delete(key);
      writing = null;
      update();
    });
    outstanding.set(key, writing);
    update();
    return writing;
  }
  function edited() {
    dirty = true;
    clearTimeout(timer);
    timer = setTimeout(flush, 350);
    update();
  }
  async function review(text) {
    if (file.next !== text || !await flush() || file.next !== text) throw new Error(fault || tr('草稿已变化，请重新对比'));
    if (base !== file.sha) {
      // Only reached after the user reviewed the diff with the latest HEAD.
      base = file.sha;
      dirty = true;
      if (!await flush()) throw new Error(fault);
    }
    if (!revision || stored !== text) throw new Error(tr('当前内容尚未保存为草稿'));
    return revision;
  }
  return {restore, edited, flush, review, reset, fence, accept,
    revision: () => revision, pending: () => !!writing || dirty,
    status() {
      if (fault) return tr('草稿未同步') + ' · ' + fault;
      if (writing || dirty) return tr('正在保存草稿…');
      if (revision === undefined) return tr('正在读取草稿…');
      if (revision && base !== file.sha) return tr('原文已更新。请先对比草稿与最新原文，再决定是否 Apply');
      return revision ? tr('草稿已保存，尚未 Apply') : tr('编辑时自动保存草稿');
    },
    async discard() {
      clearTimeout(timer);
      if (writing) await writing;
      await remove();
      file.next = file.content;
    },
  };
}
