/* verify108-edge-typing.test.mjs —— #108 相位链图连线美化复核：
 * ① 边型判据四型（advance/judge/loop/fanout）+ entry：on 形态 + 层级倒退回边；
 * ② SVG 结构健康：标签层与 svg 平级（div-in-svg breakout 病不复发——每条边 path 都真在 svg 里）；
 * ③ 回环独立通道不穿节点盒（三份内置声明几何不变量）；loop 标签带 ×N（maxRetryLoops 投影）；
 * ④ 箭头 marker 每型一色 def；judge yes/no 徽标分色；
 * ⑤ 图例条在位（四型边+侧轨+入口）；hover 高亮绑定钩子（bindWfGraphHover 只读 DOM 事件层）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { wfGraphHtml, bindWfGraphHover, defaultLoopSpec } from '../src/screens/workflow-spec.js';
import { wfNodeGraphHtml } from '../src/screens/workflows.js';

const DEV = defaultLoopSpec('core-system-developer-loop', {});

/** 三份内置声明的几何不变量：任何边路径采样点都不得落在任何节点盒内部（回边走通道、弧越顶）。 */
function assertNoBoxCrossing(html, tag) {
  const nodes = [];
  for (const m of html.matchAll(/data-x="(\d+)" data-y="(\d+)" data-w="190" data-h="56" data-graph-node="([^"]+)"/g)) {
    nodes.push({ name: m[3], x: +m[1], y: +m[2], x2: +m[1] + 190, y2: +m[2] + 56 });
  }
  assert.ok(nodes.length > 0, tag + '：图上应有节点盒');
  const flatten = (d) => {
    const toks = d.match(/[MLCQZ]|-?[\d.]+/g);
    const P = []; let cx = null, cy = null, k = 0;
    while (k < toks.length) {
      const t = toks[k];
      if (t === 'M') { cx = +toks[k + 1]; cy = +toks[k + 2]; P.push({ x: cx, y: cy }); k += 3; }
      else if (t === 'L') { cx = +toks[k + 1]; cy = +toks[k + 2]; P.push({ x: cx, y: cy }); k += 3; }
      else if (t === 'C') {
        const x1 = +toks[k + 1], y1 = +toks[k + 2], x2 = +toks[k + 3], y2 = +toks[k + 4], x = +toks[k + 5], y = +toks[k + 6];
        for (let s = 0; s <= 24; s++) { const u = 1 - s / 24;
          P.push({ x: u * u * u * cx + 3 * u * u * (s / 24) * x1 + 3 * u * (s / 24) ** 2 * x2 + (s / 24) ** 3 * x,
                   y: u * u * u * cy + 3 * u * u * (s / 24) * y1 + 3 * u * (s / 24) ** 2 * y2 + (s / 24) ** 3 * y }); }
        cx = x; cy = y; k += 7;
      } else if (t === 'Q') {
        const x1 = +toks[k + 1], y1 = +toks[k + 2], x = +toks[k + 3], y = +toks[k + 4];
        for (let s = 0; s <= 24; s++) { const u = 1 - s / 24;
          P.push({ x: u * u * cx + 2 * u * (s / 24) * x1 + (s / 24) ** 2 * x,
                   y: u * u * cy + 2 * u * (s / 24) * y1 + (s / 24) ** 2 * y }); }
        cx = x; cy = y; k += 5;
      } else k++;
    }
    return P;
  };
  const hits = [];
  for (const m of html.matchAll(/<path d="([^"]+)" class="wf-graph-edge wf-edge-(\w+)"/g)) {
    for (const p of flatten(m[1])) for (const n of nodes) {
      if (p.x > n.x + 1 && p.x < n.x2 - 1 && p.y > n.y + 1 && p.y < n.y2 - 1) hits.push(m[2] + '→' + n.name);
    }
  }
  assert.deepEqual(hits, [], tag + '：边不得穿节点盒（回边独立通道/弧越顶）——' + [...new Set(hits)].join(', '));
}

