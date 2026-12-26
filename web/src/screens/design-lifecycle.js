/* design-lifecycle.js —— 设计文档生命周期动作（停用 / 恢复 / 物理删除）。
 *
 * 用户裁决：停用后文档不再出现在搜索与目录里，直链仍可读；删除=可写用户二次确认后直接
 * 物理删除（记审计，不设审批环节）。写面走 POST /v1/design-docs/lifecycle（停用/恢复）与
 * DELETE /v1/design-docs/{repo}/{path}（删除），基线 sha 随请求携带（乐观锁，陈旧=409）。
 *
 * 确认走控制台自己的 confirmModal（内嵌宿主里 window.confirm/prompt 会被拦）。删除的两次确认
 * 在同一个对话里完成：先读到「不可恢复」的说明，再逐字输入文档名——名字对上之前确认键
 * 保持禁用（与对象删除同一口径 deleteNameMatches）。服务端另有同一道闸：未带 confirm=true
 * 的删除回 409 needsConfirm、零副作用，界面与 API 各自独立成立。 */
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { designListRoute } from './design-navigation.js';
import { confirmModal } from './modal.js';
import { deleteNameMatches } from './objects.js';
import { docStatusBadge, docEffectiveStatusOf, docBaseStatusOf, docStatusOf } from './design-status.js';

/** 生命周期动作的 fieldManager 约定串（apply_log 归属看它）。 */
export const lifecycleFieldManager = 'console:design-doc';

/** 删除确认的口令=文档名（去 .md、去目录）——须逐字输入才放行。 */
export function deleteConfirmWord(path) {
  return String(path || '').split('/').at(-1).replace(/\.md$/i, '');
}

/** 停用提示条：说明文档为何从搜索与目录消失，并给出恢复入口（纯函数，供 node 单测直测）。 */
export function designDisabledNoteHtml() {
  return '<div class="design-doc-disabled" role="status" data-dd-disabled-note><strong>' + esc(tr('已停用')) +
    '</strong><span>' + esc(tr('此文档不再出现在搜索与目录中，仅可通过直链访问。')) + '</span>' +
    '<button type="button" class="btn btn-secondary sm" data-dd-enable>' + esc(tr('恢复文档')) + '</button></div>';
}

/** 参考状态提示条：说明仅参考、不触发同步、不是需求/验收依据，并提供切回生效入口。 */
export function designReferenceNoteHtml() {
  return '<div class="design-doc-reference" role="status" data-dd-reference-note>' +
    docStatusBadge({ status: 'reference' }) +
    '<span>' + esc(tr('参考资料：默认显示为参考，仅作参考，不是需求或验收依据。')) + '</span>' +
    '<button type="button" class="btn btn-secondary sm" data-dd-set-status="active">' + esc(tr('设为生效')) + '</button></div>';
}

/** 草稿提示条：说明存在唯一待生效草稿，可继续编辑或丢弃回线上生效版本。 */
export function designDraftNoteHtml() {
  return '<div class="design-doc-draft" role="status" data-dd-draft-note>' +
    docStatusBadge({ status: 'draft' }) +
    '<span>' + esc(tr('存在待生效草稿：应用后成为新版本，丢弃则回到线上生效版本。')) + '</span>' +
    '<button type="button" class="btn btn-secondary sm" data-dd-discard-draft>' + esc(tr('丢弃草稿')) + '</button></div>';
}

/** 目录「已停用」视图开关（disabled=1 只看停用文档——找回并恢复它们的入口）。 */
export function designDisabledToggleHtml(filters, disabledView) {
  return '<a class="btn btn-ghost sm dd-disabled-toggle" data-dd-disabled="' + (disabledView ? '1' : '0') + '" href="#/' +
    esc(designListRoute({ ...filters, disabled: disabledView ? '' : '1', cursor: '' })) + '"' + (disabledView ? ' aria-current="page"' : '') + '>' +
    esc(tr(disabledView ? '返回在用文档' : '查看已停用文档')) + '</a>';
}

