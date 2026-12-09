// issue303-run-view.test.mjs —— #303 run 视图整页走查 8 项修复源码锚（DOM 外机械锚，零渲染依赖）：
// ① 删除运行记录入「…」菜单（红色破坏性动作不再裸露）+ deleteRunFlow 输入 run 号逐字确认；
// ② 归档 run 深链回退：内存环未命中 → 回源 workflowRunTrace 读档整页重绘（+「归档读档」徽标）；
// ③ 父 run 聚合子链产物摘要（data-run-sub-arts + 逐子 run trace 懒取）。
// 注：画布/列表切换单向失效、推进等 4 tab 静默无响应、画布默认 38% 缩放、外链 chip 死链
//     已随 8d9c8ff 运行画布退役 / 外链 target=_blank 在 main 消解——走查时部署面停在 d387845 旧产物。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const src = readFileSync(new URL('../src/screens/workflows.js', import.meta.url), 'utf8')
const runFn = () => src.slice(src.indexOf('function runScreen'), src.indexOf('export function render'))
const listSrc = readFileSync(new URL('../src/screens/workflow-list-screen.js', import.meta.url), 'utf8')
const delFn = () => listSrc.slice(listSrc.indexOf('export function deleteRunFlow'))

test('#303 ①：删除运行记录收进「…」菜单 + run 号逐字确认（破坏性动作不再裸露一键直达）', () => {
  const body = runFn()
  assert.match(body, /data-wf-run-menu/, '「…」操作菜单锚在场')
  assert.match(body, /data-wf-run-menu-pop/, '菜单浮层锚在场（默认收起）')
  assert.match(body, /style="display:none;position:absolute/, '浮层默认隐藏——不与 converged run 同屏裸露红钮')
  assert.match(body, /aria-haspopup="true"/, '菜单按钮无障碍标注')
  // 删除项仍在菜单内（终态才渲染的同一委托词形）
  assert.match(body, /data-wf-run-del=/, '删除项词形保留（走全局 deleteRunFlow 委托）')
  const del = delFn()
  assert.match(del, /data-run-del-input/, '确认弹层带 run 号输入框')
  assert.match(del, /okBtn\.disabled = true/, '确认键默认禁用（不逐字匹配不放行）')
  assert.match(del, /typed !== String\(runNo\)/, 'run 号未逐字匹配=删除未执行')
})

test('#303 ②：归档 run 深链回源读档（内存环未命中 → trace 读面整页重绘 + 归档徽标）', () => {
  const body = runFn()
  assert.match(body, /回源运行留痕库读档/, '空态词形注明回源读档进行中')
  assert.match(body, /ctx\.api\.workflowRunTrace\(runNo0\)/, '未命中环时回源单 run 全留痕读面')
  assert.match(body, /runScreen\(el, ctx, String\(rec\.workflow \|\| name\), String\(runNo0\), archived, true\)/, '读档命中=整页重绘为归档 run')
  assert.match(body, /归档读档/, 'hero 显「归档读档」徽标（读面不冒充热态）')
})

test('#303 ③：父 run 聚合子链产物摘要（逐子 run trace 懒取 + 深链 + 产物 chips）', () => {
  const body = runFn()
  assert.match(body, /data-run-sub-arts/, '子链产物摘要挂载锚')
  assert.match(body, /子链产物摘要/, '区块标题（人话）')
  assert.match(body, /hydrateSubRunArts\(\)/, 'trace 注水后触发聚合')
  assert.match(body, /run\.subRuns/, '子 run 集来自 run.subRuns（trace 投影）')
  assert.match(body, /subs\.slice\(0, 8\)/, '子 run 数上限 8（聚合不无限拉取）')
  assert.match(body, /'wf\/' \+ encodeURIComponent\(row\.wf\) \+ '\/r\/'/, '每子 run 带深链 chip')
  assert.match(body, /doc\/' \+ encodeURIComponent\(String\(d\.kind/, '产物 chip 直连文档读面')
})
