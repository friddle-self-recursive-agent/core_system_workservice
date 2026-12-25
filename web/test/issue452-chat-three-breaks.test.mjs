/* issue452-chat-three-breaks.test.mjs —— #452 浏览器实测三断点的源码侧单测锚。
 *
 * 背景会话 sc-20261209-173417-2286：浏览器 console chat 提交「修改 install-task 设计文档」，
 * M3 主链走通但三处断/坏。R-DOC-12 文档先行核对结论：B1（Enter 发送+乐观回显，chat.js
 * 11-26）、B3（版本漂移黄条 main.js 12-02 + DEPLOY_SYNC.md §6.3 一键重建脚本）与草稿入
 * pendingItems（#20/#318）均已在册且与现象不矛盾→文档无需改；实测断链根因是部署面旧 dist
 * （B3，属 deploy 链 pin/dist 同步，不在本仓源码范围），源码侧真实断链是 B2「去审批」裸跳。
 *
 * 本测试锚定源码侧可判定事实（零真实网络）：
 *   B1：composer 的 Enter（无 Shift）→doSend 绑定在场；doSend 成功前 push CHAT.pending
 *       （乐观回显 user 气泡）；Shift+Enter 不发送。
 *   B2：草稿产物「去审批」携带 draftKey 锚直达 approvalDetail；该锚经 parseHash 解码后
 *       被 findApprovalItem 精确命中（不再是裸跳 approvals 清单吃旧快照）；草稿与挂起 run
 *       同清单（pendingItems 同源）。
 *   B3：版本漂移黄条形态在场 + 一键重建通路脚本在场（部署闭环由 deploy 链出账）。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { targetApprovalRouteOf, targetArtifactHtml } from '../src/screens/chat-target.js';
import { draftKey, pendingItems } from '../src/screens/approvals-model.js';
import { findApprovalItem } from '../src/screens/approval-detail.js';
import { parseHash } from '../src/core/router.js';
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

/* ── B2：去审批携带草稿锚，直达审批详情 ── */
test('#452 B2 去审批不再裸跳：携带与 draftKey 同形的草稿锚', () => {
  const artifact = { kind: 'Proposal', scope: 'global', name: 'daily' };
  const route = targetApprovalRouteOf(artifact);
  const key = draftKey(artifact);
  assert.equal(key, 'draft|Proposal|global|daily');
  assert.equal(route, 'approvals/draft%7CProposal%7Cglobal%7Cdaily');
  const html = targetArtifactHtml(artifact);
  assert.match(html, /data-go="approvals\/draft%7CProposal%7Cglobal%7Cdaily"/,
    '去审批 chip 直达该草稿详情');
  assert.doesNotMatch(html, /data-go="approvals"/, '裸跳清单已退役（不吃旧快照）');
  assert.equal(targetApprovalRouteOf(null), '', '缺席 artifact=无锚，不造死链');
});

test('#452 B2 草稿锚经 parseHash 解码后被 approvalDetail 精确命中（闭环验证）', () => {
  const draft = { kind: 'Proposal', scope: 'global', name: 'daily', fieldManager: 'console:chat' };
  const store = {
    drafts: () => [draft],
    runs: () => [],
    proposals: () => [],
    events: () => [],
  };
  const ctx = { store };
  // 草稿与挂起 run 同清单（#20/#318 已在册）——pendingItems 含本草稿。
  const items = pendingItems(ctx);
  assert.ok(items.some((it) => it.kind === 'draft' && it.key === draftKey(draft)),
    '草稿进待批清单，与 pendingRuns 同源');
  // 路由段 decodeURIComponent → it.key 精确命中 findApprovalItem。
  const route = targetApprovalRouteOf(draft);
  const id = parseHash('#/' + route)[1]; // ['approvals', 'draft|Proposal|global|daily']
  assert.equal(id, draftKey(draft), 'parseHash 还原草稿键（单段整体编码，不被 / 切碎）');
  const hit = findApprovalItem(ctx, id);
  assert.ok(hit, '详情屏精确定位到该草稿（不是空态/旧快照清单）');
  assert.equal(hit.key, draftKey(draft));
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
