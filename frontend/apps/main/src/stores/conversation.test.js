// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { computed, createApp, h, nextTick, ref } from 'vue'
import { useConversationRead } from '@main/composables/useConversationRead'
import { useConversationStore } from './conversation'
import { useUsersStore } from '@main/stores/users'
import { useNotificationStore } from '@main/stores/notification'
import { WebSocketClient } from '@main/websocket'

const { api, route } = vi.hoisted(() => ({ route: { value: { params: { uuid: 'conversation-a' } } }, api: {
  getConversationMessage: vi.fn(), getConversationMessages: vi.fn(), updateAssigneeLastSeen: vi.fn(),
  markConversationAsUnread: vi.fn(), getConversation: vi.fn(), getAllConversations: vi.fn(), getUsersCompact: vi.fn(),
  updateConversationStatus: vi.fn(), updateAssignee: vi.fn(), removeAssignee: vi.fn(), getSidebarCounts: vi.fn(), deleteMessage: vi.fn(),
  getViewConversations: vi.fn()
} }))
vi.mock('@main/api', () => ({ default: api, abortConversationLists: vi.fn() }))
vi.mock('vue-router', () => ({ useRouter: () => ({ currentRoute: route }) }))
vi.mock('@main/stores/user', () => ({ useUserStore: () => ({ userID: 7, user: {}, can: () => true }) }))
vi.mock('@main/composables/useEmitter', () => ({ useEmitter: () => ({ emit: vi.fn() }) }))
vi.mock('@main/websocket', async importOriginal => ({
  ...await importOriginal(),
  subscribeToConversation: vi.fn(),
  sendTypingIndicator: vi.fn(),
  subscribeListReplace: vi.fn()
}))
vi.mock('@main/i18n', () => ({ getI18n: () => ({ global: { t: key => key } }) }))
vi.mock('@shared-ui/utils/http.js', () => ({ handleHTTPError: error => error }))

const oldMessage = { id: 1, uuid: 'old-message', created_at: '2026-01-01T00:00:00Z', type: 'incoming' }
const reply = { id: 2, uuid: 'new-reply', created_at: '2026-01-01T00:00:01Z', type: 'incoming', conversation_uuid: 'conversation-a' }
const activity = { id: 3, uuid: 'activity', created_at: '2026-01-01T00:00:02Z', type: 'activity', conversation_uuid: 'conversation-a' }

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  api.getConversationMessage.mockReset()
  api.getConversationMessages.mockReset()
  route.value = { params: { uuid: 'conversation-a' } }
  api.getSidebarCounts.mockResolvedValue({ data: { data: {} } })
})

const setup = () => {
  const store = useConversationStore()
  store.conversation.data = { uuid: 'conversation-a' }
  store.messages.data.addMessages('conversation-a', [oldMessage], 1, 1)
  store.conversations.data = [{ uuid: 'conversation-a', unread_message_count: 2, last_message_at: reply.created_at }]
  return store
}

describe('reply status updates', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it.each(['sent', 'failed'])('applies %s before the new message arrives', async (status) => {
    const store = setup()
    const echoId = store.addPendingMessage(reply.conversation_uuid, 'My reply', false /* isPrivate */, { id: 7 })
    const { conversation_uuid, uuid, id, created_at } = reply
    const identity = { conversation_uuid, uuid, id, created_at, echo_id: echoId }

    store.mergeMessageUpdate({ ...identity, status })
    expect(store.conversationMessages[1]).toMatchObject({ uuid, id, created_at, status, render_key: echoId })

    await store.updateConversationMessage({ ...identity, type: 'outgoing' })
    await vi.advanceTimersByTimeAsync(10000)
    expect(store.conversationMessages).toHaveLength(2)
    expect(store.conversationMessages[1]).toMatchObject({ uuid, status, content: 'My reply' })
    expect(api.getConversationMessage).not.toHaveBeenCalled()
  })

  it('matches later updates by server UUID even when another reply is pending', async () => {
    const store = setup()
    const first = store.addPendingMessage(reply.conversation_uuid, 'First', false /* isPrivate */, { id: 7 })
    const second = store.addPendingMessage(reply.conversation_uuid, 'Second', false /* isPrivate */, { id: 7 })
    await store.updateConversationMessage({ ...reply, type: 'outgoing', echo_id: first })
    store.mergeMessageUpdate({ conversation_uuid: reply.conversation_uuid, uuid: reply.uuid, echo_id: first, status: 'sent' })

    expect(store.conversationMessages[1]).toMatchObject({ uuid: reply.uuid, status: 'sent' })
    expect(store.conversationMessages[2]).toMatchObject({ uuid: second, status: 'pending' })
  })

  it.each(['request', 'history'])('keeps the live status when another browser loads a reply via %s', async (source) => {
    const store = setup()
    const loading = Promise.withResolvers()
    const message = { ...reply, type: 'outgoing', status: 'pending', content: 'Hello' }
    api.getConversationMessage.mockReturnValueOnce(loading.promise)
    const pending = store.updateConversationMessage(message)
    store.mergeMessageUpdate({ ...reply, status: 'sent' })
    if (source === 'history') {
      api.getConversationMessages.mockResolvedValueOnce({ data: { data: { results: [message], page: 2, total_pages: 2 } } })
      await store.fetchNextMessages()
    }
    loading.resolve({ data: { data: message } })
    await pending

    expect(store.conversationMessages[1]).toMatchObject({ status: 'sent', content: 'Hello' })
    expect(api.getConversationMessage).toHaveBeenCalledTimes(1)
  })

  it.each(['before', 'after'])('shows rendered text when the send response arrives %s the status', async (order) => {
    const store = setup()
    const echoId = store.addPendingMessage(reply.conversation_uuid, 'Hi {{ .Contact.FirstName }}', false /* isPrivate */, { id: 7 })
    const message = { ...reply, type: 'outgoing', echo_id: echoId }
    const response = { ...message, private: false, content: 'Hi Ada', text_content: 'Hi Ada', content_type: 'html', status: 'pending' }
    if (order === 'before') store.confirmSentMessage(reply.conversation_uuid, echoId, response)
    store.mergeMessageUpdate({ ...message, status: 'failed', meta: { provider_failure_reason: 'Rejected' } })
    await vi.advanceTimersByTimeAsync(11000)
    await store.updateConversationMessage(message)
    if (order === 'after') store.confirmSentMessage(reply.conversation_uuid, echoId, response)

    expect(store.conversationMessages).toHaveLength(2)
    expect(store.conversationMessages[1]).toMatchObject({
      render_key: echoId, content: 'Hi Ada', text_content: 'Hi Ada', status: 'failed', meta: { provider_failure_reason: 'Rejected' }
    })
    expect(api.getConversationMessage).not.toHaveBeenCalled()
  })

  it('keeps the status from reloaded history when an earlier send response arrives during reconnect', async () => {
    const store = setup()
    const echoId = store.addPendingMessage(reply.conversation_uuid, 'My reply', false /* isPrivate */, { id: 7 })
    const history = Promise.withResolvers()
    api.getConversationMessages.mockReturnValueOnce(history.promise)
    const recovery = store.refreshMessagesAfterReconnect()
    const message = { ...reply, type: 'outgoing', private: false, content: 'My reply', status: 'pending' }
    store.confirmSentMessage(reply.conversation_uuid, echoId, message)
    history.resolve({ data: { data: { results: [oldMessage, { ...message, status: 'failed' }], page: 1, total_pages: 1 } } })
    await recovery
    expect(store.conversationMessages[1].status).toBe('failed')
  })

  it('uses the latest status from history after reconnecting', async () => {
    const store = setup()
    const echoId = store.addPendingMessage(reply.conversation_uuid, 'My reply', false /* isPrivate */, { id: 7 })
    const sent = { ...reply, type: 'outgoing', status: 'sent', echo_id: echoId }
    store.mergeMessageUpdate(sent)
    await store.updateConversationMessage(sent)
    const failed = { ...sent, status: 'failed' }
    api.getConversationMessages.mockResolvedValueOnce({ data: { data: { results: [oldMessage, failed], page: 1, total_pages: 1 } } })

    await store.refreshMessagesAfterReconnect()
    expect(store.conversationMessages).toEqual([oldMessage, failed])
  })
})

