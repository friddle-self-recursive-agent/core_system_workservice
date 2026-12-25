/* design-inspection.test.mjs —— #280 功能巡检写入机械回归：
 * ① 三分类×scope 投影（异常/优化/失效 + engine/ui/docs/connector 标注 + 证据）；
 * ② 写入形态并稿（已有节=就地替换、缺席=文末追加；零改不吞正文）；
 * ③ 写入摘要与屏骨架形态；④ 路由/入口/导航三层接线（源码锚）。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  INSPECTION_CATEGORIES, INSPECTION_SCOPES,
  mergeInspectionSection, inspectionDraftSummary,
  inspectionCategoryHtml, inspectionBodyHtml, inspectionScreenHeadHtml,
} from '../src/screens/design-inspection.js';

const read = (p) => readFileSync(new URL('../' + p, import.meta.url), 'utf8');

const payload = {
  repo: 'core_design', path: 'workflows/run.md', sha: 'a1',
  summary: { counts: { '异常': 2, '优化': 1, '失效': 2 }, scopes: { engine: 1, ui: 3, docs: 1, connector: 0 }, total: 5 },
  findings: [
    { category: '异常', scope: 'ui', evidence: 'r1 审计 fail=1', suggestion: '按 VerifyReport/global/r1 逐项修复' },
    { category: '异常', scope: 'ui', evidence: 'r1 审计 evidence_missing=1', suggestion: '证据缺席页不判合格' },
    { category: '优化', scope: 'ui', evidence: 'r1 审计 P2=2', suggestion: 'P2 纳入优化批' },
    { category: '失效', scope: 'docs', evidence: '链接目标解析不到: ./gone.md', suggestion: '修正或移除失效引用' },
    { category: '失效', scope: 'engine', evidence: '对象键当前清点解析不到: Workflow/global/dead', suggestion: '核对是否已下线' },
  ],
  sectionMarkdown: '## 功能巡检\n\n### 异常\n\n- [ui] 修复\n',
};

test('#280 ①：三分类块 + scope 标注 + 证据在场；零命中分类诚实「本轮核对无」', () => {
  const body = inspectionBodyHtml(payload);
  for (const c of INSPECTION_CATEGORIES) assert.match(body, new RegExp('<b>' + c + '</b>'), '分类块：' + c);
  for (const s of INSPECTION_SCOPES) assert.ok(body.includes(s + ' '), 'scope 命中形态：' + s);
  assert.match(body, /异常 2/);
  assert.match(body, /证据：r1 审计 fail=1/, '证据随条款展示（判定必须有证据）');
  assert.match(body, /data-insp-land/, '写入按钮在场');
  const connOnly = inspectionCategoryHtml('失效', [{ category: '失效', scope: 'connector', suggestion: 'x' }]);
  assert.match(connOnly, /\[connector\] x/);
  const empty = inspectionCategoryHtml('优化', []);
  assert.match(empty, /本轮核对无/, '零命中');
});

test('#280 ②：mergeInspectionSection——已有节就地替换、缺席文末追加、空节零改', () => {
  const base = '# 标题\n\n正文一句。\n';
  assert.equal(mergeInspectionSection(base, ''), base, '空节零改');
  const appended = mergeInspectionSection(base, '## 功能巡检\n\n内容A\n');
  assert.match(appended, /正文一句。\n\n## 功能巡检/, '缺席=文末追加且保正文');
  const replaced = mergeInspectionSection(appended, '## 功能巡检\n\n内容B\n');
  assert.match(replaced, /内容B/);
  assert.ok(!replaced.includes('内容A'), '已有节=就地替换不叠罗汉');
  const withNext = mergeInspectionSection('# t\n\n## 功能巡检\n\n旧\n\n## 其他\n\n保留\n', '## 功能巡检\n\n新\n');
  assert.match(withNext, /## 其他[\s\S]*保留/, '后续节保留');
  assert.ok(!withNext.includes('旧'), '旧巡检节被替换');
});

test('#280 ③：写入摘要计数形态 + 屏骨架（repo/path 展示 + 写入卡槽）', () => {
  assert.equal(inspectionDraftSummary(payload), '#280 功能巡检写入：异常 2 · 优化 1 · 失效 2（分 scope 核对，来源可复核——请审阅后 Apply）');
  const head = inspectionScreenHeadHtml('core_design', 'workflows/run.md');
  assert.match(head, /core_design\/workflows\/run\.md/);
  assert.match(head, /data-insp-body/, '载荷卡槽在场');
  assert.match(head, /文档、界面、执行引擎和连接器/, '分 scope 形态展示');
});

test('#280 ④：接线源码锚——路由/屏/loader/工作台入口/读面', () => {
  const main = read('src/main.js');
  assert.match(main, /designInspection: \(\) => (?:loadWorkspaceScreen\()?import\('\.\/screens\/design-inspection\.js'\)/, 'loader 在册');
  assert.match(main, /\.route\('designdoc-inspection\/:repo\/:path', lazyScreen\('designInspection'\)\)/, '路由在册');
  const reader = read('src/screens/design-doc-reader.js'); // 设计文档工作台已从 misc.js 拆出
  assert.match(reader, /designdoc-inspection\//, '设计文档工作台入口 chip 在场');
  assert.match(reader, /功能巡检/, '入口形态');
  const scr = read('src/screens/design-inspection.js');
  assert.match(scr, /v1\/design-docs\/draft/, '草稿写通路词位在册（与 designdoc-edit 同一 request 直连口径）');
  assert.match(scr, /v1\/design-docs\/inspection\//, '巡检读面词位在册');
});

test('侧栏保留文档与会话入口，关注报告可通过深链访问', () => {
  const main = read('src/main.js');
  const treeSrc = main.match(/const NAV_TREE = \[[\s\S]*?\n  \},\n/);
  assert.ok(treeSrc, 'NAV_TREE 应可定位');
  assert.ok(!/💬|⑃|⧉/.test(treeSrc[0]), '零豆腐块');
  for (const w of ['（降级）', '（规则 1）']) assert.ok(!treeSrc[0].includes(w), '零黑话：' + w);
  /* #304：scheme 可调字段独立页退役——导航零入口，路由词从 NAV_TREE 移除（深链重定向到 Scheme 对象编辑器）。 */
  for (const r of ['designdoc', 'activity/sessions']) {
    assert.match(treeSrc[0], new RegExp("\\['" + r + "', "), '路由词保留：' + r);
  }
  assert.match(main, /\.route\('report', \(\) => router\.go\(ATTENTION_OBJECT_ROUTE\)\)/);
  for (const r of ['report', 'issues', 'audit', 'devops-usage']) {
    assert.ok(!treeSrc[0].includes("['" + r + "',"), '移除侧栏入口：' + r);
  }
  assert.ok(!treeSrc[0].includes("['scheme-tunable',"), '#304 退役：导航零 scheme-tunable 入口');
});
