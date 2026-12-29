// Only the structured writer identifies a conversation artifact. Review
// requests can mention chat in their summaries or share the same reasonRef.
export const isSessionDraft = draft => draft?.fieldManager === 'console:chat';

export function sessionDraftOwner(draft) {
  if (!isSessionDraft(draft)) return '';
  const ref = String(draft.reasonRef || '');
  return ref.startsWith('chat:') ? ref.slice(5) : String(draft.sessionId || '');
}

export function draftsForChat(drafts, sessionId) {
  return sessionId ? (drafts || []).filter(d => sessionDraftOwner(d) === sessionId &&
    d.kind && d.name && !d.stale && !d.supersededBy) : [];
}
