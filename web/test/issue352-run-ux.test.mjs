/* issue352-run-ux.test.mjs —— #352 run29141 走查四缺陷验收锚（每条词形机械可测）：
 * ① 嵌套 run hero 任务名（后端父名继承，见 run_title_test.go）——前端不回退 workflow@target；
 * ② 节点产物=节点真实产出，run 级审批 diff 只出一张卡（不再九节点复读同一 DocumentDiff）；
 * ③ 已收敛/短路 run 的未走节点折叠为一行（点开才看名单）；
 * ④ inneragent-* 运行时临时产物带「运行时临时（30d 清理）」标注 + tombstone 词形；
 * ⑤ 长 note 截断说明可展开（details/summary）。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  wfRunStepsArtifactsHtml, wfNodeDrawerHtml, wfNodeHistoryLinks, wfNodesByPhase,
} from '../src/screens/workflow-parts.js';
import { isRuntimeArtifact, runtimeArtifactChip, wfRunScopedArtifacts, artifactsInRegistry } from '../src/screens/wf-artifacts.js';

const tr = (k) => k;
const storeOf = (events = []) => ({ events: () => events });

/* ---------- ② 节点产物单点 + run 级一张卡 ---------- */
test('#352 ① inneragent 节点产物只在真产出节点出现，九个节点不再复读同一张 diff', () => {
  const run = {
    run: 29141, workflow: 'builtin-devops-core', status: 'converged', phase: 'AwaitingApproval',
    involved: 'Repository/global/core_system_workservice#345',
    history: [
      { from: 'Idle', to: 'Analyzing', at: '2026-12-08T02:00:00Z' },
      { from: 'Analyzing', to: 'AwaitingApproval', at: '2026-12-08T02:01:00Z', note: '门闸无待批稿，收束' },
    ],
  };
  const nodes = [
    { key: 'event-bind', name: 'event-bind', phase: 'Idle', op: 'bind' },
    { key: 'judge', name: 'judge', phase: 'Analyzing', op: 'judge' },
    { key: 'plan-design', name: 'plan-design', phase: 'Analyzing', op: 'plan' },
    { key: 'approval-gate', name: 'approval-gate', phase: 'AwaitingApproval', op: 'approval-check' },
    { key: 'verify', name: 'verify', phase: 'Verifying', op: 'verify' },
    { key: 'image-certify', name: 'image-certify', phase: 'Verifying', op: 'certify' },
    { key: 'deploy-system', name: 'deploy-system', phase: 'Deploying', op: 'release' },
    { key: 'service-up', name: 'service-up', phase: 'Deploying', op: 'service' },
    { key: 'watch', name: 'watch', phase: 'Reporting', op: 'watch' },
  ];
  // 在册对象：一张 run 级审批 diff（inneragent-approval-run29141），名字带 -run29141，
  // 无单一节点归属（run29141 实证：trace 里这张 diff 没有 node 字段）——应落 run 级一张卡。
  const objects = [
    { kind: 'DocumentDiff', scope: 'global', name: 'inneragent-approval-run29141' },
  ];
  const trace = { artifacts: [{ kind: 'DocumentDiff', scope: 'global', name: 'inneragent-approval-run29141' }] };
  const links = wfNodeHistoryLinks(run, wfNodesByPhase(nodes));
  const html = wfRunStepsArtifactsHtml(run, nodes, links, objects, trace, storeOf());

  // 审批 diff 的可点链接全页只出一次（run 级卡），不再九节点每节点一份。
  const linkCount = (html.match(/doc\/DocumentDiff\/global\/inneragent-approval-run29141/g) || []).length;
  assert.equal(linkCount, 1, '审批 diff 只出一张 run 级卡（机械复读=0）');
  assert.match(html, /data-run-level-artifacts/, 'run 级产物卡在位');
  // 未走节点折叠：get 六个以上节点名不该逐行全量铺开（详情按钮只在到达节点）。
  assert.match(html, /data-run-unreached-block/, '未走节点折叠块在位');
});

test('#352 ② 节点自身在册产物不丢（sweep 移出不误伤真产物）', () => {
  const node = { key: 'doc-apply', name: 'doc-apply', phase: 'Planning', op: 'doc-apply' };
  const run = { run: 300, workflow: 'wf', involved: 'Workflow/global/wf', phase: 'Reporting', status: 'converged' };
  const objects = [{ kind: 'DocumentDiff', scope: 'global', name: 'inneragent-doc-apply-workflow-global-wf' }];
  const docs = artifactsInRegistry([{ kind: 'DocumentDiff', scope: 'global', name: 'inneragent-doc-apply-workflow-global-wf', from: '推导' }], run, objects);
  assert.ok(docs.some((d) => d.name === 'inneragent-doc-apply-workflow-global-wf'), '在册节点产物仍可点');
  // run-scoped sweep 不再由 artifactsInRegistry 注入——run 级产物不会混进节点。
  const sweep = wfRunScopedArtifacts(run, [{ kind: 'DocumentDiff', scope: 'global', name: 'inneragent-approval-run300' }]);
  assert.equal(sweep.length, 1, 'run-scoped 扫描函数仍在（供 run 级单点呈现）');
});

