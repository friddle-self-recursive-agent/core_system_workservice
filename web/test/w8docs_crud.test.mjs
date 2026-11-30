/* w8docs_crud.test.mjs —— #114 文档库/标签屏 CRUD 机械锚（源码锚+纯函数混合）：
 * ① #/docs 屏头有「+ 新建 / 重读」，每行有「打开 / 编辑 / 删除」（凡在册对象列表页都有新建+删除+编辑入口）；
 * ② docs 行删除走 objects.js 同链（data-docs-del 词位 + rv 随行——逐字确认+expectRV 复用）；
 * ③ #/tags 详情行同口径（编辑 chip + data-tags-del）；
 * ④ 写链零旁路：docs/tags 屏 import objects.js 的 openDocCreateModal/openDocDeleteModal（不各屏自造）；
 * ⑤ 用户可见位零机制腔（R-UX-3 防复发）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const src = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');
const miscSrc = src('../src/screens/misc.js');
const tagsSrc = src('../src/screens/tags.js');
const objSrc = src('../src/screens/objects.js');
const wfSrc = src('../src/screens/workflows.js');
const wfManageSrc = src('../src/screens/workflow-manage.js');

test('#/docs 屏头 CRUD 入口：新建+重读；行级 打开+编辑+删除', () => {
  assert.match(miscSrc, /data-docs-create/, '屏头 + 新建');
  assert.match(miscSrc, /data-docs-reload/, '屏头 重读');
  assert.match(miscSrc, /data-docs-del="/, '行级删除词位');
  assert.match(miscSrc, /data-docs-del-rv="/, '行级删除携带 rv（乐观锁期望）');
  assert.match(miscSrc, /chipGo\(tr\('编辑'\), objRoute\(/, '行级编辑入口（对象工作台可达）');
  assert.match(miscSrc, /openDocCreateModal\(el, ctx,/, '新建=objects.js 同链（零自造）');
  assert.match(miscSrc, /openDocDeleteModal\(el, ctx,/, '删除=objects.js 同链（零自造）');
});

test('#/docs 屏：机制腔描述卡退役；URL tag 直链注记保留', () => {
  assert.doesNotMatch(miscSrc, /文档通过对话创建，无独立表单/, '旧「只能对话创建」断裂路径词退场');
  assert.doesNotMatch(miscSrc, /打开对话/, '拆断路径的「打开对话」提示退场（#114 期望：入口必须在本屏可达）');
  assert.match(miscSrc, /URL 直链 tag 过滤/, 'URL 直链 tag 注记保留（刷新可恢复）');
});

test('#/tags 详情行 CRUD 同口径 + 两栏屏头新建', () => {
  assert.match(tagsSrc, /data-tags-del="/, 'tag 详情行删除词位');
  assert.match(tagsSrc, /data-tags-del-rv="/, 'tag 详情行 rv 随行');
  assert.match(tagsSrc, /chipGo\(tr\('编辑'\), objRoute\(/, 'tag 详情行编辑入口');
  assert.match(tagsSrc, /data-tags-create/, '标签屏头 + 新建');
  assert.match(tagsSrc, /openDocCreateModal/, '新建复用 objects.js');
  assert.match(tagsSrc, /openDocDeleteModal/, '删除复用 objects.js');
});

test('#114 CRUD 基建单源：objects.js 导出共享弹窗与失败补注，跨屏零自造', () => {
  assert.match(objSrc, /export function openDocCreateModal/, '共享新建导出');
  assert.match(objSrc, /export function openDocDeleteModal/, '共享删除导出');
  assert.match(objSrc, /export function docWriteHintOf/, '失败补注导出');
  assert.match(objSrc, /export async function refreshSnapshotOf/, '快照现读单点导出');
  assert.match(objSrc, /deleteObject\(ref\.kind, ref\.scope, ref\.name, ref\.rv/, '删除=expectRV 乐观锁（既有链不旁路）');
  assert.match(objSrc, /'console:delete'/, '删除留痕 fieldManager 不旁路');
});

test('workflow 详情：头部 启停开关 + 可编辑 YAML + 删除（guard 收口）三入口在册', () => {
  assert.match(wfSrc, /data-wf-toggle/, '启停开关词位');
  assert.match(wfSrc, /spec\.enabled = toEnabled/, '开关=草稿改 spec.enabled');
  assert.match(wfSrc, /data-wf-yaml-edit/, 'YAML 声明=可编辑 textarea（只读退场）');
  assert.match(wfSrc, /data-wf-yaml-save/, 'YAML 保存=Apply');
  assert.match(wfSrc, /wfApplyPayloadOf\(wf, usedName, text\)/, '保存走 wfApplyPayloadOf（rv 乐观锁+留痕）');
  assert.match(wfSrc, /data-wf-delete/, '删除入口');
  assert.match(wfSrc, /deleteNameMatches\(typed, usedName\)/, '删除=对象名逐字二次确认');
  assert.match(wfSrc, /'console:workflow-delete'/, 'workflow 删除留痕 fieldManager');
  assert.match(wfSrc, /deleteObject\('Workflow', scope, usedName, rv/, '删除=expectRV 随行');
  assert.doesNotMatch(wfSrc, /yamlTextView/, '纯只读 yamlTextView 在 workflow 详情退场');
  assert.match(wfManageSrc, /undeletable/, 'guard=声明驱动');
});

test('#114 用户可见位零机制腔（R-UX-3 防复发新增串）', () => {
  for (const s of [wfSrc, wfManageSrc, miscSrc, tagsSrc]) {
    const lines = s.split('\n');
    lines.forEach((ln) => {
      if (!/tr\(|screenHead\(|sec-title|h-title/.test(ln)) return;
      if (/^\s*(\/\*|\*|\/\/)/.test(ln)) return; // 注释行豁免
      for (const w of ['投影', '快照聚合', 'patch 增量', 'GET /v1/', '∪', '零缓存', '单一写者', '归档行', '词形']) {
        if (ln.includes(w)) {
          const lit = ln.slice(Math.max(0, ln.indexOf(w) - 30), ln.indexOf(w) + 40);
          assert.ok(!/tr\(|h-title|screenHead\(|sec-title/.test(ln.slice(Math.max(0, ln.indexOf(w) - 60), ln.indexOf(w))) || ln.includes("'"), w + ' 疑似入串: ' + lit);
        }
      }
    });
  }
  assert.doesNotMatch(miscSrc, /tr\('[^']*(?:投影|上屏|落库|词形)/, 'misc 屏内串零机制腔');
  assert.doesNotMatch(tagsSrc, /tr\('[^']*(?:投影|上屏|落库|词形)/, 'tags 屏内串零机制腔');
  assert.doesNotMatch(wfManageSrc, /tr\('[^']*(?:投影|上屏|落库|词形)/, 'manage 屏内串零机制腔');
});
