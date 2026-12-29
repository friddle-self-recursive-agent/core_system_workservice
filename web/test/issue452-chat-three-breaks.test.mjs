/* Chat submission, draft navigation and frontend version checks. */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { targetArtifactHtml } from '../src/screens/chat-target.js';
import { draftKey, pendingItems } from '../src/screens/approvals-model.js';
import { findApprovalItem, resolveDraftLink } from '../src/screens/approval-detail.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

/* ── B1：Enter 发送 + 乐观回显 ── */
test('#452 B1 composer Enter=发送（Shift+Enter=换行）：keydown 绑定在场', () => {
  const src = readFileSync(new URL('../src/screens/chat.js', import.meta.url), 'utf8');
  assert.match(src, /textTa\.addEventListener\('keydown'/, 'composer textarea 有 keydown 绑定');
  assert.match(src, /ev\.key === 'Enter' && !ev\.shiftKey/, 'Enter 且非 Shift 才发送');
  assert.match(src, /ev\.preventDefault\(\); doSend\(el, f\)/, 'Enter→doSend（换行交给 Shift+Enter）');
});

test('#452 B1 乐观回显：doSend 在请求返回前 push CHAT.pending 并立即重绘转录', () => {
  const src = readFileSync(new URL('../src/screens/chat-stream.js', import.meta.url), 'utf8');
  // 限定在 doSend 函数体内比较顺序（避开文件前部其它函数的 await）。
  const body = src.slice(
    src.indexOf('export async function doSend'),
    src.indexOf('export function failPending'),
  );
  const pushAt = body.indexOf('CHAT.pending.push({ text, requestId, at: Date.now()');
  const sendAt = body.indexOf('r = upload ? await f.sendFiles');
  const repaintAt = body.indexOf('applyIncremental(el, [])', pushAt + 1);
  assert.ok(pushAt > 0, '乐观回显：先记 pending');
  assert.ok(sendAt > 0 && pushAt < sendAt, 'pending 入账发生在 await send 之前（不是等回包才显示）');
  assert.ok(repaintAt > pushAt, '入账后立即重绘 user 待达气泡');
});

test('session draft links never become review actions, even on older servers', async () => {
  const draft = { kind: 'Proposal', scope: 'global', name: 'daily', fieldManager: 'console:chat', reasonRef: 'chat:example' };
  const other = { ...draft, name: 'submitted', fieldManager: 'console:doc-chat', summary: 'console:chat' };
  const key = draftKey(draft);
  const store = { drafts: () => [draft, other], runs: () => [], proposals: () => [], events: () => [] };
  const ctx = { store };
  assert.doesNotMatch(targetArtifactHtml(draft), /去审批|data-go="approvals/);
  assert.deepEqual(pendingItems(ctx).map(it => it.key), [draftKey(other)]);
  store.inbox = () => ({ approvals: { items: [{key}, {key:draftKey(other)}, {key:'run|daily#1'}] } });
  assert.equal(findApprovalItem(ctx, key), null);
  assert.deepEqual(pendingItems(ctx).map(it => it.key), [draftKey(other), 'run|daily#1']);
  ctx.api = { draft: async () => ({ok:true, data:draft}) };
  assert.deepEqual(await resolveDraftLink(ctx, key), {session:'example'});
  ctx.api.draft = async () => ({ok:true, data:other});
  assert.deepEqual((await resolveDraftLink(ctx, draftKey(other))).item.draft, other);
});

/* ── B3：版本漂移黄条 + 一键重建通路 ── */
test('#452 B3 版本不一致黄条在场 + 一键重建脚本在场（部署闭环由 deploy 链出账）', () => {
  const mainSrc = readFileSync(new URL('../src/main.js', import.meta.url), 'utf8');
  assert.match(mainSrc, /versionDrift\(build, runtime\)/, '构建 commit 与运行 commit 比对在场');
  assert.match(mainSrc, /版本不一致——部署未对齐/, '黄条形态在场（不静默）');
  const deployDoc = readFileSync(new URL('../DEPLOY_SYNC.md', import.meta.url), 'utf8');
  assert.match(deployDoc, /rebuild-console\.sh/, '一键重建脚本在册（§6.3）');
  assert.match(deployDoc, /bump-console-pin\.sh/, 'pin 跟随脚本在册（§6.2）');
});
