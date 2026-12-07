/* issue333-sessionlog-view.test.mjs —— #333 SessionLog raw 会话页重构 6 点裁决 + 5 条验收锚测。
 * 零 DOM 纯函数直测：
 *   ① 格式化会话轮次（prompt/回复/思考/工具循环）与 pid 锚无正文显式「未捕获正文」态（无 YAML 首屏）；
 *   ② 页面结构：去「正文/原文」双 tab 与右侧三面板（草稿/历史/AI 修文档），留页头/正文/ref 关联区；
 *   ③ raw/已结束会话默认只读禁 AI 修改、无 Apply 面板、显式解锁须审计留痕；
 *   ④ raw YAML 收进底部默认折叠的「原始数据」details，不作首屏；
 *   ⑤ 文档库（filterDocs）与对象清单（objlistRows）过滤 raw SessionLog；会话入口（#/chatlist）
 *      统一呈现并支持按 run / 节点过滤；
 *   ⑥ 消费落稿结构化 spec.refs 渲染格式化关联区（跳 run/issue/commit/doc），不从文件名猜 run 号。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import {
  isRawSessionLogObject,
  isTerminalSessionStatus,
  parseSessionLog,
  parseSessionTurns,
  sessionLogTurnsHtml,
  sessionLogRefsHtml,
  sessionLogViewHtml,
} from '../src/screens/session-log-view.js';
import {
  rawSessionListModel,
  filterRawSessionRows,
  rawSessionListHtml,
} from '../src/screens/session-log-list.js';
import { defaultEditorView } from '../src/screens/editor.js';
import { filterDocs } from '../src/screens/misc.js';
import { objlistRows, editabilityOf } from '../src/screens/objects.js';
import { chatListShellHtml } from '../src/screens/chat.js';
import { schemeCategories } from '../src/screens/tags.js';

const SAMPLE_CAPTURED_YAML = `apiVersion: core/v1
kind: SessionLog
metadata:
  name: session-raw-run28477-developer-system
  scope: global
  labels:
    core/origin: workflow-engine
    run: "28477"
spec:
  run: 28477
  workflow: builtin-devops-core
  node: developer-system
  phase: Executing
  status: completed
  sessionId: session-abc-123
  capturedAt: "2026-12-07T13:43:00Z"
  format: raw
  prompt: 请落地 #333 六点裁决
  transcript: |
    <!-- dsh session id=session-abc-123 cwd=/home/friddle -->

    【user】
    请落地 #333 六点裁决

    【assistant】
    （思考）先检查 session_raw_archive.go 与 editor.js
    ⚙ read {"path":"cmd/cored/session_raw_archive.go"}
    已完成 #333 改造并全绿。
  refs:
    run: 28477
    workflow: builtin-devops-core
    node: developer-system
    phase: Executing
    involved: Repository/global/core_system_workservice#333
    issue:
      repo: core_system_workservice
      number: 333
      key: "333"
      url: https://github.com/friddle-self-recursive-agent/core_system_workservice/issues/333
    commits:
      - sha: deadbeef12345678
        short: deadbee
        repo: core_system_workservice
        branch: agent/issue-333
        message: "fix: SessionLog raw 会话页重构 #333"
        url: https://github.com/friddle-self-recursive-agent/core_system_workservice/commit/deadbeef12345678
        files:
          - cmd/cored/session_raw_archive.go
          - web/src/screens/session-log-view.js
    docs:
      - kind: WorkflowPlan
        scope: global
        name: plan-run28477
        role: plan
`;

const SAMPLE_UNCAPTURED_PID_YAML = `apiVersion: core/v1
kind: SessionLog
metadata:
  name: session-raw-run28477-developer-system
  scope: global
spec:
  run: 28477
  workflow: builtin-devops-core
  node: developer-system
  phase: Executing
  status: ended
  sessionId: pid:98765
  capturedAt: "2026-12-07T13:43:00Z"
  format: metadata
  transcriptNote: "transcript 未捕获（原因：宿主 dsh 会话侧车缺席）"
  raw: ""
`;

test('#333 ①②③④ 验收1/2：已捕获 raw SessionLog 首屏=格式化对话轮次 + 页头徽章 + ref 关联区，无 YAML 首屏/无 AI 修改/无 Apply 面板', () => {
  const model = parseSessionLog(SAMPLE_CAPTURED_YAML, {
    kind: 'SessionLog', scope: 'global', name: 'session-raw-run28477-developer-system', rv: 3,
  });
  assert.equal(model.run, 28477);
  assert.equal(model.workflow, 'builtin-devops-core');
  assert.equal(model.node, 'developer-system');
  assert.equal(model.phase, 'Executing');
  assert.equal(model.terminal, true);
  assert.equal(model.hasStructuredRefs, true);

  const turns = parseSessionTurns(model);
  assert.equal(turns.uncaptured, false);
  assert.equal(turns.turns.length, 2, 'prompt 与首条 user 同文不重复，应为 2 轮（user + assistant）');
  assert.equal(turns.turns[0].role, 'user');
  assert.equal(turns.turns[1].role, 'assistant');
  assert.match(turns.turns[1].reasoning, /session_raw_archive\.go/);
  assert.equal(turns.turns[1].tools.length, 1);
  assert.equal(turns.turns[1].tools[0].name, 'read');

  const html = sessionLogViewHtml(model, SAMPLE_CAPTURED_YAML);
  // 首屏是格式化会话正文与页头徽章
  assert.match(html, /data-sesslog-turns/, '格式化对话轮次容器在场');
  assert.match(html, /data-sesslog-turn="0"[^>]*data-role="user"/, '用户轮次卡');
  assert.match(html, /data-sesslog-turn="1"[^>]*data-role="assistant"/, '助手轮次卡');
  assert.match(html, /思考过程/, '思考过程折叠块');
  assert.match(html, /工具调用（1）/, '工具调用折叠块');
  assert.match(html, /data-go="wf\/builtin-devops-core\/r\/28477"/, '页头/关联区可点击跳 run');
  // 去掉文档编辑页结构：无 正文/原文 双 tab、无 草稿/历史/AI 修文档 三面板、无 Apply 面板、无默认编辑按钮
  assert.doesNotMatch(html, /data-ed-view-btn/, '无正文/原文双 tab');
  assert.doesNotMatch(html, /data-ed-tab/, '无右侧草稿/历史/AI 修文档三面板');
  assert.doesNotMatch(html, /AI 修文档/, '无 AI 修文档入口');
  assert.doesNotMatch(html, /data-ed-apply|apply-dock/, 'Apply 面板对 raw 对象不渲染');
  assert.doesNotMatch(html, /data-ed-detail|data-ed-textarea/, '默认无编辑/scheme textarea');
  // 已结束会话只读标识 + 显式解锁入口
  assert.match(html, /data-sesslog-readonly/, '只读禁 AI 修改徽章');
  assert.match(html, /data-sesslog-unlock/, '显式解锁只读入口');
  // YAML 收进默认折叠的「原始数据」details（无 open 属性）
  assert.match(html, /<details class="sesslog-raw-details" data-sesslog-raw-yaml>/, 'YAML 收进默认折叠 details');
  assert.doesNotMatch(html, /<details[^>]*data-sesslog-raw-yaml[^>]*open/, '原始数据折叠块默认不展开');
});

test('#333 ①④ 验收1：pid 锚无正文显式「未捕获正文」态（对齐 #331/#312 词形），不渲染 YAML 首屏', () => {
  const model = parseSessionLog(SAMPLE_UNCAPTURED_PID_YAML, {
    kind: 'SessionLog', scope: 'global', name: 'session-raw-run28477-developer-system', rv: 1,
  });
  const parsed = parseSessionTurns(model);
  assert.equal(parsed.uncaptured, true);
  assert.match(parsed.uncapturedReason, /transcript 未捕获（原因：/);

  const html = sessionLogViewHtml(model, SAMPLE_UNCAPTURED_PID_YAML);
  assert.match(html, /data-sesslog-uncaptured/, '显式未捕获正文态');
  assert.match(html, /未捕获正文/, '标题词形');
  assert.match(html, /pid:98765/, '会话锚可见');
  assert.doesNotMatch(html, /data-ed-textarea/, '不渲染 YAML 编辑器首屏');
});

test('#333 ③ 验收2：终态判定 + 显式解锁带审计原因（解锁后仍禁 AI 修改） + editabilityOf 只读', () => {
  assert.equal(isTerminalSessionStatus('completed'), true);
  assert.equal(isTerminalSessionStatus('ended'), true);
  assert.equal(isTerminalSessionStatus('failed'), true);
  assert.equal(isTerminalSessionStatus('running'), false);
  assert.equal(isTerminalSessionStatus('', '2026-12-07T00:00:00Z'), true, '历史落稿缺 status 按已结束处理');

  const ed = editabilityOf({ kind: 'SessionLog', scope: 'global', name: 'session-raw-run1-dev' }, '', null);
  assert.equal(ed.editable, false, '对象工作台 editabilityOf 判 raw SessionLog 默认只读');

  assert.equal(defaultEditorView('SessionLog', 'session-raw-run1-dev'), 'session', 'SessionLog 默认走 session 视图');
  assert.equal(defaultEditorView('Workflow', 'builtin-devops-core'), 'raw', '其他 YAML 对象仍默认 raw 不回退');

  const model = parseSessionLog(SAMPLE_CAPTURED_YAML);
  const unlockedHtml = sessionLogViewHtml(model, SAMPLE_CAPTURED_YAML, {
    unlocked: true, unlockReason: '人工修正历史元信息',
  });
  assert.match(unlockedHtml, /data-sesslog-unlock-editor/, '显式解锁后出现审计修订区');
  assert.match(unlockedHtml, /人工修正历史元信息/, '审计原因可见');
  assert.match(unlockedHtml, /data-sesslog-audit-save/, '审计保存按钮');
  assert.doesNotMatch(unlockedHtml, /AI 修文档|data-ed-apply/, '解锁后仍不渲染 AI 修文档与 Apply 面板');
});

test('#333 ⑥ 验收4：结构化 spec.refs 渲染关联区（run/issue/commit/doc 可跳转），不从文件名猜 run 号', () => {
  const model = parseSessionLog(SAMPLE_CAPTURED_YAML);
  const refsHtml = sessionLogRefsHtml(model);
  assert.match(refsHtml, /data-go="wf\/builtin-devops-core\/r\/28477"/, 'run 跳转锚');
  assert.match(refsHtml, /data-go="wf\/builtin-devops-core"/, 'workflow 跳转锚');
  assert.match(refsHtml, /data-go="issues\/core_system_workservice\/333"/, 'issue 内链跳转锚');
  assert.match(refsHtml, /github\.com\/friddle-self-recursive-agent\/core_system_workservice\/issues\/333/, 'issue 外链');
  assert.match(refsHtml, /deadbee/, 'commit 短 sha');
  assert.match(refsHtml, /agent\/issue-333/, 'commit 分支');
  assert.match(refsHtml, /data-go="doc\/WorkflowPlan\/global\/plan-run28477"/, '关联文档跳转锚');

  // 绝不从名字里猜 run 号：仅名字含 run99999 但无 spec.refs / spec.run 时 run=0
  const noRefYaml = 'apiVersion: core/v1\nkind: SessionLog\nmetadata:\n  name: session-raw-run99999-dev\n  scope: global\nspec:\n  format: metadata\n';
  const legacy = parseSessionLog(noRefYaml, { kind: 'SessionLog', scope: 'global', name: 'session-raw-run99999-dev' });
  assert.equal(legacy.run, 0, '不从文件名猜 run 号');
  assert.equal(legacy.hasStructuredRefs, false);
  assert.match(sessionLogRefsHtml(legacy), /旧版落稿未写入 spec\.refs/);
});

test('#333 ⑤ 验收3：文档库（filterDocs）与对象列表（objlistRows）过滤 raw SessionLog；会话入口统一展示并可按 run/节点过滤', () => {
  const cats = schemeCategories([
    { name: 'Goal', category: 'design', exportDefault: true },
    { name: 'WorkflowPlan', category: 'runtime', exportDefault: false },
    { name: 'SessionLog', category: 'runtime', exportDefault: false },
  ]);
  const objs = [
    { kind: 'Goal', scope: 'global', name: 'g1', rv: 1 },
    { kind: 'WorkflowPlan', scope: 'global', name: 'plan-run28477', rv: 2 },
    { kind: 'SessionLog', scope: 'global', name: 'session-raw-run28477-developer-system', rv: 3 },
    { kind: 'SessionLog', scope: 'global', name: 'session-raw-run28478-verify', rv: 4 },
  ];
  assert.equal(isRawSessionLogObject(objs[2]), true);
  assert.equal(isRawSessionLogObject(objs[0]), false);

  // 文档库：无论设计类、运行时类还是全量，默认都不含 raw SessionLog
  const docsDesign = filterDocs(objs, { category: 'design' }, { cats });
  const docsRuntime = filterDocs(objs, { category: 'runtime' }, { cats });
  const docsAll = filterDocs(objs, {}, { cats });
  assert.ok(!docsDesign.some((o) => o.kind === 'SessionLog'), '文档库设计类不含 SessionLog');
  assert.ok(!docsRuntime.some((o) => o.kind === 'SessionLog'), '文档库运行时类也不含 raw SessionLog');
  assert.ok(!docsAll.some((o) => o.kind === 'SessionLog'), '文档库全量默认不含 raw SessionLog');
  assert.deepEqual(docsRuntime.map((o) => o.name), ['plan-run28477'], '其他运行时文档不受影响');

  // 对象清单同样分离 raw SessionLog
  const ctx = { store: { kinds: () => [] }, categories: cats };
  const objBoth = objlistRows(objs, { page: 1, categories: ['design', 'runtime'] }, ctx, new Map());
  assert.ok(!objBoth.rows.some((r) => r.ref.kind === 'SessionLog'), '对象工作台默认过滤 raw SessionLog');

  // 会话入口（#/chatlist）统一挂载槽 + 按 run / 节点过滤
  const shell = chatListShellHtml();
  assert.match(shell, /data-cc-raw-sessions/, '会话 list 页含 raw SessionLog 挂载槽');

  const runs = [
    {
      run: 28477, workflow: 'builtin-devops-core',
      rawSessions: [{ docName: 'session-raw-run28477-developer-system', node: 'developer-system', phase: 'Executing', capturedAt: '2026-12-07T13:43:00Z' }],
    },
    {
      run: 28478, workflow: 'builtin-devops-core',
      rawSessions: [{ docName: 'session-raw-run28478-verify', node: 'verify', phase: 'Verifying', capturedAt: '2026-12-07T13:50:00Z' }],
    },
  ];
  const rows = rawSessionListModel(objs, runs, () => null);
  assert.equal(rows.length, 2);
  assert.equal(rows[0].run, 28478, '最新 run 排前');

  const byRun = filterRawSessionRows(rows, { run: '#28477' });
  assert.deepEqual(byRun.map((r) => r.name), ['session-raw-run28477-developer-system'], '按 run 号（兼容 # 前缀）过滤');

  const byNode = filterRawSessionRows(rows, { node: 'verify' });
  assert.deepEqual(byNode.map((r) => r.name), ['session-raw-run28478-verify'], '按节点过滤');

  const listHtml = rawSessionListHtml(byRun, { run: '28477', node: '' }, ['developer-system', 'verify']);
  assert.match(listHtml, /data-raw-sess-filter-run/, 'run 过滤输入');
  assert.match(listHtml, /data-raw-sess-filter-node/, '节点过滤下拉');
  assert.match(listHtml, /data-go="doc\/SessionLog\/global\/session-raw-run28477-developer-system"/, '条目点击跳格式化会话页');
});

test('#333 XSS 防护与路由接线核验：动态值全 esc + 无 javascript: 链接 + editor/objects/misc 已接线', () => {
  const xssYaml = `apiVersion: core/v1
kind: SessionLog
spec:
  run: 1
  workflow: "<img src=x onerror=alert(1)>"
  node: "dev<script>1</script>"
  sessionId: "pid:<svg onload=1>"
  refs:
    run: 1
    workflow: "<img src=x onerror=alert(1)>"
    issue:
      repo: "r"
      number: 1
      url: "javascript:alert(1)"
`;
  const parsedXss = parseSessionLog(xssYaml);
  const html = sessionLogViewHtml(parsedXss, xssYaml);
  const refsXss = sessionLogRefsHtml(parsedXss);
  assert.ok(!html.includes('<img src=x'), '无原始 HTML 注入');
  assert.ok(!html.includes('<script>'), '无 script 注入');
  assert.ok(!html.includes('href="javascript:') && !refsXss.includes('javascript:alert'), '非法 href 被 safeHref 拦截');

  const edSrc = readFileSync(fileURLToPath(new URL('../src/screens/editor.js', import.meta.url)), 'utf8');
  const objSrc = readFileSync(fileURLToPath(new URL('../src/screens/objects.js', import.meta.url)), 'utf8');
  assert.match(edSrc, /renderSessionLogScreen/, 'editor.js 已接线 SessionLog 专用屏');
  assert.match(objSrc, /renderSessionLogScreen/, 'objects.js 已接线 SessionLog 专用屏');
});
