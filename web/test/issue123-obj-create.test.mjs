/* issue123-obj-create.test.mjs —— #123 对象工作台 UX 修复机械验收：
 * ①新建=对话入口（描述→AI 起草→确认→Apply，表单=显式降级，同一 apply 写通路零双源）
 * ②主按钮暖近黑且全屏 ≤1 ③过滤收工具条 / 标题与计数去重 / 裸「1/16」清零
 * ④「可编辑」普遍态徽章噪音清零，只在受限/异常态显示。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  buildCreatePrompt, createDraftOf, createPreviewHtml, objectCreateChatHtml,
  objectSkeleton, applyPayloadOf, objlistRows, objlistScreenHtml, objEditScreenHtml,
} from '../src/screens/objects.js';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');
const OBJ_SRC = SRC('../src/screens/objects.js');

test('#123 ①对话新建首条指令：分类/作用域/名 + 描述 + 骨架，且要求整块 YAML', () => {
  const skeleton = objectSkeleton('Task', 'global', 'my-task', { requiredSections: ['背景'] });
  const p = buildCreatePrompt({ kind: 'Task', scope: 'global', name: 'my-task' }, '做周报归档', skeleton);
  assert.match(p, /请新建对象 Task/);
  assert.match(p, /作用域 global/);
  assert.match(p, /名称 my-task/);
  assert.match(p, /做周报归档/);
  assert.match(p, /```yaml[\s\S]*kind: Task[\s\S]*```/);
  assert.match(p, /完整 YAML 声明/);
  assert.match(p, /kind\/scope\/name 与骨架一致/, '零双源：产物键与骨架同源');
});

test('#123 ①草稿=最后一个合法 ```yaml 块；零命中=空串', () => {
  const rows = [
    { kind: 'user', text: '做周报归档' },
    { kind: 'assistant', text: '先说明思路，但无代码块' },
    { kind: 'assistant', text: '草案\n```yaml\nkind: Task\nmetadata:\n  name: my-task\nspec: {}\n```\n解释' },
  ];
  assert.equal(createDraftOf(rows), 'kind: Task\nmetadata:\n  name: my-task\nspec: {}');
  assert.equal(createDraftOf([]), '');
  assert.equal(createDraftOf([{ kind: 'assistant', text: '```js\ncode\n```' }]), '', '非 yaml 代码块');
});

test('#123 ①新建面板=对话入口 + 显式表单降级；确认 Apply 不抢页头主按钮', () => {
  const html = objectCreateChatHtml({ kindValues: ['Task', 'Goal'], kind: 'Task', scope: 'global' });
  assert.match(html, /data-occ-desc/, '描述入口');
  assert.match(html, /data-occ-send/, '发送描述');
  assert.match(html, /data-occ-preview-btn/, '生成草稿');
  /* T-UI-01（2026-12-04）黑话清洗：「（降级）」内部形态不展示——按钮改用户语言。 */
  assert.match(html, /data-occ-form[^>]*>改用表单新建</, '表单=显式降级入口');
  assert.match(html, /data-occ-transcript/, 'AI 起草转录可见');
  assert.doesNotMatch(html, /data-occ-apply/, '无草稿时不给确认按钮');
  assert.ok((html.match(/btn-primary/g) || []).length === 0, '对话面板零黑实底主按钮（全屏 ≤1 由页头新建持有）');
  const preview = createPreviewHtml('spec: {}\n', 'spec:\n  owner: me\n');
  assert.match(preview, /data-occ-apply/, '确认 Apply 唯一人点入口');
  assert.match(preview, /class="btn btn-secondary sm" data-occ-apply/, '确认走次操作，不增主按钮');
  assert.match(createPreviewHtml('', ''), /未含/);
});