describe('message recovery after reconnect', () => {
  beforeEach(() => vi.useFakeTimers())

  afterEach(() => {
    vi.clearAllTimers()
    vi.useRealTimers()
  })

  const openSocket = (reconnect = true) => {
    const client = new WebSocketClient()
    client.socket = {}
    client.reconnectAttempts = reconnect ? 1 : 0
    vi.spyOn(client, 'setupPing').mockImplementation(() => {})
    vi.spyOn(client, 'flushMessageQueue').mockImplementation(() => {})
    vi.spyOn(client, 'subscribeListReplace').mockImplementation(() => {})
    vi.spyOn(client, 'subscribeToConversation').mockImplementation(() => {})
    client.handleOpen({ target: client.socket })
    return client
  }

  it('refreshes the open conversation and refetches other cached conversations when opened', async () => {
    const store = setup()
    store.messages.data.addMessages('conversation-b', [{ ...oldMessage, uuid: 'b-old' }], 1, 1)
    store.conversation.data = { uuid: 'conversation-b' }
    route.value.params.uuid = 'conversation-b'
    const missedReply = { ...reply, uuid: 'b-missed', conversation_uuid: 'conversation-b' }
    api.getConversationMessages.mockResolvedValueOnce({ data: { data: { results: [missedReply], page: 1, total_pages: 1 } } })
    const client = openSocket()
    await vi.advanceTimersByTimeAsync(0)

    expect(client.subscribeToConversation).toHaveBeenCalledWith('conversation-b')
    expect(store.conversationMessages.map(message => message.uuid)).toEqual(['b-missed'])
    expect(store.messages.data.getLastFetchedPage('conversation-a')).toBe(0)

    api.getConversationMessages.mockResolvedValueOnce({ data: { data: { results: [oldMessage, reply], page: 1, total_pages: 1 } } })
    store.conversation.data = { uuid: 'conversation-a' }
    await store.fetchMessages('conversation-a')
    expect(store.conversationMessages.map(message => message.uuid)).toEqual([oldMessage.uuid, reply.uuid])
  })

  it('resets pagination when more than one page arrived during the outage', async () => {
    const store = setup()
    store.messages.data.addMessages('conversation-a', [{ ...oldMessage, uuid: 'older-message' }], 2, 2)
    const missed = Array.from({ length: 45 }, (_, i) => ({ ...reply, id: i + 10, uuid: `missed-${i}` }))
    api.getConversationMessages.mockResolvedValueOnce({ data: { data: { results: missed.slice(15), page: 1, total_pages: 3 } } })
      .mockResolvedValueOnce({ data: { data: { results: [oldMessage, ...missed.slice(0, 15)], page: 2, total_pages: 3 } } })

    await store.refreshMessagesAfterReconnect()
    expect(store.messages.data.getLastFetchedPage('conversation-a')).toBe(1)
    expect(store.currentConversationHasMoreMessages).toBe(true)
    await store.fetchNextMessages()
    expect(api.getConversationMessages).toHaveBeenLastCalledWith('conversation-a', { page: 2, page_size: 30 })
    expect(store.conversationMessages).toHaveLength(46)
  })

  it('ignores a page response started before reconnection', async () => {
    const store = setup()
    store.messages.data.purgeConversation('conversation-a')
    const { promise, resolve } = Promise.withResolvers()
    api.getConversationMessages.mockReturnValueOnce(promise)
      .mockResolvedValueOnce({ data: { data: { results: [reply], page: 1, total_pages: 2 } } })
    const pending = store.fetchMessages('conversation-a')
    await store.refreshMessagesAfterReconnect()
    resolve({ data: { data: { results: [oldMessage], page: 1, total_pages: 1 } } })
    await pending

    expect(store.conversationMessages.map(message => message.uuid)).toEqual([reply.uuid])
    expect(store.currentConversationHasMoreMessages).toBe(true)
  })

  it('keeps the initial connection from clearing messages', async () => {
    const store = setup()
    openSocket(false)
    await vi.advanceTimersByTimeAsync(0)
    expect(api.getConversationMessages).not.toHaveBeenCalled()
    expect(store.conversationMessages).toEqual([oldMessage])
  })

  it('invalidates histories without fetching when no conversation is open', async () => {
    const store = setup()
    store.conversation.data = null
    route.value.params = {}
    await store.refreshMessagesAfterReconnect()
    expect(api.getConversationMessages).not.toHaveBeenCalled()
    expect(store.messages.data.getLastFetchedPage('conversation-a')).toBe(0)
    expect(store.messages.data.getAllPagesMessages('conversation-a')).toEqual([oldMessage])
  })

  it('retains visible history after a failed refresh and retries page one when loading more', async () => {
    const store = setup()
    api.getConversationMessages.mockRejectedValueOnce(new Error('Disconnected'))
      .mockResolvedValueOnce({ data: { data: { results: [oldMessage, reply], page: 1, total_pages: 1 } } })
    await store.refreshMessagesAfterReconnect()
    expect(store.conversationMessages).toEqual([oldMessage])
    expect(store.currentConversationHasMoreMessages).toBe(true)

    await store.fetchNextMessages()
    expect(api.getConversationMessages).toHaveBeenLastCalledWith('conversation-a', { page: 1, page_size: 30 })
    expect(store.conversationMessages.map(message => message.uuid)).toEqual([oldMessage.uuid, reply.uuid])
  })

  it('refreshes the navigation target while its metadata is still loading', async () => {
    const store = setup()
    route.value.params.uuid = 'conversation-b'
    const metadata = Promise.withResolvers()
    const oldPage = Promise.withResolvers()
    const message = { ...reply, uuid: 'b-missed', conversation_uuid: 'conversation-b' }
    api.getConversation.mockReturnValueOnce(metadata.promise)
    api.getConversationMessages.mockReturnValueOnce(oldPage.promise)
      .mockResolvedValueOnce({ data: { data: { results: [message], page: 1, total_pages: 1 } } })
    const pendingMetadata = store.fetchConversation('conversation-b')
    const pendingMessages = store.fetchMessages('conversation-b')

    await store.refreshMessagesAfterReconnect()
    metadata.resolve({ data: { data: { uuid: 'conversation-b' } } })
    oldPage.resolve({ data: { data: { results: [], page: 1, total_pages: 1 } } })
    await Promise.all([pendingMetadata, pendingMessages])
    expect(store.conversation.data.uuid).toBe('conversation-b')
    expect(store.conversationMessages.map(message => message.uuid)).toEqual(['b-missed'])
    expect(api.getConversationMessages).toHaveBeenLastCalledWith('conversation-b', { page: 1, page_size: 30 })
  })

  it('keeps the recovery request loading when a discarded request finishes', async () => {
    const store = setup()
    store.messages.data.purgeConversation('conversation-a')
    const oldPage = Promise.withResolvers()
    const freshPage = Promise.withResolvers()
    api.getConversationMessages.mockReturnValueOnce(oldPage.promise).mockReturnValueOnce(freshPage.promise)
    const pending = store.fetchMessages('conversation-a')
    await vi.advanceTimersByTimeAsync(350)
    expect(store.messages.loading).toBe(true)

    const recovery = store.refreshMessagesAfterReconnect()
    await vi.advanceTimersByTimeAsync(350)
    oldPage.resolve({ data: { data: { results: [oldMessage], page: 1, total_pages: 1 } } })
    await pending
    await vi.advanceTimersByTimeAsync(600)
    expect(store.messages.fetching).toBe(true)
    expect(store.messages.loading).toBe(true)

    freshPage.resolve({ data: { data: { results: [reply], page: 1, total_pages: 1 } } })
    await recovery
    await vi.advanceTimersByTimeAsync(600)
    expect(store.messages.fetching).toBe(false)
    expect(store.messages.loading).toBe(false)
  })

  it('cancels pending loading timers when reconnecting without an open conversation', async () => {
    const store = setup()
    store.messages.data.purgeConversation('conversation-a')
    const oldPage = Promise.withResolvers()
    api.getConversationMessages.mockReturnValueOnce(oldPage.promise)
    const pending = store.fetchMessages('conversation-a')
    store.conversation.data = null
    route.value.params = {}
    await store.refreshMessagesAfterReconnect()
    await vi.advanceTimersByTimeAsync(1_000)
    expect(store.messages.loading).toBe(false)
    expect(store.messages.fetching).toBe(false)
    oldPage.resolve({ data: { data: { results: [oldMessage], page: 1, total_pages: 1 } } })
    await pending
    expect(store.messages.fetching).toBe(false)
  })

  it('retains live messages arriving while invalidated history reloads', async () => {
    const store = setup()
    const freshPage = Promise.withResolvers()
    api.getConversationMessages.mockReturnValueOnce(freshPage.promise)
    const recovery = store.refreshMessagesAfterReconnect()
    await vi.advanceTimersByTimeAsync(350)
    expect(store.messages.loading).toBe(false)
    store.messages.data.addMessage('conversation-a', reply)
    freshPage.resolve({ data: { data: { results: [oldMessage], page: 1, total_pages: 1 } } })
    await recovery
    expect(store.conversationMessages.map(message => message.uuid)).toEqual([oldMessage.uuid, reply.uuid])
  })

  it('recovers an abandoned reply after history refresh fails', async () => {
    const store = setup()
    const original = Promise.withResolvers()
    const replacement = Promise.withResolvers()
    api.getConversationMessage.mockReturnValueOnce(original.promise).mockReturnValueOnce(replacement.promise)
    const pending = store.updateConversationMessage(reply)
    api.getConversationMessages.mockRejectedValueOnce(new Error('Disconnected'))

    const recovery = store.refreshMessagesAfterReconnect()
    await vi.advanceTimersByTimeAsync(0)
    original.resolve({ data: { data: { ...reply, content: 'Stale reply' } } })
    await pending
    expect(store.hasPendingMessages).toBe(true)
    expect(store.conversationMessages.map(message => message.uuid)).toEqual([oldMessage.uuid])
    expect(api.getConversationMessage).toHaveBeenCalledTimes(2)

    replacement.resolve({ data: { data: { ...reply, content: 'Fresh reply' } } })
    await recovery
    expect(store.conversationMessages.find(message => message.uuid === reply.uuid).content).toBe('Fresh reply')
    expect(store.hasPendingMessages).toBe(false)
  })

  it('keeps a later activity unread until the abandoned reply is recovered', async () => {
    const store = setup()
    const original = Promise.withResolvers()
    const replacement = Promise.withResolvers()
    api.getConversationMessage.mockReturnValueOnce(original.promise).mockReturnValueOnce(replacement.promise)
    const pending = store.updateConversationMessage(reply)
    await store.updateConversationMessage(activity)
    api.getConversationMessages.mockRejectedValueOnce(new Error('Disconnected'))
    const acknowledge = vi.fn().mockResolvedValue()
    vi.spyOn(document, 'hasFocus').mockReturnValue(true)
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    vi.stubGlobal('IntersectionObserver', class {
      observe () {}
      disconnect () {}
    })
    const app = createApp({
      setup () {
        const root = ref(document.createElement('div'))
        const marker = ref(document.createElement('div'))
        root.value.getBoundingClientRect = () => ({ top: 0, bottom: 500, height: 500 })
        marker.value.getBoundingClientRect = () => ({ top: 489, bottom: 490, height: 1 })
        useConversationRead({
          root, marker,
          conversationUUID: computed(() => store.current?.uuid),
          message: computed(() => store.conversationMessages.findLast(message => message.id > 0)),
          loading: computed(() => store.messages.loading || store.messages.fetching || store.messages.fetchingLatest || store.hasPendingMessages),
          acknowledge
        })
        return () => h('div')
      }
    })
    const host = document.createElement('div')
    app.mount(host)
    try {
      const recovery = store.refreshMessagesAfterReconnect()
      await vi.advanceTimersByTimeAsync(0)
      original.resolve({ data: { data: reply } })
      await pending
      await nextTick()
      expect(store.conversationMessages.some(message => message.uuid === reply.uuid)).toBe(false)
      expect(acknowledge).not.toHaveBeenCalled()

      replacement.resolve({ data: { data: reply } })
      await recovery
      await nextTick()
      expect(store.conversationMessages.map(message => message.uuid)).toEqual([oldMessage.uuid, reply.uuid, activity.uuid])
      expect(acknowledge).toHaveBeenCalledExactlyOnceWith('conversation-a', activity.uuid)
    } finally {
      app.unmount()
      vi.restoreAllMocks()
      vi.unstubAllGlobals()
    }
  })

  it.each([
    ['before', false], ['before', true], ['after', true]
  ])('keeps a pending reply confirmed %s recovery (reply in fetched page: %s)', async (confirmation, inPage) => {
    const store = setup()
    const pendingUUID = store.addPendingMessage('conversation-a', '<p>My reply</p>', false /* isPrivate */, { id: 7 })
    const freshPage = Promise.withResolvers()
    const sent = { ...reply, uuid: 'sent-reply', status: 'sent', type: 'outgoing', sender_type: 'agent', sender_id: 7, echo_id: pendingUUID }
    api.getConversationMessages.mockReturnValueOnce(freshPage.promise)
    const recovery = store.refreshMessagesAfterReconnect()
    if (confirmation === 'before') await store.updateConversationMessage(sent)
    freshPage.resolve({ data: { data: { results: inPage ? [oldMessage, sent] : [oldMessage], page: 1, total_pages: 1 } } })
    await recovery
    if (confirmation === 'after') await store.updateConversationMessage(sent)

    expect(store.conversationMessages.map(message => message.uuid)).toEqual([oldMessage.uuid, sent.uuid])
    if (inPage) expect(store.conversationMessages.find(message => message.uuid === sent.uuid).status).toBe('sent')
    expect(api.getConversationMessage).not.toHaveBeenCalled()
  })

  it('keeps an unconfirmed pending reply visible after recovery', async () => {
    const store = setup()
    const pendingUUID = store.addPendingMessage('conversation-a', '<p>My reply</p>', false /* isPrivate */, { id: 7 })
    api.getConversationMessages.mockResolvedValueOnce({ data: { data: { results: [oldMessage], page: 1, total_pages: 1 } } })
    await store.refreshMessagesAfterReconnect()
    expect(store.conversationMessages.map(message => message.uuid)).toEqual([oldMessage.uuid, pendingUUID])
  })

  it('keeps a deleted private note deleted when an older recovery response arrives', async () => {
    const store = setup()
    const note = { ...reply, uuid: 'private-note', private: true, type: 'outgoing', content: 'Original note', text_content: 'Original note' }
    const oldHistory = [oldMessage, { ...note }]
    store.messages.data.addMessage('conversation-a', note)
    const freshPage = Promise.withResolvers()
    api.getConversationMessages.mockReturnValueOnce(freshPage.promise)
    api.deleteMessage.mockResolvedValueOnce({ data: { data: { content: 'This note was deleted' } } })
    const recovery = store.refreshMessagesAfterReconnect()
    await store.deleteMessage('conversation-a', note.uuid)
    freshPage.resolve({ data: { data: { results: oldHistory, page: 1, total_pages: 1 } } })
    await recovery
    const messages = store.conversationMessages.filter(message => message.uuid === note.uuid)
    expect(messages).toHaveLength(1)
    expect(messages[0].content).toBe('This note was deleted')
    expect(messages[0].meta.deleted_at).toBeTruthy()
  })

  it.each([
    ['success', 'before'],
    ['success', 'after'], ['empty', 'after'], ['failure', 'after']
  ])('ignores a single message request completing with %s %s recovery finishes', async (outcome, timing) => {
    const store = setup()
    const singleMessage = Promise.withResolvers()
    api.getConversationMessage.mockReturnValueOnce(singleMessage.promise)
    const pending = store.updateConversationMessage(reply)
    const recoveryPage = Promise.withResolvers()
    api.getConversationMessages.mockReturnValueOnce(recoveryPage.promise)
    const recovery = store.refreshMessagesAfterReconnect()
    const finishRecovery = async () => {
      recoveryPage.resolve({ data: { data: { results: [oldMessage], page: 1, total_pages: 1 } } })
      await recovery
    }
    if (timing === 'after') await finishRecovery()

    if (outcome === 'failure') singleMessage.reject(new Error('Disconnected'))
    else singleMessage.resolve({ data: { data: outcome === 'success' ? reply : null } })
    await pending

    expect(store.conversationMessages.map(message => message.uuid)).toEqual([oldMessage.uuid])
    expect(store.hasPendingMessages).toBe(timing === 'before')
    expect(api.getConversationMessages).toHaveBeenCalledTimes(1)
    if (timing === 'before') await finishRecovery()
    expect(store.conversationMessages.map(message => message.uuid)).toEqual([oldMessage.uuid])
    expect(store.hasPendingMessages).toBe(false)
  })

  it('keeps a newer single message request pending when an older request finishes', async () => {
    const store = setup()
    const oldRequest = Promise.withResolvers()
    const newRequest = Promise.withResolvers()
    api.getConversationMessage.mockReturnValueOnce(oldRequest.promise).mockReturnValueOnce(newRequest.promise)
    const oldPending = store.updateConversationMessage(reply)
    api.getConversationMessages.mockResolvedValueOnce({ data: { data: { results: [oldMessage], page: 1, total_pages: 1 } } })
    await store.refreshMessagesAfterReconnect()
    const newPending = store.updateConversationMessage(reply)

    oldRequest.resolve({ data: { data: reply } })
    await oldPending
    expect(store.hasPendingMessages).toBe(true)
    expect(store.conversationMessages.map(message => message.uuid)).toEqual([oldMessage.uuid])

    newRequest.resolve({ data: { data: reply } })
    await newPending
    expect(store.hasPendingMessages).toBe(false)
    expect(store.conversationMessages.map(message => message.uuid)).toEqual([oldMessage.uuid, reply.uuid])
  })

  it('keeps send status updates received while history is refreshing', async () => {
    const store = setup()
    const sent = { ...reply, uuid: 'sent-reply', type: 'outgoing', sender_type: 'agent', status: 'pending' }
    const oldHistory = [oldMessage, { ...sent }]
    store.messages.data.addMessage('conversation-a', sent)
    const freshPage = Promise.withResolvers()
    api.getConversationMessages.mockReturnValueOnce(freshPage.promise)
    const recovery = store.refreshMessagesAfterReconnect()
    store.mergeMessageUpdate({ conversation_uuid: 'conversation-a', uuid: sent.uuid, status: 'sent' })
    freshPage.resolve({ data: { data: { results: oldHistory, page: 1, total_pages: 1 } } })
    await recovery
    expect(store.conversationMessages.find(message => message.uuid === sent.uuid).status).toBe('sent')
  })

  it('combines fresh server fields with live patches during recovery', async () => {
    const store = setup()
    const csat = { ...reply, uuid: 'csat', status: 'pending', meta: { is_csat: true } }
    store.messages.data.addMessage('conversation-a', csat)
    const freshPage = Promise.withResolvers()
    api.getConversationMessages.mockReturnValueOnce(freshPage.promise)
    const recovery = store.refreshMessagesAfterReconnect()
    store.mergeMessageUpdate({ conversation_uuid: 'conversation-a', uuid: csat.uuid, meta: { is_csat: true, rating: 0 } })
    store.messages.data.updateMessageField('conversation-a', csat.uuid, 'content', '')
    store.mergeMessageUpdate({ conversation_uuid: 'conversation-a', uuid: csat.uuid, private: false })
    freshPage.resolve({ data: { data: { results: [oldMessage, { ...csat, status: 'sent', content: 'Stale content', meta: { is_csat: true }, private: true }], page: 1, total_pages: 1 } } })
    await recovery
    const messages = store.conversationMessages.filter(message => message.uuid === csat.uuid)
    expect(messages).toHaveLength(1)
    expect(messages[0]).toMatchObject({ status: 'sent', content: '', private: false, meta: { is_csat: true, rating: 0 } })
  })

  it('retains live patches for messages returned on a later page', async () => {
    const store = setup()
    const csat = { ...oldMessage, uuid: 'older-csat', status: 'pending', meta: { is_csat: true } }
    store.messages.data.addMessages('conversation-a', [csat], 2, 2)
    const freshPage = Promise.withResolvers()
    api.getConversationMessages.mockReturnValueOnce(freshPage.promise)
      .mockResolvedValueOnce({ data: { data: { results: [{ ...csat, status: 'sent', meta: { is_csat: true } }], page: 2, total_pages: 2 } } })
    const recovery = store.refreshMessagesAfterReconnect()
    store.mergeMessageUpdate({ conversation_uuid: 'conversation-a', uuid: csat.uuid, meta: { is_csat: true, rating: 5 } })
    freshPage.resolve({ data: { data: { results: [reply], page: 1, total_pages: 2 } } })
    await recovery
    expect(store.conversationMessages.find(message => message.uuid === csat.uuid).meta.rating).toBe(5)
    await store.fetchNextMessages()
    const messages = store.conversationMessages.filter(message => message.uuid === csat.uuid)
    expect(messages).toHaveLength(1)
    expect(messages[0]).toMatchObject({ status: 'sent', meta: { rating: 5 } })
  })
})

