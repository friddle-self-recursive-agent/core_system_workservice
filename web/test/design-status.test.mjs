// design-status.test.mjs —— 文档统一状态/版本徽标、手动状态切换、草稿丢弃、环境状态展示。
import assert from 'node:assert/strict';
import test from 'node:test';
import { Window } from 'happy-dom';
import { docStatusOf, docEffectiveStatusOf, docStatusBadge, docVersionBadge, docStatusChips, docTypeBadge, docRoleBadge, docTypeLabel, docRoleLabel } from '../src/screens/design-status.js';
import { designCatalogueHtml, designDocActionsHtml } from '../src/screens/misc.js';
import { bindDesignLifecycle, designReferenceNoteHtml, designDraftNoteHtml, lifecycleFieldManager } from '../src/screens/design-lifecycle.js';
import { systemEnvironmentsHtml } from '../src/screens/system-management.js';
import { shellHtml } from '../src/screens/designdoc-edit.js';

function host(t, html) {
  const win = new Window();
  t.after(() => win.close());
  const root = win.document.body;
  root.innerHTML = html;
  return { win, root };
}

test('后端状态模型映射为共享 chip 徽标（active/draft/reference/disabled，无裸色值）', () => {
  assert.equal(docStatusOf({ status: 'draft', effectiveStatus: 'reference' }), 'draft');
  assert.equal(docEffectiveStatusOf({ status: 'draft', effectiveStatus: 'reference' }), 'reference');
  // 兼容旧响应：仅字段推导时以 disabled > draft > reference > active 为序
  assert.equal(docStatusOf({ disabled: true, draft: true, referenceOnly: true }), 'disabled');
  assert.equal(docStatusOf({ draft: true, referenceOnly: true }), 'draft');
  assert.equal(docStatusOf({ referenceOnly: true }), 'reference');
  assert.equal(docStatusOf({}), 'active');
  const active = docStatusBadge({ status: 'active' });
  const draft = docStatusBadge({ status: 'draft' });
  const ref = docStatusBadge({ status: 'reference' });
  const dis = docStatusBadge({ status: 'disabled' });
  assert.match(active, /class="chip ok tiny"/);
  assert.match(active, />生效</);
  assert.match(draft, /class="chip warn tiny"/);
  assert.match(draft, />草稿</);
  assert.match(ref, /class="chip acc tiny"/);
  assert.match(ref, /data-dd-status="reference"[^>]*>参考</);
  assert.match(ref, /title="参考：仅作参考，不触发系统同步"/);
  assert.match(dis, /class="chip mute tiny"/);
  assert.match(dis, />已停用</);
  assert.match(docVersionBadge({ version: '0123456789abcdef' }), /v01234567/);
  assert.equal(docVersionBadge({}), '');
  const chips = docStatusChips({ status: 'reference', docType: 'EnvironmentDoc', version: 'abcdef012345', docScope: 'devops', environments: ['test'] });
  assert.match(chips, /data-dd-status="reference"/);
  assert.match(chips, /data-dd-doctype="EnvironmentDoc"[^>]*>环境文档</);
  assert.match(chips, /data-dd-doctype-id="EnvironmentDoc"/);
  assert.match(chips, /data-dd-version/);
  assert.match(chips, /data-dd-docscope/);
  assert.match(chips, /环境 test/);
});

test('目录行展示后端返回的状态/版本/环境徽标与已停用视图', () => {
  const data = { items: [
    { repo: 'docs', path: 'a.md', title: 'A', status: 'draft', effectiveStatus: 'reference', version: '12345678abcdef', environments: ['test'] },
    { repo: 'docs', path: 'b.md', title: 'B', status: 'reference', effectiveStatus: 'reference', version: 'abcdef12345678', referenceOnly: true },
    { repo: 'docs', path: 'c.md', title: 'C', status: 'disabled', disabled: true },
  ], count: 3 };
  const html = designCatalogueHtml(data, {});
  assert.match(html, /data-dd-status="draft"[^>]*>草稿</);
  assert.match(html, /data-dd-status="reference"[^>]*>参考/);
  assert.match(html, /data-dd-status="disabled"[^>]*>已停用</);
  assert.match(html, /v12345678/);
  assert.match(html, /环境 test/);
});