test('#108 ①边型四型：judge 分叉两色、loop 回退、advance 素色（developer-loop 判据）', () => {
  const html = wfGraphHtml(DEV.phases, DEV.transitions);
  const kinds = {};
  for (const m of html.matchAll(/class="wf-graph-edge wf-edge-(\w+)" data-graph-edge="\1"/g)) kinds[m[1]] = (kinds[m[1]] || 0) + 1;
  assert.equal(kinds.advance, 5, '正向 advance 边 5 条：' + JSON.stringify(kinds));
  assert.equal(kinds.judge, 3, '判断 judge 边 3 条（worth_fixing/ignore/ApprovalGranted——同端点 advance 被条件边取代不重复画）');
  assert.equal(kinds.loop, 1, 'retry-develop 回退边恰一条（loop 型；图例线样无 data-graph-edge 不混计）');
  assert.equal(kinds.entry, 1, 'entry:DocApplied 入口边独立成 entry 型');
  assert.ok(!html.includes('wf-graph-branch'), '旧 branch 单型类退役（分型后不复用）');
});

test('#108 ①judge yes/no 徽标：worth_fixing/ApprovalGranted=可放行色、ignore/驳回词=划线色', () => {
  const html = wfGraphHtml(DEV.phases, DEV.transitions);
  assert.match(html, /wf-elabel-yes[^>]*>⚖ worth_fixing</, 'worth_fixing=judge yes 徽标');
  assert.match(html, /wf-elabel-yes[^>]*>⚖ ApprovalGranted</, 'ApprovalGranted=judge yes 徽标');
  assert.match(html, /wf-elabel-no[^>]*>⚖ ignore</, 'ignore=judge no 徽标');
});