describe('sidebar count refreshes', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-01-01T00:00:00Z'))
  })

  afterEach(() => {
    vi.clearAllTimers()
    vi.useRealTimers()
  })

  it('reuses counts across navigation for two minutes', async () => {
    const store = setup()
    await store.fetchSidebarCounts()
    vi.advanceTimersByTime(119_999)
    await store.fetchSidebarCounts()
    expect(api.getSidebarCounts).toHaveBeenCalledTimes(1)

    vi.advanceTimersByTime(1)
    await store.fetchSidebarCounts()
    expect(api.getSidebarCounts).toHaveBeenCalledTimes(2)
  })

  it('coalesces navigation requests while a count request is running', async () => {
    const store = setup()
    let finish
    api.getSidebarCounts.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const first = store.fetchSidebarCounts()
    const second = store.fetchSidebarCounts()
    expect(api.getSidebarCounts).toHaveBeenCalledTimes(1)
    finish({ data: { data: { assigned: 3 } } })
    await Promise.all([first, second])
    expect(store.sidebarCounts.assigned).toBe(3)
    expect(api.getSidebarCounts).toHaveBeenCalledTimes(1)
  })

  it('refreshes after a mutation even when an earlier count request is running', async () => {
    const store = setup()
    store.conversation.data.status = 'Open'
    let finish
    api.getSidebarCounts.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
      .mockResolvedValueOnce({ data: { data: { assigned: 2 } } })
    api.updateConversationStatus.mockResolvedValueOnce()
    const pending = store.fetchSidebarCounts()
    await store.updateStatus('conversation-a', 'Resolved')
    expect(api.getSidebarCounts).toHaveBeenCalledTimes(1)
    finish({ data: { data: { assigned: 3 } } })
    await pending
    await Promise.resolve()
    expect(api.getSidebarCounts).toHaveBeenCalledTimes(2)
    expect(store.sidebarCounts.assigned).toBe(2)
  })

  it('does not fetch counts for unrelated websocket bursts', () => {
    const store = setup()
    const client = new WebSocketClient()
    client.socket = {}
    vi.spyOn(store, 'handleConvPush').mockImplementation(() => {})
    vi.spyOn(store, 'mergeConversationUpdate').mockImplementation(() => {})
    vi.spyOn(useNotificationStore(), 'addNotification').mockImplementation(() => {})
    for (let n = 0; n < 100; n++) {
      for (const type of ['new_conversation', 'conversation_update', 'new_notification']) {
        client.handleMessage({ target: client.socket, data: JSON.stringify({
          type, data: { uuid: 'conversation-a', status: 'Open', notification_type: 'new_reply' }
        }) })
      }
    }
    expect(api.getSidebarCounts).not.toHaveBeenCalled()
  })

  it.each(['assignment', 'mention'])('refreshes real counts immediately for %s notifications', async notificationType => {
    const store = setup()
    store.sidebarCounts.assigned = 8
    store.sidebarCounts.mentioned = 5
    api.getSidebarCounts.mockResolvedValueOnce({ data: { data: { assigned: 2, mentioned: 1 } } })
    const client = new WebSocketClient()
    client.socket = {}
    client.handleMessage({ target: client.socket, data: JSON.stringify({
      type: 'new_notification', data: { notification_type: notificationType, is_read: false }
    }) })

    expect(api.getSidebarCounts).toHaveBeenCalledTimes(1)
    expect(useNotificationStore().unreadCount).toBe(1)
    await vi.advanceTimersByTimeAsync(0)
    expect(store.sidebarCounts.assigned).toBe(2)
    expect(store.sidebarCounts.mentioned).toBe(1)
    await vi.advanceTimersByTimeAsync(20_000)
    expect(api.getSidebarCounts).toHaveBeenCalledTimes(1)
  })

  it('combines assignment and mention bursts and fetches final counts after ten seconds', async () => {
    const store = setup()
    api.getSidebarCounts.mockResolvedValueOnce({ data: { data: { assigned: 1, mentioned: 0 } } })
      .mockResolvedValueOnce({ data: { data: { assigned: 77, mentioned: 12 } } })
    const client = new WebSocketClient()
    client.socket = {}
    for (let n = 0; n < 100; n++) {
      client.handleMessage({ target: client.socket, data: JSON.stringify({
        type: 'new_notification', data: { notification_type: n % 2 ? 'mention' : 'assignment', is_read: false }
      }) })
    }

    expect(useNotificationStore().unreadCount).toBe(100)
    expect(api.getSidebarCounts).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(9_999)
    expect(api.getSidebarCounts).toHaveBeenCalledTimes(1)
    expect(store.sidebarCounts.assigned).toBe(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(api.getSidebarCounts).toHaveBeenCalledTimes(2)
    expect(store.sidebarCounts.assigned).toBe(77)
    expect(store.sidebarCounts.mentioned).toBe(12)
    await vi.advanceTimersByTimeAsync(20_000)
    expect(api.getSidebarCounts).toHaveBeenCalledTimes(2)
  })

  it('limits continuous assignment events to one count refresh every ten seconds', async () => {
    setup()
    const starts = []
    const initialTime = Date.now()
    api.getSidebarCounts.mockImplementation(() => {
      starts.push(Date.now() - initialTime)
      return Promise.resolve({ data: { data: {} } })
    })
    const client = new WebSocketClient()
    client.socket = {}
    for (let n = 0; n < 35; n++) {
      client.handleMessage({ target: client.socket, data: JSON.stringify({
        type: 'new_notification', data: { notification_type: 'assignment', is_read: false }
      }) })
      await vi.advanceTimersByTimeAsync(1_000)
    }

    expect(starts).toEqual([0, 10_000, 20_000, 30_000])
    await vi.advanceTimersByTimeAsync(5_000)
    expect(starts).toEqual([0, 10_000, 20_000, 30_000, 40_000])
    await vi.advanceTimersByTimeAsync(20_000)
    expect(api.getSidebarCounts).toHaveBeenCalledTimes(5)
  })
})

