// Keep the original priority for elements with more than one action.
// Stage references belong to session-stages and must pass through capture.
const actions = [
  'stage-tab', 'dock-closeall', 'dock-close', 'dock-tab', 'dock-open', 'ref-g',
  'stage-doc', 'doc-ref', 'mention', 'apply-file', 'apply-back', 'apply-ok', 'apply-reload',
  'apply-expand', 'scheme-expand', 'chat-stop', 'chat-continue', 'visual-check',
  'review', 'input-secret', 'active-rules', 'session-drafts', 'target-open', 'target-confirm', 'task-output', 'preview-document', 'prepare-run', 'dock-drawer', 'mode-switch', 'mode-prompt',
];
const selector = [...actions, 'stage-ref'].map(key => '[data-cc-' + key + ']').join(',');

export function workspaceAction(root, target) {
  const hit = target?.closest?.(selector);
  if (!hit || !root.contains(hit)) return null;
  const action = actions.find(key => hit.hasAttribute('data-cc-' + key));
  if (!action) return null;
  return { action, value: hit.getAttribute('data-cc-' + action), hit };
}