test('#108 ②结构健康：标签层与 svg 平级——svg 内零 div（breakout 病不复发），边 path 全数在 svg 内', () => {
  const html = wfGraphHtml(DEV.phases, DEV.transitions);
  const svgStart = html.indexOf('<svg');
  const svgEnd = html.indexOf('</svg>', svgStart);
  const svg = html.slice(svgStart, svgEnd + 6);   // 主图 svg（图例另有迷你 svg——不混入）
  assert.ok(!svg.includes('<div'), 'svg 内不得出现 div（HTML 规范 breakout 会把后续边解析成 HTML path 失效）');
  const edgeCount = (html.match(/class="wf-graph-edge wf-edge-/g) || []).length;
  const svgEdgeCount = (svg.match(/class="wf-graph-edge wf-edge-/g) || []).length;
  const legendEdgeCount = (html.slice(svgEnd).match(/class="wf-graph-edge wf-edge-/g) || []).length;
  assert.equal(svgEdgeCount + legendEdgeCount, edgeCount, '每条边 path 都真在 svg 里（图内 ' + svgEdgeCount + ' + 图例线样 ' + legendEdgeCount + ' = ' + edgeCount + '）');
  assert.equal((html.match(/data-graph-legend/g) || []).length, 1, '图例条恰一份');
});

test('#108 ③回环独立通道：verify→Executing retry-develop 走底部通道带 ×N 标签、不穿节点盒', () => {
  const html = wfGraphHtml(DEV.phases, DEV.transitions);
  const loop = /<path d="([^"]+)" class="wf-graph-edge wf-edge-loop"/.exec(html);
  assert.ok(loop, 'loop 边在场');
  const ys = loop[1].match(/-?[\d.]+/g).map(Number).filter((_, i) => i % 2 === 1);
  const graphH = Number(/data-graph-root data-w="\d+" data-h="(\d+)"/.exec(html)[1]);
  assert.ok(Math.max(...ys) > graphH - 60, 'loop 通道贴图底（独立通道带，不在节点行间穿行）：maxY=' + Math.max(...ys));
  assert.match(html, /↻ retry-develop ×2/, 'loop 标签带 ×N（maxRetryLoops 缺省 2 投影）');
  assertNoBoxCrossing(html, 'developer-loop');
});

test('#108 ③maxRetryLoops 声明投影 loop 标签 ×N（声明值生效，缺席回退 2）', () => {
  const wf = {
    phases: DEV.phases,
    rawYaml: [
      'spec:',
      '  verification:',
      '    maxRetryLoops: 3',
      '  phases:',
      ...DEV.phases.map((n) => '    - {name: ' + n.name + ', phase: ' + n.phase + ', unit: ' + n.unit + '}'),
      '  transitions:',
      ...DEV.transitions.map((t) => '    - {from: ' + t.from + ', on: ' + t.on + ', to: ' + t.to + '}'),
    ].join('\n'),
  };
  const html = wfNodeGraphHtml(wf, []);
  assert.match(html, /↻ retry-develop ×3/, '声明 maxRetryLoops=3 投影到 loop 标签');
});

test('#108 ④marker 每型一色 def：advance/judge/loop/fanout/join/entry 六个分色箭头', () => {
  const html = wfGraphHtml(DEV.phases, DEV.transitions);
  for (const k of ['advance', 'judge', 'loop', 'fanout', 'join', 'entry']) {
    assert.match(html, new RegExp('marker id="wfg-arrow-' + k + '"'), '箭头 def 在场：' + k);
  }
  assert.match(html, /<marker id="wfg-arrow-loop" markerWidth="8" markerHeight="8" refX="7" refY="3" orient="auto"><path d="M0,0 L7,3 L0,6 Z" fill="var\(--warn\)"><\/path><\/marker>/, 'loop marker=warn 色');
  assert.match(html, /<marker id="wfg-arrow-judge" markerWidth="8" markerHeight="8" refX="7" refY="3" orient="auto"><path d="M0,0 L7,3 L0,6 Z" fill="var\(--llm\)"><\/path><\/marker>/, 'judge marker=llm 色');
  assert.ok(!/id="wfg-arrow"/.test(html), '旧单色 marker id 退役');
});

test('#108 ⑤gh-issue-trigger：fanout 一对多（workflow 单元出边=fanout 型）、fanout-complete 汇聚=join 型', () => {
  const gh = { phases: [
    { name: 'gh-issue-fetch', phase: 'Idle', unit: 'connectops' },
    { name: 'batch-judge', phase: 'Analyzing', unit: 'agent' },
    { name: 'approval-gate', phase: 'AwaitingApproval', unit: 'gate' },
    { name: 'fanout-fixes', phase: 'Planning', unit: 'workflow' },
    { name: 'merge-results', phase: 'Reporting', unit: 'agent' },
    { name: 'repo-push', phase: 'Releasing', unit: 'connectops' },
    { name: 'doc-apply', phase: 'Planning', unit: 'agent' },
    { name: 'developer-system', phase: 'Executing', unit: 'service' },
    { name: 'verify', phase: 'Verifying', unit: 'connectops' },
    { name: 'gh-release', phase: 'Deploying', unit: 'connectops' },
    { name: 'deploy-system', phase: 'Delivering', unit: 'service' },
    { name: 'issue-feedback', phase: 'Feedback', unit: 'connectops' },
  ], transitions: [
    { from: 'Idle', on: 'advance', to: 'Analyzing' },
    { from: 'Analyzing', on: 'worth_fixing', to: 'AwaitingApproval' },
    { from: 'AwaitingApproval', on: 'advance', to: 'Planning' },
    { from: 'Planning', on: 'fanout-complete', to: 'Reporting' },
    { from: 'Idle', on: 'entry:sub:plan-item', to: 'Planning' },
    { from: 'Planning', on: 'advance', to: 'Executing' },
    { from: 'Verifying', on: 'retry-develop', to: 'Executing' },
  ] };
  const html = wfGraphHtml(gh.phases, gh.transitions);
  assert.match(html, /class="wf-graph-edge wf-edge-fanout" data-graph-edge="fanout" data-graph-from="fanout-fixes"/, 'workflow 单元出边=fanout 型（一对多视觉）');
  assert.match(html, /data-graph-edge="fanout"[^>]*>并行派发</, 'fanout 形态标签在场');
  assert.match(html, /class="wf-graph-edge wf-edge-join" data-graph-edge="join" data-graph-from="fanout-fixes" data-graph-to="merge-results"/, 'fanout-complete=join 汇聚型');
  assert.match(html, /data-graph-edge="join"[^>]*>等待子任务完成</, 'join 形态标签在场');
  assertNoBoxCrossing(html, 'gh-issue-trigger');
});

test('#108 ⑤图例条：四型边线样+侧轨虚线样+入口徽标，一键读图', () => {
  const html = wfGraphHtml([{ name: 'n', phase: 'Idle' }], []);
  assert.match(html, /data-graph-legend/, '图例条容器在场');
  assert.match(html, /wf-edge-advance[^>]*marker-end="url\(#wfg-arrow-advance\)"[\s\S]{0,120}正向推进/, 'advance 图例线样+词条');
  assert.match(html, /wf-edge-judge[\s\S]{0,120}判断分支/, 'judge 图例词条');
  assert.match(html, /wf-edge-loop[\s\S]{0,120}回退循环/, 'loop 图例词条');
  assert.match(html, /wf-edge-fanout[\s\S]{0,120}并行派发/, 'fanout 图例词条');
  assert.match(html, /wf-edge-join[\s\S]{0,120}汇聚收束/, 'join 图例词条');
  assert.match(html, /wf-legend-side[\s\S]{0,120}侧轨/, '侧轨图例词条');
  assert.match(html, /入口节点/, '入口徽标图例词条');
});

test('#108 ⑤hover 高亮钩子：节点盒挂 data-graph-key、bindWfGraphHover 挂 mouseenter/mouseleave（零语义 DOM 事件层）', async () => {
  const html = wfGraphHtml(DEV.phases, DEV.transitions);
  assert.match(html, /data-graph-key="verify"/, '节点盒带 data-graph-key（hover 连边锚）');
  assert.match(html, /data-graph-edge="loop" data-graph-from="verify" data-graph-to="developer-system"/, '边带 from/to 连边属性');
  // jsdom 缺席=只验证事件绑定源码面（bindWfGraphHover 走 addEventListener，CSP 安全零内联）
  const src = (await import('node:fs')).readFileSync(new URL('../src/screens/workflow-spec.js', import.meta.url), 'utf8');
  assert.match(src, /export function bindWfGraphHover/, 'bindWfGraphHover 导出在场');
  assert.match(src, /addEventListener\('mouseenter'/, 'hover 进入监听（内联 onmouseover 禁用——CSP 安全）');
  assert.match(src, /addEventListener\('mouseleave'/, 'hover 离开监听');
  assert.match(src, /classList\.add\('dimmed'\)/, '降透明类切换在场');
});

test('#108 ⑤内置三份声明几何不变量：builtin-devops-core watch-fail 回灌也走通道不穿盒', () => {
  const bd = { phases: [
    { name: 'inspection-hang', phase: 'Idle', unit: 'connectops' },
    { name: 'agent-judge', phase: 'Analyzing', unit: 'agent' },
    { name: 'approval-gate', phase: 'AwaitingApproval', unit: 'gate' },
    { name: 'doc-apply', phase: 'Planning', unit: 'agent' },
    { name: 'developer-system', phase: 'Executing', unit: 'service' },
    { name: 'verify', phase: 'Verifying', unit: 'service' },
    { name: 'deploy-system', phase: 'Deploying', unit: 'service' },
    { name: 'report-archive', phase: 'Reporting', unit: 'agent' },
    { name: 'upgrade-agent', phase: 'Upgrading', unit: 'service' },
    { name: 'watch-gate', phase: 'Watching', unit: 'gate' },
  ], transitions: [
    { from: 'Idle', on: 'advance', to: 'Analyzing' },
    { from: 'Analyzing', on: 'proposal', to: 'Planning' },
    { from: 'Analyzing', on: 'up', to: 'Upgrading' },
    { from: 'Analyzing', on: 'close', to: 'Reporting' },
    { from: 'Analyzing', on: 'ignore', to: 'Reporting' },
    { from: 'Planning', on: 'advance', to: 'AwaitingApproval' },
    { from: 'AwaitingApproval', on: 'ApprovalGranted', to: 'Executing' },
    { from: 'AwaitingApproval', on: 'ApprovalRejected', to: 'Failed' },
    { from: 'Executing', on: 'advance', to: 'Verifying' },
    { from: 'Verifying', on: 'advance', to: 'Deploying' },
    { from: 'Deploying', on: 'advance', to: 'Reporting' },
    { from: 'Upgrading', on: 'advance', to: 'Watching' },
    { from: 'Watching', on: 'watch-ok', to: 'Reporting' },
    { from: 'Watching', on: 'watch-fail', to: 'Analyzing' },
  ] };
  const html = wfGraphHtml(bd.phases, bd.transitions);
  assert.match(html, /wf-edge-loop[^>]*data-graph-from="watch-gate" data-graph-to="agent-judge"/, 'watch-fail 回灌=loop 型（形态判据命中回退词族——走通道）');
  assert.match(html, /↻ watch-fail ×2/, 'watch-fail 回灌带 loop 形态标签（maxRounds=3 语义同型）');
  assertNoBoxCrossing(html, 'builtin-devops-core');
});

test('#108 ②旧调用形态兼容：wfGraphHtml(phases, transitions) 两参不破——零语义变化门面', () => {
  const html = wfGraphHtml([{ name: 'log-event', phase: 'Idle' }], []);
  assert.match(html, /wf-graph-node/, '两参调用照常出图');
  assert.match(html, /wf-graph-legend/, '图例条照常在场');
});