describe('conversation assignees', () => {
  const agent = { id: 2194, first_name: 'Agent', last_name: 'One', avatar_url: '/avatar.png', type: 'agent', availability_status: 'online' }

  it('loads list assignees and preserves selected agent labels without an id lookup', async () => {
    const store = useConversationStore()
    const users = useUsersStore()
    api.getAllConversations.mockResolvedValueOnce({ data: { data: {
      results: [{ uuid: 'conversation-a', assigned_user_id: agent.id, assignee: agent }],
      page: 1, total_pages: 1, total: 1
    } } })

    await store.fetchConversationsList(false, 'all')
    await users.ensureUserIDs([agent.id])

    expect(store.conversations.data).toHaveLength(1)
    expect(users.options).toContainEqual(expect.objectContaining({ value: '2194', label: 'Agent One', avatar_url: '/avatar.png' }))
    expect(api.getUsersCompact).not.toHaveBeenCalled()
  })

  it('loads the assignee when opening a conversation directly', async () => {
    const store = useConversationStore()
    const users = useUsersStore()
    api.getConversation.mockResolvedValueOnce({ data: { data: { uuid: 'conversation-a', assigned_user_id: agent.id, assignee: agent } } })

    await store.fetchConversation('conversation-a')
    await users.ensureUserIDs([agent.id])

    expect(users.users).toEqual([agent])
    expect(api.getUsersCompact).not.toHaveBeenCalled()
  })

  it.each(['new_conversation', 'new_message'])('uses assignee details from %s events without an id lookup', async type => {
    const store = setup()
    const users = useUsersStore()
    const client = new WebSocketClient()
    client.socket = {}
    vi.spyOn(store, 'updateConversationMessage').mockResolvedValue()
    const payload = { uuid: 'conversation-a', assigned_user_id: agent.id, assignee: agent }

    client.handleMessage({ target: client.socket, data: JSON.stringify({
      type, data: type === 'new_message' ? { ...reply, conversation: payload } : payload
    }) })
    await users.ensureUserIDs([agent.id])

    expect(users.users).toEqual([agent])
    expect(store.conversations.data[0].assigned_user_id).toBe(agent.id)
    expect(api.getUsersCompact).not.toHaveBeenCalled()
  })

  it('handles unassignment without adding an empty agent or changing another agent', () => {
    const store = setup()
    const users = useUsersStore()
    store.handleConvPush({ uuid: 'conversation-a', assigned_user_id: agent.id, assignee: { ...agent } })
    store.handleConvPush({ uuid: 'conversation-a', assigned_user_id: null, assignee: null })

    expect(store.conversations.data[0].assigned_user_id).toBeNull()
    expect(users.users).toEqual([agent])
    expect(api.getUsersCompact).not.toHaveBeenCalled()
  })
})

