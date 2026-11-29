/* workflow-config.js —— 对外兼容门面（R-ENG-7 拆分后保留原导出面，零语义变化）。
 * 声明层/相位链图见 ./workflow-spec.js；工作台/Provider 抽屉见 ./workflow-studio.js。
 * 依赖单向：spec ← studio ← 本门面；workflows.js / chat.js / 既有测试仍从本文件 import。 */

export {
  WF_TERMINAL_STATUS, defaultLoopSpec, buildWorkflowYaml, wfGraphHtml, bindWfGraphHover,
} from './workflow-spec.js';
export { workflowStudioHtml, bindWorkflowStudio, openProviderDrawer } from './workflow-studio.js';