/** 文档页装配：清旧停用提示条 → 停用态挂新条（直链仍可读）→ 绑定生命周期动作。 */
export function mountDesignLifecycle(el, ctx, doc, hooks) {
  el.querySelector('[data-dd-disabled-note]')?.remove();
  el.querySelector('[data-dd-reference-note]')?.remove();
  el.querySelector('[data-dd-draft-note]')?.remove();
  const body = el.querySelector('[data-dd-body]');
  const disabled = doc.disabled === true || docStatusOf(doc) === 'disabled';
  const effective = docEffectiveStatusOf(doc);
  if (disabled) body?.insertAdjacentHTML('beforebegin', designDisabledNoteHtml());
  else if (effective === 'reference' || docBaseStatusOf(doc) === 'reference' || doc.referenceOnly) body?.insertAdjacentHTML('beforebegin', designReferenceNoteHtml());
  if (doc.draft || docStatusOf(doc) === 'draft') body?.insertAdjacentHTML('beforebegin', designDraftNoteHtml());
  bindDesignLifecycle(el, ctx, doc, hooks);
}

/** 确认对话（控制台 confirmModal；测试注入替身）。都解析为「用户是否放行」。 */
export const appDialogs = {
  disable: () => confirmModal({
    title: tr('停用文档'), confirmText: tr('停用'), danger: true,
    body: '<div class="lh-17">' + esc(tr('停用后此文档不再出现在搜索与目录中，直链仍可读。确定停用？')) + '</div>',
  }),
  delete: (word, target) => {
    const confirmP = confirmModal({
      initialFocus: '[data-dd-del-input]',
      title: tr('删除文档'), confirmText: tr('删除'), danger: true,
      body: '<div class="lh-17">' + esc(tr('将物理删除')) + '<b>' + esc(target) + '</b>' +
        esc(tr('（正文与元数据一并移除，不可恢复；历史版本仍在 Git）。请输入文档名确认：')) + '</div>' +
        '<input class="inp mono w-100 mt-25" data-dd-del-input placeholder="' + esc(word) + '" />',
    });
    // 对话节点在 confirmModal 返回前已挂上文档（showDialog 首个 await 之前 append）。
    const input = globalThis.document?.querySelector('[data-cc-modal] [data-dd-del-input]');
    const ok = globalThis.document?.querySelector('[data-cc-modal] [data-cc-modal-ok]');
    if (input && ok) {
      ok.disabled = true;
      input.addEventListener('input', () => { ok.disabled = !deleteNameMatches(input.value, word); });
    }
    return confirmP;
  },
  forceDelete: (refs, target) => confirmModal({
    title: tr('仍有引用的文档'), confirmText: tr('仍要删除'), danger: true,
    body: '<div class="lh-17">' + esc(tr('仍有引用指向')) + '<b>' + esc(target) + '</b>' +
      esc(tr('：')) + '<b>' + esc(refs) + '</b>' + esc(tr('。删除后这些引用将悬空，确定仍要删除？')) + '</div>',
  }),
  setStatus: (status) => confirmModal({
    title: status === 'reference' ? tr('设为参考') : tr('设为生效'), confirmText: status === 'reference' ? tr('设为参考') : tr('设为生效'),
    body: '<div class="lh-17">' + esc(status === 'reference'
      ? tr('设为参考后默认显示为参考，仅作参考资料，不触发系统同步；正文与版本保留。')
      : tr('设为生效后参与系统同步与需求/验收依据。')) + '</div>',
  }),
  discardDraft: () => confirmModal({
    title: tr('丢弃草稿'), confirmText: tr('丢弃草稿'), danger: true,
    body: '<div class="lh-17">' + esc(tr('丢弃后未 Apply 的草稿内容将移除，回到线上生效版本。')) + '</div>',
  }),
};