test('文档页手动状态动作：参考/生效切换与草稿丢弃由后端字段驱动', () => {
  const active = designDocActionsHtml({ repo: 'team', path: 'systems/app/docs/a.md', status: 'active', effectiveStatus: 'active' });
  assert.match(active, /data-dd-set-status="reference"[^>]*>设为参考</);
  assert.match(active, /data-dd-toggle-disabled[^>]*>停用文档</);
  assert.doesNotMatch(active, /data-dd-discard-draft/);
  const refDraft = designDocActionsHtml({
    repo: 'team', path: 'systems/app/docs/a.md', status: 'draft', effectiveStatus: 'reference', referenceOnly: true,
    draft: true, draftUpdatedAt: '2026-12-26T00:00:00Z', sha: 'abcdef012345',
  });
  assert.match(refDraft, /data-dd-set-status="active"[^>]*>设为生效</);
  assert.match(refDraft, /data-dd-discard-draft[^>]*>丢弃草稿</);
  assert.match(designReferenceNoteHtml(), /data-dd-reference-note/);
  assert.match(designReferenceNoteHtml(), /仅作参考/);
  assert.match(designReferenceNoteHtml(), /data-dd-set-status="active"[^>]*>设为生效</);
  assert.match(designDraftNoteHtml(), /data-dd-draft-note/);
  assert.match(designDraftNoteHtml(), /data-dd-discard-draft/);
  // 只读/内置文档不提供写操作
  assert.doesNotMatch(designDocActionsHtml({ repo: 'cored-builtin', path: 'README.md', status: 'active' }), /data-dd-set-status/);
});

test('绑定：手动切换状态发 lifecycle 动作，丢弃草稿携带草稿版本回退线上', async t => {
  const html = designDocActionsHtml({ repo: 'team', path: 'systems/app/docs/a.md', status: 'active', effectiveStatus: 'active', draft: true, draftUpdatedAt: '2026-12-26T00:00:00Z', sha: 'sha-1' }) +
    designReferenceNoteHtml() + designDraftNoteHtml();
  const { root } = host(t, html);
  const calls = [];
  const api = {
    designDocLifecycle: async (action, repo, path, body) => { calls.push({ method: 'POST', action, repo, path, body }); return { ok: true, data: {} }; },
    request: async (url, opts) => { calls.push({ method: opts.method, url }); return { ok: true, data: {} }; },
  };
  let reloads = 0, asked = [];
  const doc = { repo: 'team', path: 'systems/app/docs/a.md', sha: 'sha-1', status: 'active', effectiveStatus: 'active', draft: true, draftUpdatedAt: '2026-12-26T00:00:00Z' };
  bindDesignLifecycle(root, { api }, doc, {
    dialogs: { setStatus: async (s) => { asked.push(s); return true; }, discardDraft: async () => true, disable: async () => true, delete: async () => false },
    reload: () => { reloads++; },
  });
  root.querySelector('[data-dd-set-status="reference"]').click();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(asked[0], 'reference');
  assert.deepEqual(calls[0], { method: 'POST', action: 'reference', repo: 'team', path: 'systems/app/docs/a.md',
    body: { baseSha: 'sha-1', fieldManager: lifecycleFieldManager, reasonRef: 'console:designdoc:team/systems/app/docs/a.md' } });
  assert.equal(reloads, 1);
  root.querySelector('[data-dd-discard-draft]').click();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(calls[1].method, 'DELETE');
  assert.match(calls[1].url, /^v1\/design-docs\/draft\/team\/systems%2Fapp%2Fdocs%2Fa\.md\?expectedUpdatedAt=2026-12-26T00%3A00%3A00Z$/);
  assert.equal(reloads, 2);
  assert.match(root.querySelector('[data-dd-export-status]').textContent, /^$/);
});

