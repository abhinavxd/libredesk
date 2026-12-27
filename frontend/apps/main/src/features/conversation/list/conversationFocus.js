const LINK = 'a[data-conversation-uuid]'

export const focusedConversationUUID = () =>
  document.activeElement?.closest(LINK)?.dataset.conversationUuid

// Moves focus from the focused conversation, or from `lastUUID` when none has it. Returns whether it moved.
export const focusConversation = (step, lastUUID) => {
  const links = [...document.querySelectorAll(LINK)]
  const from = focusedConversationUUID() || lastUUID
  const index = links.findIndex((link) => link.dataset.conversationUuid === from)
  const next = links[index === -1 ? 0 : index + step]
  next?.focus()
  return Boolean(next)
}