describe('custom attribute updates', () => {
  it('drops removed attributes from the open conversation and the list', () => {
    const store = setup()
    const contact = () => ({ first_name: 'Sam', custom_attributes: { plan: 'pro', region: 'IN' } })
    for (const conv of [store.conversation.data, store.conversations.data[0]]) {
      Object.assign(conv, { contact_id: 9, contact: contact(), custom_attributes: { plan: 'pro', region: 'IN' } })
    }
    store.mergeConversationUpdate({ uuid: 'conversation-a', custom_attributes: { region: 'IN' } })
    store.mergeContactUpdate({ contact_id: 9, custom_attributes: {} })
    for (const conv of [store.conversation.data, store.conversations.data[0]]) {
      expect(conv.custom_attributes).toEqual({ region: 'IN' })
      expect(conv.contact).toEqual({ first_name: 'Sam', custom_attributes: {} })
    }
  })
})

describe('conversation changes during navigation', () => {
  it('keeps a successful status change on its original conversation', async () => {
    const store = setup()
    const notifications = useNotificationStore()
    const markRead = vi.spyOn(notifications, 'markAssignmentAsReadForConversation')
    store.conversation.data.status = 'Open'
    let finish
    api.updateConversationStatus.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))

    const pending = store.updateStatus('conversation-a', 'Resolved')
    expect(store.conversation.data.status).toBe('Resolved')
    store.conversation.data = { uuid: 'conversation-b', status: 'Open' }
    finish()
    await pending

    expect(api.updateConversationStatus).toHaveBeenCalledExactlyOnceWith('conversation-a', { status: 'Resolved' })
    expect(store.conversation.data).toEqual({ uuid: 'conversation-b', status: 'Open' })
    expect(markRead).toHaveBeenCalledExactlyOnceWith('conversation-a')
  })

  it('keeps the next conversation unchanged when an earlier status request fails', async () => {
    const store = setup()
    const markRead = vi.spyOn(useNotificationStore(), 'markAssignmentAsReadForConversation')
    store.conversation.data.status = 'Open'
    let fail
    api.updateConversationStatus.mockImplementationOnce(() => new Promise((resolve, reject) => { fail = reject }))

    const pending = store.updateStatus('conversation-a', 'Resolved')
    store.conversation.data = { uuid: 'conversation-b', status: 'Snoozed' }
    fail(new Error('offline'))
    await pending

    expect(store.conversation.data).toEqual({ uuid: 'conversation-b', status: 'Snoozed' })
    expect(markRead).not.toHaveBeenCalled()
  })

  it('restores the previous status after a failure while the conversation stays open', async () => {
    const store = setup()
    store.conversation.data.status = 'Open'
    api.updateConversationStatus.mockRejectedValueOnce(new Error('offline'))

    await store.updateStatus('conversation-a', 'Resolved')

    expect(store.conversation.data.status).toBe('Open')
  })

  it('uses the requested conversation when another conversation is already open', async () => {
    const store = setup()
    store.conversation.data = { uuid: 'conversation-b', status: 'Open' }
    api.updateConversationStatus.mockResolvedValueOnce()

    await store.updateStatus('conversation-a', 'Resolved')

    expect(api.updateConversationStatus).toHaveBeenCalledExactlyOnceWith('conversation-a', { status: 'Resolved' })
    expect(store.conversation.data).toEqual({ uuid: 'conversation-b', status: 'Open' })
  })

  it.each(['user', 'team'])('keeps a pending %s assignment on its original conversation', async type => {
    const store = setup()
    store.conversation.data = { uuid: 'conversation-a', assigned_user_id: 7, assigned_team_id: 3 }
    const original = store.conversation.data
    let finish
    api.updateAssignee.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))

    const pending = store.updateAssignee(type, { assignee_id: 12 })
    store.conversation.data = { uuid: 'conversation-b', assigned_user_id: 8, assigned_team_id: 4 }
    finish()
    await pending

    expect(api.updateAssignee).toHaveBeenCalledExactlyOnceWith('conversation-a', type, { assignee_id: 12 })
    expect(original[`assigned_${type}_id`]).toBe(12)
    if (type === 'team') expect(original.assigned_user_id).toBeNull()
    expect(store.conversation.data).toEqual({ uuid: 'conversation-b', assigned_user_id: 8, assigned_team_id: 4 })
  })

  it.each(['user', 'team'])('keeps a pending %s removal on its original conversation', async type => {
    const store = setup()
    store.conversation.data = { uuid: 'conversation-a', assigned_user_id: 7, assigned_team_id: 3 }
    const original = store.conversation.data
    let finish
    api.removeAssignee.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))

    const pending = store.removeAssignee(type)
    store.conversation.data = { uuid: 'conversation-b', assigned_user_id: 8, assigned_team_id: 4 }
    finish()
    await pending

    expect(api.removeAssignee).toHaveBeenCalledExactlyOnceWith('conversation-a', type)
    expect(original[`assigned_${type}_id`]).toBeNull()
    expect(store.conversation.data).toEqual({ uuid: 'conversation-b', assigned_user_id: 8, assigned_team_id: 4 })
  })
})

