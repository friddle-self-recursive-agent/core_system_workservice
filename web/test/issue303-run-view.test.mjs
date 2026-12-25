// issue303-run-view.test.mjs —— #303 run 视图整页检查 8 项修复源码锚（DOM 外机械锚，零渲染依赖）：
// ① 删除运行记录入「…」菜单（红色破坏性动作不再裸露）+ deleteRunFlow 输入 run 号逐字确认；
// ② 归档 run 深链回退：内存环未命中 → 回源 workflowRunTrace 读档整页重绘（+「归档读档」徽标）；
// ③ 父 run 聚合子流程产物摘要（data-run-sub-arts + 逐子 run trace 懒取）。
// 注：画布/列表切换单向失效、推进等 4 tab 静默无响应、画布默认 38% 缩放、外链 chip 死链
//     已随 8d9c8ff 运行画布退役 / 外链 target=_blank 在 main 消解——检查时部署面停在 d387845 旧产物。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const src = readFileSync(new URL('../src/screens/workflows.js', import.meta.url), 'utf8')
const runFn = () => src.slice(src.indexOf('function runScreen'), src.indexOf('export function render'))
const listSrc = readFileSync(new URL('../src/screens/workflow-list-screen.js', import.meta.url), 'utf8')
const delFn = () => listSrc.slice(listSrc.indexOf('export function deleteRunFlow'))

test('#303 ①：删除运行记录收进「…」菜单 + run 号逐字确认（破坏性动作不再裸露一键直达）', () => {
  const body = runFn()
  assert.match(body, /actionBar\('run-actions'/, '运行操作使用共享菜单')
  assert.match(body, /isTerminalRun\(run.status\) && \{label:'删除这条运行记录',variant:'danger',attrs:'data-wf-run-del=/, '仅终态允许删除，危险动作必须收在更多中')
  const del = delFn()
  assert.match(del, /data-run-del-input/, '确认弹层带 run 号输入框')
  assert.match(del, /okBtn\.disabled = true/, '确认键默认禁用（不逐字匹配不放行）')
  assert.match(del, /typed !== String\(runNo\)/, 'run 号未逐字匹配=删除未执行')
})


test('#303 ②：离开内存窗口后仍可使用运行深链读档', () => {
  const router = readFileSync(new URL('../src/screens/router.js', import.meta.url), 'utf8');
  assert.match(router, /api\.workflowRunTrace\?\.\(Number\(p\.no\)\)/);
  assert.match(router, /renderFn\(el, ctx, p\.name, p\.no, hit\.run, true\)/);
  assert.match(runFn(), /fromArchive \|\| run\.archived/);
});



test('#303 ③：子运行按父节点关联并可打开其独立产物', () => {
  const detail = readFileSync(new URL('../src/screens/workflow-run-detail.js', import.meta.url), 'utf8');
  assert.match(runFn(), /ctx\.api\.workflowRunTrace\(id\)/);
  assert.match(detail, /item\.itemKey === 'ref-' \+ node\.name/);
  assert.match(detail, /runLink\(item\.run, wf/);
  assert.match(detail, /docRoute\(a\.kind, a\.scope \|\| 'global', a\.name\)/);
});