test('编辑器显示状态槽位；系统详情展示多环境状态与环境文档引用', () => {
  const shell = shellHtml('team', 'systems/app/docs/a.md', '', '');
  assert.match(shell, /data-dde-status/);
  const multi = systemEnvironmentsHtml([
    { name: 'dev', status: 'synced', docs: ['DesignDoc/team/systems/app/docs/env-dev.md'] },
    { name: 'test', status: 'pending', docs: ['DesignDoc/team/systems/app/docs/env-test.md'] },
  ]);
  assert.match(multi, /data-system-environments data-multi="1"/);
  assert.match(multi, /多环境状态/);
  assert.match(multi, /class="chip ok tiny"[^>]*data-env="dev"[^>]*>dev · synced</);
  assert.match(multi, /class="chip warn tiny"[^>]*data-env="test"[^>]*>test · pending</);
  assert.match(multi, /title="DesignDoc\/team\/systems\/app\/docs\/env-dev.md"/);
  const single = systemEnvironmentsHtml([{ name: 'dev', status: 'synced' }]);
  assert.match(single, /data-multi="0"/);
  assert.doesNotMatch(single, /多环境状态/);
  assert.equal(systemEnvironmentsHtml([]), '');
});

test('系统详情展示 waiting 的波次/队列/合并修订与环境状态', async () => {
  const { systemDetail } = await import('../src/screens/system-management.js');
  const html = systemDetail({ name: 'shop', state: 'waiting', wave: 'dev', queuePosition: 2, queuedRevisions: 3, latestRevision: 'rev-1234567890', environments: [{ name: 'dev', status: 'synced' }], scopes: ['core'] }, {}, [{ state: 'waiting', label: '等待同步中', next: ['syncing'] }], null);
  assert.match(html, /data-system-queue/);
  assert.match(html, /等待同步/);
  assert.match(html, /波次.*dev/);
  assert.match(html, /队列.*2/);
  assert.match(html, /合并修订.*3/);
  assert.match(html, /rev-12345678/);
  assert.match(html, /data-env="dev"[^>]*>dev · synced</);
});

test('文档类型与约束级别徽标：各类型展示自己的文档类型和类型标识', () => {
  assert.equal(docTypeLabel('SkillDoc'), '技巧文档');
  assert.equal(docTypeLabel('EnvironmentDoc'), '环境文档');
  assert.equal(docTypeLabel('NotesDoc'), '注意事项');
  assert.equal(docTypeLabel('DevDetailsDoc'), '开发细节');
  assert.equal(docTypeLabel('UnknownType'), 'UnknownType');
  assert.equal(docRoleLabel('rule'), '规则必须');
  assert.equal(docRoleLabel('auxiliary'), '辅助');
  assert.match(docTypeBadge({ docType: 'SkillDoc' }), /data-dd-doctype="SkillDoc"[^>]*>技巧文档</);
  assert.match(docTypeBadge({ docType: 'SkillDoc' }), /data-dd-doctype-id="SkillDoc"[^>]*>SkillDoc</);
  // 参考文档的状态徽标已表达「参考」，不再重复角色徽标
  assert.equal(docRoleBadge({ docType: 'SkillDoc', docRole: 'reference', status: 'reference' }), '');
  // 规则与辅助文档展示自身约束级别
  assert.match(docRoleBadge({ docType: 'Desc', docRole: 'rule', status: 'active' }), /data-dd-role="rule"[^>]*>规则必须</);
  assert.match(docRoleBadge({ docType: 'NotesDoc', docRole: 'auxiliary', status: 'reference' }), /data-dd-role="auxiliary"[^>]*>辅助</);
  // 旧服务端缺少 docRole 时按类型回退识别
  assert.match(docRoleBadge({ docType: 'DevDetailsDoc', status: 'reference' }), /data-dd-role="auxiliary"/);
});
