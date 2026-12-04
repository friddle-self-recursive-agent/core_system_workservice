/* designdoc-edit.test.mjs —— 修改文档详情页（2026-12-04 用户令：标准 chat 三栏）。
 *
 * 用户原话：「修改文档点击到修改文档详情页。chat的标准界面。左中右 左边是原文件。
 * 中间是对话。右边是metadata ref 相关性信息 其中左有按钮expand 右边右按钮expand」
 *
 * 机械验收：①左/中/右三栏各就位；②左右各有 expand 按钮（切 class 不重绘中栏）；
 * ③左侧原文件 HEAD 只读；④右侧 metadata/ref/相关性三块，相关性取服务端 score 不前端造；
 * ⑤引用锚只收明确词形，不把自然语言猜成 ref。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { setLocale } from '../src/core/i18n.js';
import {
  focusClass, refsOfDoc, docRefsHtml, relevanceHtml, originalHtml, shellHtml, sideHtml,
  midEllipsis, readFocus, writeFocus,
} from '../src/screens/designdoc-edit.js';
import { panelHtml, transcriptHtml } from '../src/screens/doc-chat.js';

setLocale('zh');

const DOC = `---
apiVersion: core/v1
kind: DesignDoc
metadata:
  name: impl/self-recursive-core.md
  tags: [design, impl]
  refs:
    - id: Provider/global/feishu
      type: core
    - Workflow/global/gh-issue-trigger
spec: {}
---
# 自递归核心

用 Provider/global/feishu 发通知；也提到 standalone 单词 provider 不应算引用。
`;

test('focusClass：左/右焦点词形闭合，未知值=默认三栏', () => {
  assert.equal(focusClass('left'), 'focus-left');
  assert.equal(focusClass('right'), 'focus-right');
  assert.equal(focusClass(''), '');
  assert.equal(focusClass('middle'), '');
  assert.equal(focusClass(undefined), '');
});

test('refsOfDoc：frontmatter refs + 正文显式对象键，去重、不猜自然语言', () => {
  const refs = refsOfDoc(DOC);
  assert.ok(refs.includes('Provider/global/feishu'), 'refs 块的 id 要收');
  assert.ok(refs.includes('Workflow/global/gh-issue-trigger'), 'refs 块标量要收');
  assert.equal(refs.filter((r) => r === 'Provider/global/feishu').length, 1, '重复只留一条');
  assert.equal(refs.some((r) => r.toLowerCase() === 'provider'), false, '自然语言单词不算引用');
  assert.deepEqual(refsOfDoc('# 没有 frontmatter 也没有对象键'), []);
});

test('docRefsHtml / relevanceHtml：可解析=可点，score 用服务端值，空态诚实', () => {
  const refs = docRefsHtml(refsOfDoc(DOC));
  assert.ok(refs.includes('data-go="obj/Provider/global/feishu"'), '明确对象键可点进对象页');
  assert.match(docRefsHtml([]), /未声明可解析的引用锚/);
  const rel = relevanceHtml([
    { kind: 'ServiceDesc', scope: 'self-recursive-core', name: 'self-recursive-core', score: 25, why: '标题/关键词重合' },
  ]);
  assert.match(rel, /25\.0/, 'score 显示一位小数（服务端 B2 标度）');
  assert.match(rel, /标题\/关键词重合/);
  assert.ok(rel.includes('data-go="obj/ServiceDesc/self-recursive-core/self-recursive-core"'));
  assert.match(relevanceHtml([]), /不编造相关度/);
});

test('originalHtml：HEAD 只读原文件 + markdown 正文 + 原文折叠', () => {
  const html = originalHtml(DOC, 'abcdef123456');
  assert.match(html, /abcdef12/, 'HEAD sha 截断显示');
  assert.match(html, /只读原文/);
  assert.match(html, /自递归核心/, 'markdown 正文要渲染');
  assert.match(html, /<details/, '原文（含 frontmatter）可折叠');
  assert.match(originalHtml('', ''), /正文暂不可读/);
});

test('shellHtml：三栏 + 左右 expand 按钮 + 返回深链（repo/path 整段编码）', () => {
  const html = shellHtml('core_system_instance', 'impl/self-recursive-core.md', '');
  for (const pane of ['ddedit-left', 'ddedit-mid', 'ddedit-right']) {
    assert.ok(html.includes(pane), pane + ' 缺失');
  }
  assert.equal((html.match(/data-dde-expand=/g) || []).length, 2, '左右各一个 expand');
  assert.ok(html.includes('data-go="designdoc/core_system_instance/impl%2Fself-recursive-core.md"'), '返回工作台深链');
  assert.match(html, /ddedit-grid/, '默认三栏 class');
  assert.match(shellHtml('r', 'p.md', 'left'), /focus-left/);
  assert.match(shellHtml('r', 'p.md', 'right'), /focus-right/);
  assert.match(sideHtml(), /data-dde-meta/);
  assert.match(sideHtml(), /data-dde-refs/);
  assert.match(sideHtml(), /data-dde-rel/);
});

test('CSS 与接线断言：展开只切 class；中栏挂载 doc-chat；相关性走 context/find', () => {
  const css = readFileSync(new URL('../styles/screens.css', import.meta.url), 'utf8');
  assert.match(css, /\.ddedit-grid\.focus-left/, '左展开布局在册');
  assert.match(css, /\.ddedit-grid\.focus-right/, '右展开布局在册');
  assert.match(css, /\.ddedit-grid\.focus-left \.ddedit-right/, '左展开时右栏收起');
  assert.match(css, /\.ddedit-grid\.focus-right \.ddedit-right \{ grid-column: 3/, '右展开时右栏显式占第 3 列（display:none 不占位）');
  assert.match(css, /\.ddedit-grid\.focus-right \.ddedit-mid \{ grid-column: 2/, '右展开时中栏留在第 2 列');
  assert.match(css, /\.ddedit-rel-row \.tiny\.faint/, '只有因由行换行——score/链接 chip 不再被撑满整行');
  assert.match(css, /\.dc-acts \[hidden\] \{ display: none/, '未运行的停止按钮必须真隐藏');
  assert.match(css, /\.ddedit-left table \{ min-width:/, '窄栏表格横向滚动，不把中文挤成单字行');
  const src = readFileSync(new URL('../src/screens/designdoc-edit.js', import.meta.url), 'utf8');
  assert.match(src, /grid\.className = 'ddedit-grid ' \+ focusClass/, '展开只切 class，不重绘中栏 DOM');
  assert.match(src, /openDocChat\(\{[\s\S]*?mount: mid/, '中栏复用对话管线');
  assert.match(src, /contextFind\(/, '相关性走服务端 context 索引');
  const api = readFileSync(new URL('../src/core/api.js', import.meta.url), 'utf8');
  assert.match(api, /contextFind: \(q, limit/, 'api 面有 contextFind');
});

/* ---------- 2026-12-04 布局优化（req-designdoc-edit-layout）机械验收 ---------- */