/**
 * 绑定文档页的生命周期动作（host 内：[data-dd-toggle-disabled] / [data-dd-enable] / [data-dd-delete]，
 * 状态写 [data-dd-export-status]）。停用先确认；恢复不确认；删除先过逐字文档名确认。
 * 成功后 reload() 重读（停用/恢复）或 deleted() 离开（删除）。
 */
export function bindDesignLifecycle(host, ctx, doc, { dialogs = appDialogs, reload, deleted } = {}) {
  if (!host || !doc?.repo || !doc.path || doc.readOnly || doc.repo === 'cored-builtin') return;
  const status = host.querySelector('[data-dd-export-status]');
  const say = (text) => { if (status) status.textContent = text; };
  const live = () => host.isConnected && !ctx.signal?.aborted;
  const body = () => ({ baseSha: doc.sha, fieldManager: lifecycleFieldManager,
    reasonRef: 'console:designdoc:' + doc.repo + '/' + doc.path });
  const run = async (label, call, after) => {
    say(tr(label));
    const res = await call();
    if (!live()) return;
    if (!res?.ok) {
      say(tr('未执行：') + String(res?.error || ('HTTP ' + (res?.status ?? '?'))));
      return;
    }
    say('');
    await after(res);
  };
  const setDisabled = async (disabled) => {
    if (disabled && !await dialogs.disable()) return;
    await run(disabled ? '正在停用…' : '正在恢复…',
      () => ctx.api.designDocLifecycle(disabled ? 'disable' : 'enable', doc.repo, doc.path, body(), ctx.signal), () => reload?.());
  };
  const setStatus = async (status) => {
    if (typeof dialogs.setStatus === 'function' && !await dialogs.setStatus(status)) return;
    await run(status === 'reference' ? '正在设为参考…' : '正在设为生效…',
      () => ctx.api.designDocLifecycle(status, doc.repo, doc.path, body(), ctx.signal), () => reload?.());
  };
  const discardDraft = async () => {
    if (typeof dialogs.discardDraft === 'function' && !await dialogs.discardDraft()) return;
    await run('正在丢弃草稿…', async () => {
      const url = 'v1/design-docs/draft/' + encodeURIComponent(doc.repo) + '/' + encodeURIComponent(doc.path) +
        (doc.draftUpdatedAt ? '?expectedUpdatedAt=' + encodeURIComponent(doc.draftUpdatedAt) : '');
      return ctx.api.request(url, { method: 'DELETE', signal: ctx.signal });
    }, () => reload?.());
  };
  host.querySelectorAll('[data-dd-set-status]').forEach(button => {
    button.addEventListener('click', () => void setStatus(button.getAttribute('data-dd-set-status') === 'active' ? 'active' : 'reference'));
  });
  host.querySelectorAll('[data-dd-discard-draft]').forEach(button => {
    button.addEventListener('click', () => void discardDraft());
  });
  host.querySelector('[data-dd-toggle-disabled]')?.addEventListener('click', () => void setDisabled(!(doc.disabled || docStatusOf(doc) === 'disabled')));
  host.querySelector('[data-dd-enable]')?.addEventListener('click', () => void setDisabled(false));
  host.querySelector('[data-dd-delete]')?.addEventListener('click', async () => {
    const word = deleteConfirmWord(doc.path);
    if (!await dialogs.delete(word, doc.repo + '/' + doc.path)) return;
    await run('正在删除…', async () => {
      const res = await ctx.api.designDocDelete(doc.repo, doc.path, body(), ctx.signal);
      if (res?.ok || res?.data?.needsForce !== true || typeof dialogs.forceDelete !== 'function') return res;
      const refs = [...(res.data.references || []), ...(res.data.objectReferences || [])]
        .map(r => r?.path || r?.object).filter(Boolean).join('、');
      if (!await dialogs.forceDelete(refs, doc.repo + '/' + doc.path)) return res;
      return ctx.api.designDocDelete(doc.repo, doc.path, { ...body(), force: true }, ctx.signal);
    }, () => deleted?.());
  });
}
