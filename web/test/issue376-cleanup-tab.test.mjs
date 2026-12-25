// issue376-cleanup-tab.test.mjs —— #376 工作流清单「清理 job」tab 机械锚测（用户裁决：
// 历史名行内 ✕ 删除退役，清理动作全部收进独立 tab）：
//   ① 清单头部只留干净计数（无 ✕ 无红字历史名按钮）+「去清理 →」跳 tab；
//   ② 「清理 job」tab 与工作流清单并列，内容=历史名清单（名称/关联 run 数/最近出现）+逐项/批量清理+截断统计+登记表；
//   ③ 清理仍走 data-wf-hist-del 单点委托（confirmModal 二次确认不旁路）。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const read = (p) => readFileSync(fileURLToPath(new URL('../src/' + p, import.meta.url)), 'utf8');
const listSrc = read('screens/workflow-list-screen.js');

test('#376 ① 清单头部干净计数：历史名行内 ✕ 按钮退役，改「去清理 →」', () => {
  assert.doesNotMatch(listSrc, /data-wf-hist-del="' \+ esc\(n\) \+[\s\S]{0,80}✕/, '头部行内 ✕ 按钮不再渲染');
  assert.match(listSrc, /个历史名/, '头部保留历史名计数');
  assert.match(listSrc, /data-wf-goto-cleanup/, '「去清理 →」入口在位');
  assert.match(listSrc, /chip\(state\.cleanup\.hist\.length \+ tr\(' 个历史名'\), 'mute'\)/, '历史名计数=中性形态（非红字 warn）');
});

test('#376 ② 清理 job tab：tab 位/历史名清单/批量清理/截断统计/登记表', () => {
  assert.match(listSrc, /data-wf-ctab="cleanup"/, '「清理 job」tab 与清单并列');
  assert.match(listSrc, /data-wf-hist-row=/, '历史名逐行（名称/关联 run 数/最近出现）');
  assert.match(listSrc, /关联 run 数/, '关联 run 数列');
  assert.match(listSrc, /最近出现/, '最近出现列');
  assert.match(listSrc, /data-wf-cleanup-batch/, '批量清理入口（含按批清理截断项）');
  assert.match(listSrc, /ctx.api.workflowHistory\(\)/, '直接读取完整清理清单');
  assert.doesNotMatch(listSrc, /窗口内 /, '清理数量不受运行列表分页影响');
  assert.match(listSrc, /data-wf-cleanup-ledger/, '清理登记表（留痕）区');
  assert.match(listSrc, /tab: \['list', 'cleanup'\]\.includes\(qp\.get\('tab'\)\)/, '?tab=cleanup 和 ?tab=list 可直达对应页签');
});

test('#376 ③ 清理动作仍走二次确认单点委托', () => {
  const wfSrc = read('screens/workflows.js');
  assert.match(wfSrc, /data-wf-hist-del/, 'workflows.js 委托保留 data-wf-hist-del 单点');
  assert.match(wfSrc, /purgeWorkflowHistory/, '清理走后端 purge API');
  assert.match(listSrc, /data-wf-hist-del="' \+ esc\(h\.name\)/, '清理 tab 逐项清理复用同形态（确认弹层不旁路）');
});