/* ---------- ③ 未走节点折叠 ---------- */
test('#352 ③ 收敛 run 未走节点折叠一行，展开才见名单', () => {
  const run = {
    run: 302, workflow: 'wf', status: 'converged', phase: 'AwaitingApproval',
    history: [{ from: 'Idle', to: 'AwaitingApproval', at: '2026-12-08T02:00:00Z' }],
  };
  const nodes = [
    { key: 'gate', name: 'approval-gate', phase: 'AwaitingApproval', op: 'approval' },
    { key: 'v', name: 'verify', phase: 'Verifying', op: 'verify' },
    { key: 'd', name: 'deploy', phase: 'Deploying', op: 'release' },
    { key: 'w', name: 'watch', phase: 'Reporting', op: 'watch' },
  ];
  const links = wfNodeHistoryLinks(run, wfNodesByPhase(nodes));
  const html = wfRunStepsArtifactsHtml(run, nodes, links, [], {}, storeOf());
  assert.match(html, /3 个未到达的节点/, '三未走节点折叠为一行汇总');
  assert.match(html, /点开查看/, '可展开提示');
  assert.ok(!html.includes('data-rn-node="v"'), '未走节点不铺详情按钮');
  assert.ok(html.includes('data-rn-node="gate"'), '到达节点仍可点详情');
});

/* ---------- ④ 运行时临时产物生命周期标注 ---------- */
test('#352 ④ inneragent-* 产物带「运行时临时（30d 清理）」；tombstone 词形', () => {
  assert.equal(isRuntimeArtifact('inneragent-approval-run29141'), true);
  assert.equal(isRuntimeArtifact('docdiff-formal-doc'), false);
  const live = runtimeArtifactChip('inneragent-approval-run29141', false, tr);
  assert.match(live, /运行时临时（30d 清理）/, '运行时临时 chip 词形');
  const dead = runtimeArtifactChip('inneragent-approval-run29141', true, tr);
  assert.match(dead, /已过期清理，留痕见 SessionLog/, 'tombstone 词形');
  assert.equal(runtimeArtifactChip('docdiff-formal', false, tr), '', '正式文档不挂临时标');

  // 同屏：run 级审批 diff 卡旁带生命周期 chip。
  const run = { run: 304, workflow: 'wf', status: 'converged', phase: 'Analyzing', history: [{ from: 'Idle', to: 'Analyzing' }] };
  const nodes = [{ key: 'judge', name: 'judge', phase: 'Analyzing', op: 'judge' }];
  const trace = { artifacts: [{ kind: 'DocumentDiff', scope: 'global', name: 'inneragent-approval-run304' }] };
  const links = wfNodeHistoryLinks(run, wfNodesByPhase(nodes));
  const html = wfRunStepsArtifactsHtml(run, nodes, links, [], trace, storeOf());
  assert.match(html, /运行时临时（30d 清理）/, '同屏产物卡带生命周期标注');
});

/* ---------- ⑤ 长 note 截断可展开 ---------- */
test('#352 ⑤ 长因由 note 用 details/summary 承载，可展开看全文', () => {
  const long = '（批处理闸的对象本身无草稿，不存在被驳回的实体——本 run 在门闸无待批稿故直接收束，' +
    '以下节点均未走到：verify、image-certify、deploy-system、report-archive、service-up、watch）';
  assert.ok(long.length > 60);
  const run = {
    run: 305, workflow: 'wf', status: 'converged', phase: 'AwaitingApproval',
    history: [
      { from: 'Idle', to: 'AwaitingApproval', at: '2026-12-08T02:00:00Z' },
      { from: 'AwaitingApproval', to: 'AwaitingApproval', on: 'converge', note: long, at: '2026-12-08T02:05:00Z' },
    ],
  };
  const nodes = [{ key: 'gate', name: 'approval-gate', phase: 'AwaitingApproval', op: 'approval' }];
  const links = wfNodeHistoryLinks(run, wfNodesByPhase(nodes));
  // #373 调整：长 note 不再占节点行——收进「详情」抽屉的展开全文区（词形不变，位置单点迁移）。
  const html = wfRunStepsArtifactsHtml(run, nodes, links, [], {}, storeOf());
  assert.ok(!html.includes('点开查看完整因由'), '长 note 不再占节点行');
  const drawer = wfNodeDrawerHtml(run, nodes[0], links, [], {});
  assert.match(drawer, /<details/, '长 note 用 details 承载（抽屉展开全文区）');
  assert.match(drawer, /点开查看完整因由/, '展开锚词形');
  assert.match(html, /批处理闸的对象本身无草稿/, '全文在 details body（可展开看到）');
});