test('#123 ①对话新建与表单新建共用同一 apply 载荷（rv=0 + 同字段管理器族）', () => {
  const form = applyPayloadOf({ kind: 'Task', scope: 'global', name: 'x', rv: 0 }, 'kind: Task\n', 'console:object-create', 'object-create:x');
  const chat = applyPayloadOf({ kind: 'Task', scope: 'global', name: 'x', rv: 0 }, 'kind: Task\n', 'console:object-chat-create', 'object-chat-create:x');
  assert.equal(chat.resourceVersion, form.resourceVersion, '新建恒 rv=0，同一校验闸门');
  assert.deepEqual(Object.keys(chat), Object.keys(form), '同载荷形状，零第二写通路');
  assert.match(OBJ_SRC, /applyPayloadOf\(\{ \.\.\.m, rv: 0 \}/, '对话入口经 applyPayloadOf 写apply');
  assert.match(OBJ_SRC, /data-obj-create-form/, '表单入口显式保留为降级');
  assert.match(OBJ_SRC, /openObjectCreateChat\(el, ctx\)/, '默认新建入口=对话');
});

test('#123 ②主按钮=暖近黑（.btn-primary 唯一），其余入口非主按钮', () => {
  const head = OBJ_SRC.slice(OBJ_SRC.indexOf("workspaceHeading(tr('对象工作台')"), OBJ_SRC.indexOf("objlistScreenHtml(view, listState"));
  assert.match(head, /class="btn btn-primary sm" data-obj-create/, '新建主按钮暖近黑');
  assert.equal((head.match(/btn-primary/g) || []).length, 1, '页头主按钮唯一');
  assert.match(head, /class="btn btn-secondary sm" data-obj-create-form/, '表单新建沿用次操作样式');
  const listHtml = objlistScreenHtml(
    { rows: [], total: 0, registered: 1, page: 1, pages: 1, pageSize: 20 },
    { kindValues: [], scopeValues: [], tagValues: [], q: '' }, null);
  assert.ok(!listHtml.includes('btn-primary'), '清单面除页头外零主按钮（秘密保存=次操作）');
});

test('#123 ③过滤收一行工具条 / 标题与在册计数去重 / 裸 1/16 清零', () => {
  const objs = [{ kind: 'Goal', scope: 'global', name: 'zeta', rv: 1 }];
  const ctx = { store: { kinds: () => [] } };
  const view = objlistRows(objs, { page: 1 }, ctx, new Map());
  const html = objlistScreenHtml(view, { kindValues: ['Goal'], scopeValues: ['global'], tagValues: [], q: '' }, null);
  assert.match(html, /class="obj-filter-bar"/, '过滤=一行工具条');
  assert.ok(!html.includes('>过滤<'), '独立「过滤」卡标题已收');
  assert.ok(!html.includes('>对象清单<'), '清单卡标题不与页头重复');
  assert.equal((html.match(/在册 1/g) || []).length, 1, '在册计数全屏只出这一处');
  assert.match(html, /data-objs-page="prev"[^>]*>上一页</);
  assert.match(html, /data-objs-page="next"[^>]*>下一页</);
  assert.match(html, /第 1 页 · 共 1 页 · 在册 1 个/, '计数形态替代裸 1/1');
  assert.doesNotMatch(html, /当前页\s*\d+\s*\/\s*\d+/, '裸「1/16」形态清零');
});

test('#123 ④「可编辑」常态零徽章，受限/异常态才显示', () => {
  const objs = [
    { kind: 'Goal', scope: 'global', name: 'normal', rv: 1 },
    { kind: 'Task', scope: 'global', name: 'locked', rv: 2 },
  ];
  const idx = new Map();
  idx.set('Goal|global|normal|1', { tags: [], service: 'global', content: 'kind: Goal\n' });
  idx.set('Task|global|locked|2', { tags: [], service: 'global', content: 'kind: Task\nspec:\n  lifecycle: archived\n' });
  const ctx = { store: { kinds: () => [] } };
  const view = objlistRows(objs, { page: 1 }, ctx, idx);
  const html = objlistScreenHtml(view, {}, null);
  assert.doesNotMatch(html, /class="chip[^"]*"[^>]*>可编辑</, '普遍态「可编辑」徽章不出现');
  assert.match(html, /已归档/, '受限态徽章仍显式');
  const g = objlistRows([objs[0]], { page: 1 }, ctx, idx).rows[0].editable;
  assert.equal(g.editable, true, '判定本身不变（只是常态不渲染徽章）');
  const editor = objEditScreenHtml(objs[0], 'kind: Goal\n', g, { rows: [], drafts: [], changed: false }, '');
  assert.doesNotMatch(editor, /可编辑/, '编辑屏常态同样零噪音');
});
