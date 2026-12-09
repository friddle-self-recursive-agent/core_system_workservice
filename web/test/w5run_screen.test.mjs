// w5run_screen.test.mjs —— #80 runScreen 源码锚（DOM 外机械锚，零渲染依赖）：
// ① runScreen 节点图=#147 单画布工作台（runCanvasHtml/bindRunCanvas），旧一维 step 链与相位卡网格退役；
// ② 三层抽屉=wfNodeDrawerHtml 单点（文档/只读会话/日志叠加）+ 注水锚接线；
// ③ 触发收敛卡=wfTriggerPanelHtml 并排（不暴露全量 event 词形）；
// ④ 词链回退仍可用（不画空链）；刷新面重绘走同一管线。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const src = readFileSync(new URL('../src/screens/workflows.js', import.meta.url), 'utf8')
const runFn = () => src.slice(src.indexOf('function runScreen'), src.indexOf('export function render'))

test('w5run screen ①：runScreen 节点图=单画布工作台（runCanvasHtml/bind）单点，旧一维 step 链退役', () => {
  const body = runFn()
  assert.match(body, /lineEl\.innerHTML = runCanvasHtml\(model\)/, 'stepper 渲染=单画布工作台（相位卡网格退役）')
  assert.match(body, /bindRunCanvas\(/, '画布缩放/平移接线在场')
  assert.match(body, /wfRunSpecNodes\(run, wfDecl\)/, '节点声明=run.nodes/spec 兜底单点解析')
  assert.doesNotMatch(body, /data-step="/, '旧一维 step 节点链退役（相位词平铺不再渲染）')
  assert.match(body, /data-rn-node/, '节点点击锚=声明节点 key')
  // #114 R-UX-3：机制腔「投影」在用户可见串退场——锚改「未声明节点链」（语义不变）。
  assert.match(body, /该运行未声明节点链/, '声明与相位双缺席=状态行（不画空链）')
})

test('w5run screen ②：三层抽屉接线（drawer 单点+会话/日志注水锚+chatFaces 只读通路）', () => {
  const body = runFn()
  assert.match(body, /wfNodeDrawerHtml\(run,/, '抽屉体=workflow-parts 单点渲染')
  assert.match(body, /data-rn-sess=/, '会话注水锚接线')
  assert.match(body, /data-rn-logs=/, '日志注水锚接线')
  assert.match(body, /chatFaces/, '转录=宿主 chatFaces 通路（缺席=诚实词形）')
  assert.match(body, /本节点未拉起会话|会话转录现读中/, '会话缺席/注水两态都在 runScreen 侧')
  assert.match(body, /窗口内无该节点日志/, '日志=窗口事件过滤，缺席=诚实空态')
  assert.match(body, /faces\.transcript\(/, '只读转录走 transcript face（不另造后端调用）')
})

test('w5run screen ③：触发收敛卡并排+详情 wf 行懒取回填（不阻塞 run 主面）', () => {
  const body = runFn()
  assert.match(body, /data-run-trigger/, '触发卡挂载锚')
  assert.match(body, /paintTrigger\(\)/, '触发卡渲染单点')
  assert.match(body, /wfTriggerPanelHtml\(wfDecl \|\| \{\}\)/, '触发卡=spec.triggers 收敛渲染')
  assert.match(body, /ctx\.api\.workflows\(\)\.then/, '详情 wf 行懒取（spec 兜底源）')
  assert.match(body, /if \(hit\) \{ wfDecl = hit; paintTrigger\(\); paintLine\(\); \}/, '懒取命中=回填触发卡+节点图')
  assert.match(body, /run\.nodes = Array\.isArray\(full\.nodes\)/, 'runs 现读注水补 nodes 声明投影')
})

test('w5run screen ④：源码锚词族——用户可见串零黑话、零落库词、零裸配置项', () => {
  // 注释属实现侧记账（R-UX-3 lint 同口径先剥注释），只查代码态可见串。
  const body = runFn().replace(/\/\*[\s\S]*?\*\//g, '').replace(/\/\/[^\n]*/g, '')
  assert.doesNotMatch(body, /落库|词形|上屏|旁路/, 'R-UX-3 禁词族零残留')
  assert.doesNotMatch(body, /CORE_SYSTEM_[A-Z_]+/, '裸配置项不入 run 界面')
  assert.match(body, /触发范围现读中/, '触发卡注水词形（不冒充已读）')
})
