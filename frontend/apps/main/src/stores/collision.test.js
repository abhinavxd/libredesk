// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick, reactive } from 'vue'
import { useCollisionStore } from './collision'

const { leaveConversation, stores } = vi.hoisted(() => ({ leaveConversation: vi.fn(), stores: {} }))
vi.mock('@main/websocket', () => ({ leaveConversation }))
vi.mock('@main/stores/conversation', () => ({ useConversationStore: () => stores.conversation }))
vi.mock('@main/stores/user', () => ({ useUserStore: () => ({ userID: 7 }) }))
vi.mock('@main/stores/users', () => ({
  useUsersStore: () => ({ users: [{ id: 7 }, { id: 8 }, { id: 9 }], ensureUserIDs: vi.fn() })
}))

beforeEach(() => {
  vi.useFakeTimers()
  vi.clearAllMocks()
  setActivePinia(createPinia())
  stores.conversation = reactive({ isConversationOpen: true, current: { uuid: 'conversation-a' } })
})

afterEach(() => vi.useRealTimers())

const ids = (users) => users.map(({ id }) => id)

it('shows only teammates who have the open conversation on screen', async () => {
  const store = useCollisionStore()
  store.setViewers({ conversation_uuid: 'conversation-a', agent_ids: [7, 8, 9] })
  store.setReplying({ conversation_uuid: 'conversation-a', agent_id: 8 })
  store.setReplying({ conversation_uuid: 'conversation-b', agent_id: 9 })
  expect(ids(store.otherViewers)).toEqual([8, 9])
  expect(ids(store.replyingViewers)).toEqual([8])

  await vi.advanceTimersByTimeAsync(10000)
  expect(store.replyingViewers).toEqual([])

  stores.conversation.isConversationOpen = false
  await nextTick()
  expect(leaveConversation).toHaveBeenCalledWith('conversation-a')
  expect(store.otherViewers).toEqual([])
})

it('keeps the message a reply was started after until the reply is gone', () => {
  const store = useCollisionStore()
  store.startReply('conversation-a', 'first')
  store.startReply('conversation-a', 'second')
  expect(store.getReplyStart('conversation-a')).toBe('first')
  expect(store.getReplyStart('conversation-b')).toBe('')
  store.clearReply('conversation-a')
  store.startReply('conversation-a', 'second')
  expect(store.getReplyStart('conversation-a')).toBe('second')
})