describe('conversation read state', () => {
  it('blocks acknowledgements while an earlier reply body is still loading', async () => {
    const store = setup()
    let finish
    api.getConversationMessage.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const incoming = store.updateConversationMessage(reply)
    await store.updateConversationMessage(activity)
    expect(store.conversationMessages.at(-1).uuid).toBe('activity')
    expect(store.hasPendingMessages).toBe(true)
    finish({ data: { data: reply } })
    await incoming
    expect(store.hasPendingMessages).toBe(false)
  })

  it('keeps failed message loads unread until refreshed successfully', async () => {
    const store = setup()
    api.getConversationMessage.mockRejectedValueOnce(new Error('offline'))
    api.getConversationMessages.mockRejectedValueOnce(new Error('offline'))
    await store.updateConversationMessage(reply)
    await store.updateConversationMessage(activity)
    expect(store.hasPendingMessages).toBe(true)
    api.getConversationMessages.mockResolvedValueOnce({ data: { data: { results: [oldMessage, reply, activity] } } })
    await store.fetchMessages('conversation-a')
    expect(store.hasPendingMessages).toBe(false)
  })

  it('recovers a missing single-message response from the latest page', async () => {
    const store = setup()
    api.getConversationMessage.mockResolvedValueOnce({ data: { data: null } })
    api.getConversationMessages.mockResolvedValueOnce({ data: { data: { results: [oldMessage, reply] } } })
    await store.updateConversationMessage(reply)
    expect(store.hasPendingMessages).toBe(false)
    expect(store.conversationMessages.at(-1).uuid).toBe(reply.uuid)
  })

  it('stops blocking acknowledgements when a refresh shows the message no longer exists', async () => {
    const store = setup()
    api.getConversationMessage.mockRejectedValueOnce(new Error('not found'))
    api.getConversationMessages.mockResolvedValueOnce({ data: { data: { results: [oldMessage] } } })
    await store.updateConversationMessage(reply)
    expect(store.hasPendingMessages).toBe(false)
  })

  it('clears the list badge only when the read reaches the last message', () => {
    const store = setup()
    store.applyConversationRead({ conversation_uuid: 'conversation-a', last_seen_at: oldMessage.created_at, read_version: 1 })
    expect(store.conversations.data[0].unread_message_count).toBe(2)
    store.applyConversationRead({ conversation_uuid: 'conversation-a', last_seen_at: reply.created_at, read_version: 2 })
    expect(store.conversations.data[0].unread_message_count).toBe(0)
  })

  it('keeps an acknowledged cached reply read when its broadcasts arrive late', async () => {
    const store = setup()
    store.messages.data.addMessage('conversation-a', reply)
    api.updateAssigneeLastSeen.mockResolvedValueOnce({ data: { data: {
      conversation_uuid: 'conversation-a', last_seen_at: reply.created_at, read_version: 1
    } } })
    await store.updateAssigneeLastSeen('conversation-a', reply.uuid)
    const client = new WebSocketClient()
    client.socket = {}

    for (const message of [oldMessage, reply, reply]) {
      client.handleMessage({ target: client.socket, data: JSON.stringify({
        type: 'new_message', data: { ...message, conversation_uuid: 'conversation-a' }
      }) })
    }

    expect(store.conversations.data[0].unread_message_count).toBe(0)
    expect(api.getConversationMessage).not.toHaveBeenCalled()
  })

  it('keeps the latest cutoff when read events arrive out of order', () => {
    const store = setup()
    store.applyConversationRead({ conversation_uuid: 'conversation-a', last_seen_at: reply.created_at, read_version: 2 })
    store.applyConversationRead({ conversation_uuid: 'conversation-a', last_seen_at: oldMessage.created_at, read_version: 1 })
    store.incrementUnread('conversation-a', reply.created_at)
    expect(store.conversations.data[0].unread_message_count).toBe(0)
    store.incrementUnread('conversation-a', activity.created_at)
    expect(store.conversations.data[0].unread_message_count).toBe(1)
  })

  it.each([7, '7'])('keeps the sender unread count stable for replies and private notes (sender: %s)', senderID => {
    const store = setup()
    const client = new WebSocketClient()
    client.socket = {}
    vi.spyOn(store, 'updateConversationMessage').mockResolvedValue()
    for (const privateNote of [false, true]) {
      client.handleMessage({ target: client.socket, data: JSON.stringify({
        type: 'new_message', data: {
          ...reply, type: 'outgoing', sender_type: 'agent', sender_id: senderID,
          private: privateNote, conversation_uuid: 'conversation-a'
        }
      }) })
      expect(store.conversations.data[0].unread_message_count).toBe(2)
    }
    expect(store.updateConversationMessage).toHaveBeenCalledTimes(2)
  })

  it.each([
    { sender_type: 'agent', sender_id: 8 },
    { sender_type: 'contact', sender_id: 7 },
    { sender_type: 'agent', sender_id: 0 },
    { sender_type: 'agent' }
  ])('keeps unread updates for messages that cannot be identified as the sender own message (%j)', sender => {
    const store = setup()
    const client = new WebSocketClient()
    client.socket = {}
    vi.spyOn(store, 'updateConversationMessage').mockResolvedValue()
    client.handleMessage({ target: client.socket, data: JSON.stringify({
      type: 'new_message', data: { ...reply, ...sender, conversation_uuid: 'conversation-a' }
    }) })
    expect(store.conversations.data[0].unread_message_count).toBe(3)
  })

  it('preserves a read event received before the conversation enters the list', () => {
    const store = setup()
    const [row] = store.conversations.data
    store.conversations.data = []
    store.applyConversationRead({ conversation_uuid: 'conversation-a', last_seen_at: reply.created_at, read_version: 1 })
    store.conversations.data = [{ ...row, unread_message_count: 0 }]
    store.incrementUnread('conversation-a', reply.created_at)
    expect(store.conversations.data[0].unread_message_count).toBe(0)
  })

  it('increments unread messages in conversations without a saved cutoff', () => {
    const store = setup()
    store.incrementUnread('conversation-a', reply.created_at)
    expect(store.conversations.data[0].unread_message_count).toBe(3)
    store.incrementUnread('missing-conversation', reply.created_at)
    expect(store.conversations.data[0].unread_message_count).toBe(3)
  })

  it('keeps mark unread after an older read event and accepts a fresh reread', async () => {
    const store = setup()
    const read = { conversation_uuid: 'conversation-a', last_seen_at: reply.created_at, read_version: 10 }
    const unread = { ...read, last_seen_at: oldMessage.created_at, read_version: 11, is_unread: true }
    store.applyConversationRead(read)
    api.markConversationAsUnread.mockResolvedValueOnce({ data: { data: unread } })

    await store.markAsUnread('conversation-a')
    expect(store.conversations.data[0].unread_message_count).toBe(1)
    store.applyConversationRead(read)
    store.applyConversationRead({ ...read, last_seen_at: oldMessage.created_at, read_version: 9 })
    expect(store.conversations.data[0].unread_message_count).toBe(1)

    store.applyConversationRead({ ...read, read_version: 12 })
    expect(store.conversations.data[0].unread_message_count).toBe(0)
    store.applyConversationRead(unread)
    expect(store.conversations.data[0].unread_message_count).toBe(0)
  })

  it('ignores a delayed mark unread response after a newer read event', async () => {
    const store = setup()
    let finishUnread
    api.markConversationAsUnread.mockImplementationOnce(() => new Promise(resolve => { finishUnread = resolve }))
    const pending = store.markAsUnread('conversation-a')
    store.applyConversationRead({ conversation_uuid: 'conversation-a', last_seen_at: reply.created_at, read_version: 3 })
    finishUnread({ data: { data: {
      conversation_uuid: 'conversation-a', last_seen_at: oldMessage.created_at, read_version: 2, is_unread: true
    } } })
    await pending
    expect(store.conversations.data[0].unread_message_count).toBe(0)
  })

  it('applies mark unread from another tab and resets the cutoff', () => {
    const store = setup()
    store.applyConversationRead({ conversation_uuid: 'conversation-a', last_seen_at: reply.created_at, read_version: 1 })
    const client = new WebSocketClient()
    client.socket = {}
    client.handleMessage({ target: client.socket, data: JSON.stringify({ type: 'conversation_read', data: {
      conversation_uuid: 'conversation-a', last_seen_at: oldMessage.created_at, read_version: 2, is_unread: true
    } }) })
    expect(store.conversations.data[0].unread_message_count).toBe(1)
    store.incrementUnread('conversation-a', activity.created_at)
    expect(store.conversations.data[0].unread_message_count).toBe(2)
  })

  it.each([false, true])('retains an arriving reply while the first page loads (page includes reply: %s)', async includesReply => {
    const store = setup()
    store.messages.data.purgeConversation('conversation-a')
    let finishPage
    api.getConversationMessages.mockImplementationOnce(() => new Promise(resolve => { finishPage = resolve }))
    api.getConversationMessage.mockResolvedValueOnce({ data: { data: reply } })
    const firstPage = store.fetchMessages('conversation-a')

    await store.updateConversationMessage(reply)
    expect(store.conversationMessages.map(message => message.uuid)).toEqual([reply.uuid])
    expect(store.hasPendingMessages).toBe(false)
    expect(store.messages.fetching).toBe(true)
    expect(store.messages.data.getLastFetchedPage('conversation-a')).toBe(0)

    finishPage({ data: { data: { results: includesReply ? [oldMessage, reply] : [oldMessage], page: 1, total_pages: 2 } } })
    await firstPage
    expect(store.conversationMessages.map(message => message.uuid)).toEqual([oldMessage.uuid, reply.uuid])
    expect(store.messages.data.getLastFetchedPage('conversation-a')).toBe(1)
    expect(store.currentConversationHasMoreMessages).toBe(true)
  })

  it('loads history when only a live reply has been cached', async () => {
    const store = setup()
    store.messages.data.purgeConversation('conversation-a')
    api.getConversationMessage.mockResolvedValueOnce({ data: { data: reply } })
    await store.updateConversationMessage(reply)
    api.getConversationMessages.mockResolvedValueOnce({ data: { data: { results: [oldMessage], page: 1, total_pages: 1 } } })
    await store.fetchMessages('conversation-a')
    expect(api.getConversationMessages).toHaveBeenCalledWith('conversation-a', { page: 1, page_size: 30 })
    expect(store.conversationMessages.map(message => message.uuid)).toEqual([oldMessage.uuid, reply.uuid])
  })
})

