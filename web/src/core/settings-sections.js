export const SETTINGS_SECTIONS = Object.freeze({
  agents: { label: 'Agent 与模型', icon: '◇' },
  scheme: { label: '核心配置', icon: '▤' },
});

// Standalone editors also accept their old system/<section> bookmarks.
export const OBJECT_SECTIONS = { providers: 'Provider 树', aliases: 'Alias 管理' };
export const SETTINGS_GROUPS = {
  agents: { agents: 'Agent', models: '模型服务', pools: 'Pool' },
  scheme: { scheme: '运行参数', session: '会话', work: '工作', chat: 'Chat', memory: '记忆', rule: '规则',
    concurrency: '调度与维护' },
};
export function settingsSectionOf(value) {
  if (Object.hasOwn(OBJECT_SECTIONS, value)) return value;
  return Object.values(SETTINGS_GROUPS).some(group => Object.hasOwn(group, value)) ? value : 'agents';
}
export function settingsGroupOf(section) {
  if (Object.hasOwn(OBJECT_SECTIONS, section)) return section;
  return Object.keys(SETTINGS_GROUPS).find(key => Object.hasOwn(SETTINGS_GROUPS[key], section)) || 'agents';
}
