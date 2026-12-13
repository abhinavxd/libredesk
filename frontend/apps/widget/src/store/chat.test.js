// @vitest-environment jsdom
import { expect, test, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useChatStore } from './chat.js'

vi.mock('@widget/api/index.js', () => ({ default: {} }))

test('the handoff form closes when its assistant loses the conversation', () => {
  setActivePinia(createPinia())
  const store = useChatStore()
  store.setCurrentConversation({ uuid: 'chat', assignee: { id: 7 } })
  store.addMessageToConversation('chat', {
    uuid: 'form',
    author: { id: 7, type: 'ai_assistant' },
    meta: { handoff_form_pending: true }
  })
  expect(store.pendingHandoffMessageUUID).toBe('form')

  store.updateCurrentConversation({ uuid: 'chat', assignee: { id: 8 } })
  expect(store.pendingHandoffMessageUUID).toBe('')
  store.updateCurrentConversation({ uuid: 'chat', assignee: null })
  expect(store.pendingHandoffMessageUUID).toBe('')
})