describe('conversations leaving a view', () => {
  const row = (n, extra = {}) => ({
    uuid: `c${n}`, status: 'Open', priority: 'High', assigned_user_id: 7, assigned_team_id: 3,
    last_message_at: new Date(Date.UTC(2026, 0, 1) - n * 1000).toISOString(), ...extra
  })
  const rows = (from, to) => Array.from({ length: to - from + 1 }, (_, i) => row(from + i))
  let viewFilters
  const respond = (results, total = results.length, page = 1) => api.getViewConversations.mockResolvedValueOnce({
    data: { data: { results, total, page, total_pages: Math.ceil(total / 25), filters: viewFilters } }
  })
  const listed = store => store.conversationsList.map(c => c.uuid)
  const condition = (field, value, operator = 'equals') => ({ model: 'conversations', field, operator, value })

  const openView = async (filters, results, total) => {
    const store = useConversationStore()
    store.statuses = [{ id: '1', name: 'Open' }, { id: '3', name: 'Resolved' }]
    store.priorities = [{ id: '1', name: 'Low' }, { id: '3', name: 'High' }]
    viewFilters = { logic: 'AND', rules: [{ logic: 'AND', rules: filters }] }
    store.setListStatus('', false)
    respond(results, total)
    await store.fetchConversationsList(false, 'view', 0, [], '5')
    return store
  }

  it('hides a resolved conversation and shows it again when it reopens', async () => {
    const store = await openView([condition('status_id', '1')], [row(1), row(2)])
    store.conversation.data = row(1)
    store.selectAll()

    store.mergeConversationUpdate({ uuid: 'c1', status: 'Resolved' })
    expect(listed(store)).toEqual(['c2'])
    expect(store.conversations.total).toBe(1)
    expect([...store.selectedUUIDs]).toEqual(['c2'])
    expect(store.conversation.data).toMatchObject({ uuid: 'c1', status: 'Resolved' })

    store.mergeConversationUpdate({ uuid: 'c1', status: 'Open' })
    expect(listed(store)).toEqual(['c1', 'c2'])
    expect(store.conversations.total).toBe(2)
  })

  it('selects the clicked conversation when the last clicked one left the view', async () => {
    const store = await openView([condition('status_id', '1')], rows(1, 4))
    store.toggleSelect('c1')
    store.mergeConversationUpdate({ uuid: 'c1', status: 'Resolved' })

    store.toggleSelect('c2', true)
    expect([...store.selectedUUIDs]).toEqual(['c2'])
    store.toggleSelect('c4', true)
    expect([...store.selectedUUIDs]).toEqual(['c2', 'c3', 'c4'])
  })

  it.each([
    ['priority', condition('priority_id', '3'), { priority: 'Low' }],
    ['agent', condition('assigned_user_id', '7'), { assigned_user_id: null }],
    ['team', condition('assigned_team_id', '3'), { assigned_team_id: 4 }]
  ])('hides a conversation when its %s stops matching', async (_, filter, change) => {
    const store = await openView([filter], [row(1), row(2)])
    store.handleConvPush(row(1, change))
    expect(listed(store)).toEqual(['c2'])
  })

  it('keeps a conversation when the view only filters on fields it cannot check', async () => {
    const store = await openView([condition('tags', '[3]', 'contains')], [row(1)])
    store.handleConvPush(row(1, { status: 'Resolved', priority: 'Low', assigned_user_id: null }))
    expect(listed(store)).toEqual(['c1'])
  })

  it('keeps returned rows when the view was edited after its filters were loaded', async () => {
    const store = await openView([condition('status_id', '1')], [row(1, { status: 'Resolved' })])
    store.mergeConversationUpdate({ uuid: 'c1', waiting_since: null })
    expect(listed(store)).toEqual(['c1'])
  })

  it('ignores a late response for the same page after a silent refresh', async () => {
    const store = await openView([], [row(1)])
    const slow = Promise.withResolvers()
    api.getViewConversations.mockReturnValueOnce(slow.promise)
    const pending = store.fetchConversationsList(true, 'view', 0, [], '5')
    respond([row(2)])
    await store.fetchFirstPageConversations()
    slow.resolve({ data: { data: { results: [row(1)], total: 1, page: 1, total_pages: 1, filters: viewFilters } } })
    await pending
    expect(listed(store)).toEqual(['c2'])
    expect(store.conversations.fetching).toBe(false)
    expect(store.conversations.loading).toBe(false)
  })

  it('uses the filters returned with the refreshed rows after a shared view changes', async () => {
    const store = await openView([condition('status_id', '1')], [row(1)])
    viewFilters = [condition('status_id', '3')]
    const resolved = row(2, { status: 'Resolved' })
    respond([resolved])
    respond([resolved])
    await store.fetchFirstPageConversations()
    expect(store.conversations.viewFilters).toEqual(viewFilters)
    expect(listed(store)).toEqual(['c2'])
    store.mergeConversationUpdate({ uuid: 'c2', status: 'Open' })
    expect(listed(store)).toEqual([])
  })

  it.each(['sort', 'status'])('drops an excluded status after a shared view edit and a %s change', async (change) => {
    route.value = { params: { viewID: '5' } }
    const store = await openView([], [row(1)])
    viewFilters = [condition('status_id', '1', 'not equals')]
    respond([])
    respond([row(2, { status: 'Resolved' })])
    if (change === 'sort') {
      store.setListStatus('Open', false)
      store.conversations.sortField = 'oldest'
      store.setListSortField('newest')
    } else {
      store.setListStatus('Open')
    }
    await vi.waitFor(() => expect(listed(store)).toEqual(['c2']))
    expect(store.getListStatus).toBe('')
  })

  it('removes rows the server no longer returns on a refresh', async () => {
    const store = await openView([condition('tags', '[3]', 'contains')], [row(1), row(2)])
    store.conversation.data = row(1)
    store.selectAll()
    respond([row(2), row(3)])
    await store.fetchFirstPageConversations()
    expect(listed(store)).toEqual(['c2', 'c3'])
    expect([...store.selectedUUIDs]).toEqual(['c2'])

    store.handleConvPush(row(1, { assigned_user_id: 12 }))
    expect(store.conversation.data.assigned_user_id).toBe(12)
  })

  it('keeps lower rows on a refresh once more pages are loaded', async () => {
    const store = await openView([condition('status_id', '1')], rows(1, 25), 60)
    respond(rows(26, 50), 60, 2)
    await store.fetchConversationsList(false, 'view', 0, [], '5', 2)
    store.mergeConversationUpdate({ uuid: 'c1', status: 'Resolved' })

    respond(rows(2, 26), 59)
    await store.fetchFirstPageConversations()
    expect(store.conversations.data.map(c => c.uuid)).toEqual(rows(2, 50).map(c => c.uuid))
    expect(store.conversations.total).toBe(59)
  })

  it('drops rows outside the picked status before trimming two full pages', async () => {
    const store = await openView([condition('status_id', '3')], rows(1, 25), 50)
    store.setListStatus('Open', /* fetch */ false)
    respond(rows(26, 50), 50, 2)
    await store.fetchConversationsList(false, 'view', 0, [], '5', 2)
    store.selectAll()
    store.mergeConversationUpdate({ uuid: 'c30', status: 'Resolved' })

    respond(rows(0, 24), 50)
    await store.fetchFirstPageConversations()
    expect(listed(store)).toEqual([...rows(0, 29), ...rows(31, 50)].map(c => c.uuid))
    expect(store.selectedUUIDs.has('c50')).toBe(true)
    expect(store.conversations.hasMore).toBe(false)
  })

  it('leaves other lists as they are', async () => {
    const store = useConversationStore()
    store.setListStatus('Open', false)
    const respondAll = results => api.getAllConversations.mockResolvedValueOnce({ data: { data: { results, total: results.length, page: 1, total_pages: 1 } } })
    respondAll([row(1), row(2)])
    await store.fetchConversationsList(false, 'all')
    respondAll([row(2)])
    await store.fetchFirstPageConversations()
    expect(listed(store)).toEqual(['c1', 'c2'])
  })
})
