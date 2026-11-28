/* fio-intro.js —— Fio 品牌化引导单一词典源（issue #61）：#/home 首页对话框与会话空态共用，防双源漂移。
 * 三问=新用户决策链（自我认知「Fio 是啥」/价值主张「能怎么帮你关注系统」/上手路径「用 Workflow 迭代项目」）。
 * UI 只放问题不放答案；前两问答词锚 brand.md 自我认知条款，agent 现答经 context.find 取——答案与文档同源不漂移。
 * 旧功能示例移入「更多示例」折叠：默认态不渲染三问之外的 chips，功能示例不丢。 */

/** 品牌化问候（替换旧「有什么可以帮忙的？」功能视角词形）。 */
export const FIO_HI = '你好，我是 Fio';
export const FIO_SUB = '关注你的系统、跑工作流、迭代项目——说需求就好';

/** 默认态三问（chip 显示词形兼真实可发提示；点击填入 composer，由 agent 现答）。 */
export const FIO_QUESTIONS = [
  'Fio 是啥？',
  'Fio 能怎么帮你关注系统？',
  '用 Workflow 帮我迭代项目',
];

/** 旧功能示例（默认态清零；折叠收纳后仍真实可发，不丢）。 */
export const MORE_SAMPLES = [
  '进行代码审核，看看实际和文档差距有多大，并进行修复',
  '找出所有 drift 的文档并生成对账清单',
  '把当前循环的状态写成一份 SessionLog 摘要并更新相关文档',
  '检查 workflow 引擎的运行记录，标出失败原因',
];
