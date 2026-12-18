export const SETTINGS_SECTIONS = Object.freeze({
  models: { label: '模型', icon: '◈', description: '设置模型服务的默认模型。调用方未指定模型时使用该值。' },
  providers: { label: 'Provider 树', icon: '↳', description: '按上游到下游查看全局 Provider。展开分支可查看生成的代理地址和使用它的 Agent。' },
  agents: { label: 'Agent', icon: '◇', description: '为每个 Agent 选择默认模型服务。' },
  memory: { label: '记忆系统', icon: '▥', description: '设置引用默认记忆 Scheme 的会话和工作节点可以读取、保留和写回哪些记忆。' },
  concurrency: { label: '并发', icon: '≋', description: '设置任务调度器的全局、服务和仓库并行上限。任务须同时满足适用的上限才能启动。' },
  scheme: { label: '核心 Scheme', icon: '▤', description: '按运行模块查看 cored 的配置、当前值和生效方式。' },
  runtime: { label: '运行配置', icon: '⚙', description: '三类配置的权威清单：哪些走启动命令、哪些在核心配置里声明调整、哪些只能用环境变量注入。' },
});

export function settingsSectionOf(value) {
  return Object.hasOwn(SETTINGS_SECTIONS, value) ? value : 'models';
}