test('midEllipsis：长名中间省略，短名原样；不把首尾可辨识词形丢掉', () => {
  assert.equal(midEllipsis('short', 44), 'short');
  const long = 'DesignDoc/global/' + 'very-long-name-'.repeat(6) + '.md';
  const cut = midEllipsis(long, 40);
  assert.equal(cut.length, 40, '总量受 max 约束');
  assert.ok(cut.includes('…'), '中间省略号');
  assert.ok(cut.startsWith('DesignDoc/global/'), '保留首段（kind/scope 可辨识）');
  assert.ok(cut.endsWith('.md'), '保留尾段（扩展名可辨识）');
});

test('relevanceHtml：复用 tagHeat 色阶 + 低分默认折叠 + kind 小标签/长名两行', () => {
  const long = 'impl/' + 'n'.repeat(60) + '.md';
  const html = relevanceHtml([
    { kind: 'ServiceDesc', scope: 's', name: 'hot', score: 25, why: '标题重合' },
    { kind: 'DesignDoc', scope: 's', name: long, score: 4, why: '弱相关' },
  ]);
  assert.match(html, /data-heat="4"/, '最高分=最热档（tagHeat 同色阶）');
  assert.match(html, /data-heat="1"/, '低分按同一色阶落档但默认折叠');
  assert.match(html, /<details class="ddedit-rel-more">/, '低分进 details 默认折叠');
  assert.match(html, /低分相关 1 条/, '折叠入口写明条数');
  assert.match(html, /ddedit-rel-kind/, 'kind 小标签独立于名称');
  assert.match(html, /ddedit-rel-name/, '名称两行容器');
  assert.match(html, /…/, '长名中间省略');
  assert.match(html, /title="DesignDoc\/impl\//, '完整名称留在 title（不丢信息）');
  assert.match(html, /data-go="obj\/DesignDoc\/s\//, '名称仍可点进对象页');
});

test('panelHtml：空态 3 示例 chip + placeholder 一行 + 发送主按钮/对比次按钮禁用', () => {
  const samples = ['把某节改成分步说明', '补失败处理', '统一术语'];
  const html = panelHtml({ samples, placeholder: '说明要改什么…' });
  assert.equal((html.match(/data-dc-sample=/g) || []).length, 3, '≥3 个示例 chip');
  assert.match(html, /class="btn btn-chip sm dc-sample" data-dc-sample="把某节改成分步说明"/);
  assert.match(html, /placeholder="说明要改什么…"/, 'placeholder 缩成一行');
  assert.match(html, /class="btn btn-primary sm" data-dc-send>发送/, '发送=实心主按钮');
  assert.match(html, /class="btn btn-secondary sm" data-dc-preview disabled/, '对比=次按钮且无 diff 时 disabled');
  assert.match(html, /<div class="dc-empty">/, '空态不是白板');
  assert.match(transcriptHtml({ rows: [], samples }), /data-dc-sample=/, '无消息时转录区仍展示示例');
  assert.equal(transcriptHtml({ rows: [{ kind: 'user', text: 'hi' }] }).includes('dc-empty'), false, '有消息时不再显示空态');
});

test('shellHtml：⤢ 图标 + tooltip + 左栏独立滚动渐隐 + 全幅出血容器', () => {
  const html = shellHtml('r', 'p.md', 'left');
  assert.match(html, /⤢/, '展开按钮是图标不是文字');
  assert.match(html, /aria-pressed="true"/, '当前展开侧 aria 状态');
  assert.match(html, /title="还原三栏"/, '展开侧 tooltip 说明可还原');
  assert.match(html, /ddedit-left-scroll/, '左栏独立滚动容器');
  assert.match(html, /ddedit-left-fade/, '右缘渐隐提示');
  assert.match(html, /ddedit-bleed/, '三栏全幅出血，拿到实测内容宽');
});

test('readFocus/writeFocus：展开侧记住/还原（localStorage 不可用也不抛）', () => {
  const mem = new Map();
  const prev = globalThis.localStorage;
  try {
    globalThis.localStorage = {
      getItem: (k) => (mem.has(k) ? mem.get(k) : null),
      setItem: (k, v) => mem.set(k, String(v)),
      removeItem: (k) => mem.delete(k),
    };
    assert.equal(readFocus(), '', '初始无记忆=三栏');
    writeFocus('right');
    assert.equal(readFocus(), 'right');
    writeFocus('');
    assert.equal(readFocus(), '', '还原=清记忆');
    globalThis.localStorage = null;
    assert.equal(readFocus(), '', '无 localStorage 时诚实空值');
    writeFocus('left'); // 不抛
  } finally {
    globalThis.localStorage = prev;
  }
});

test('CSS 布局验收：360/440/260 比例、统一高、中栏 flex、窄屏对话第一', () => {
  const css = readFileSync(new URL('../styles/screens.css', import.meta.url), 'utf8');
  assert.match(css, /grid-template-columns: minmax\(360px, \.95fr\) minmax\(420px, 1\.2fr\) minmax\(250px, \.7fr\)/, '实测比例在册');
  assert.match(css, /column-gap: 7px/, '1280 内容宽下三栏不被裁切');
  assert.match(css, /height: calc\(100vh - 152px\)/, '三栏统一高');
  assert.match(css, /\.ddedit-pane \{[^}]*display: flex; flex-direction: column/, '栏内纵向流');
  assert.match(css, /\.ddedit-mid \.doc-chat \.dc-transcript \{[^}]*flex: 1/, '中栏 transcript 吃满剩余高');
  assert.match(css, /\.ddedit-mid \.doc-chat \.dc-composer \{[^}]*margin-top: auto/, 'composer 贴底');
  assert.match(css, /\.ddedit-left-fade/, '左栏横滚渐隐提示在册');
  assert.match(css, /\.ddedit-left table \{ min-width: 420px; \}/, '窄栏表格横滚不挤碎');
  assert.match(css, /@media \(max-width: 1279px\) and \(min-width: 1101px\)[\s\S]*minmax\(240px/, '不足宽时左右降到 240 窄栏不整栏消失');
  assert.match(css, /:not\(\.focus-left\):not\(\.focus-right\)/, '240 回退不得覆盖展开态模板');
  assert.match(css, /\.ddedit-expand \{ display: none; \}/, '单列时展开按钮不呈现无效语义');
  const midBand = css.match(/@media \(max-width: 1279px\) and \(min-width: 1101px\) \{[\s\S]*?\n\}/)?.[0] || '';
  assert.match(midBand, /\.ddedit-grid\.focus-left \{[^}]*minmax\(360px, 440px\) 0/, '窄栏带内展开左侧仍生效（不被 240 三栏模板覆盖）');
  assert.match(midBand, /\.ddedit-grid\.focus-right \{[^}]*0 minmax\(360px, 440px\)/, '窄栏带内展开右侧仍生效（不被 240 三栏模板覆盖）');
  assert.match(css, /@media \(max-width: 1100px\)[\s\S]*\.ddedit-grid \.ddedit-mid \{ order: -1/, '单列时对话排第一');
  assert.match(css, /\.ddedit-rel-name \{[^}]*line-clamp: 2/, '长名两行');
  assert.match(css, /\.dc-sample \{[^}]*border-radius: var\(--rad-pill\)/, '示例意图是可辨识的 chip 形态');
});
