export const SETTINGS_SECTIONS = Object.freeze({
  agents: { label: 'Agent 与模型', icon: '◇' },
  scheme: { label: '核心配置', icon: '▤' },
  aliases: { label: 'Alias 管理', icon: '↗' },
});

// Preserve old bookmarks while grouping editors by the task they perform.
export const SETTINGS_GROUPS = {
  agents: { agents: 'Agent', models: '模型服务', pools: 'Pool', aliases: 'Alias 管理' },
  scheme: { scheme: '运行参数', session: '会话', work: '工作', chat: 'Chat', memory: '记忆', rule: '规则',
    concurrency: '调度与维护', runtime: '启动与环境' },
  providers: { providers: 'Provider 树' },
};
export function settingsSectionOf(value) {
  return Object.values(SETTINGS_GROUPS).some(group => Object.hasOwn(group, value)) ? value : 'agents';
}
export function settingsGroupOf(section) {
  return Object.keys(SETTINGS_GROUPS).find(key => Object.hasOwn(SETTINGS_GROUPS[key], section)) || 'agents';
}
