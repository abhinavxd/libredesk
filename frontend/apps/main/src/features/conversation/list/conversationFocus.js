const LINK = 'a[data-conversation-uuid]'

// A table row counts as focused when any control in it is.
export const focusedConversationUUID = () =>
  document.activeElement?.closest('[data-conversation-uuid]')?.dataset.conversationUuid

export const focusConversationRow = (uuid) =>
  document.querySelector(`a[data-conversation-uuid="${uuid}"]`)?.focus()

// Moves focus from the focused conversation, or from `lastUUID` when none has it. Returns whether it moved.
export const focusConversation = (step, lastUUID) => {
  const links = [...document.querySelectorAll(LINK)]
  const from = focusedConversationUUID() || lastUUID
  const index = links.findIndex((link) => link.dataset.conversationUuid === from)
  const next = links[index === -1 ? 0 : index + step]
  next?.focus()
  return Boolean(next)
}
