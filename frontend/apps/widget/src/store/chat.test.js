// @vitest-environment jsdom
import { expect, test, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useChatStore } from './chat.js'
import { useWidgetStore } from './widget.js'
import { useUserStore } from './user.js'
import api from '@widget/api/index.js'

vi.mock('@widget/api/index.js', () => ({ default: { getChatConversation: vi.fn() } }))

test('the handoff form closes after a contact upgrade or reassignment', () => {
  setActivePinia(createPinia())
  const store = useChatStore()
  useWidgetStore().config.prechat_form = {
    enabled: true,
    handoff_only: true,
    fields: [{ key: 'name', enabled: true }],
    users: { enabled: false }
  }
  store.setCurrentConversation({ uuid: 'chat', assignee: { id: 7 } })
  store.addMessageToConversation('chat', {
    uuid: 'form',
    author: { id: 7, type: 'ai_assistant' },
    meta: { handoff_form_pending: true }
  })
  expect(store.pendingHandoffMessageUUID).toBe('form')

  expect(store.showHandoffForm).toBe(true)
  useUserStore().setUserMeta({ is_visitor: false })
  expect(store.showHandoffForm).toBe(false)

  store.updateCurrentConversation({ uuid: 'chat', assignee: { id: 8 } })
  expect(store.pendingHandoffMessageUUID).toBe('')
  store.updateCurrentConversation({ uuid: 'chat', assignee: null })
  expect(store.pendingHandoffMessageUUID).toBe('')
})

test('a handoff prompt recovers an assignment received before chat initialization', async () => {
  setActivePinia(createPinia())
  const store = useChatStore()
  const assignment = { uuid: 'chat', assignee: { id: 7 } }
  const prompt = {
    uuid: 'form',
    author: { id: 7, type: 'ai_assistant' },
    meta: { handoff_form_pending: true }
  }
  store.updateCurrentConversation(assignment)
  store.setCurrentConversation({ uuid: 'chat', assignee: null })
  api.getChatConversation.mockResolvedValue({ data: { data: { conversation: assignment, messages: [prompt] } } })
  await store.addMessageToConversation('chat', prompt)
  expect(store.pendingHandoffMessageUUID).toBe('form')

  store.setCurrentConversation({ uuid: 'chat', assignee: null })
  const pending = store.addMessageToConversation('chat', prompt)
  store.updateCurrentConversation({ uuid: 'chat', assignee: { id: 8 } })
  await pending
  expect(store.currentConversation.assignee.id).toBe(8)
  expect(store.pendingHandoffMessageUUID).toBe('')
})

test('handoff shows only the requested fields and keeps the original form settings', async () => {
  setActivePinia(createPinia())
  const store = useChatStore()
  const fields = ['name', 'email', 'phone', 'plan'].map((key) => ({ key, enabled: true }))
  useWidgetStore().config.prechat_form = { enabled: true, handoff_only: true, fields }
  store.setCurrentConversation({ uuid: 'chat', assignee: { id: 7 } })
  await store.addMessageToConversation('chat', {
    uuid: 'form',
    author: { id: 7, type: 'ai_assistant' },
    meta: { handoff_form_pending: true, handoff_form_fields: ['phone'] }
  })
  expect(store.preChatForm.fields.map((field) => field.key)).toEqual(['phone'])

  store.setCurrentConversation({ uuid: 'other' })
  expect(store.preChatForm.fields).toEqual(fields)
})
