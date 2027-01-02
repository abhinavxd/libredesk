// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { WebSocketClient } from './websocket'
import { WS_EVENT } from '@main/constants/websocket'

const { conversationStore, connectionStore } = vi.hoisted(() => ({
  conversationStore: {
    conversations: { data: [{ uuid: 'conversation-a' }] },
    conversation: { data: { uuid: 'conversation-a' } },
    isConversationOpen: true,
    refreshMessagesAfterReconnect: vi.fn()
  },
  connectionStore: { setConnecting: vi.fn(), setConnectionFailed: vi.fn() }
}))

vi.mock('@main/stores/conversation', () => ({ useConversationStore: () => conversationStore }))
vi.mock('@main/stores/collision', () => ({ useCollisionStore: () => ({}) }))
vi.mock('@main/stores/connection', () => ({ useConnectionStore: () => connectionStore }))
vi.mock('@main/stores/notification', () => ({ useNotificationStore: () => ({}) }))
vi.mock('@main/stores/users', () => ({ useUsersStore: () => ({}) }))
vi.mock('@main/stores/user', () => ({ useUserStore: () => ({}) }))
vi.mock('@shared-ui/composables/useNotificationSound', () => ({ playNotificationSound: vi.fn() }))

let sockets
let listeners

class FakeSocket {
  static CONNECTING = 0
  static OPEN = 1

  constructor () {
    this.readyState = FakeSocket.CONNECTING
    this.listeners = {}
    this.sent = []
    this.closed = false
    sockets.push(this)
  }

  addEventListener (type, handler) { this.listeners[type] = handler }
  send (payload) { this.sent.push(JSON.parse(payload)) }
  close () { this.closed = true }
  emit (type) {
    if (type === 'open') this.readyState = FakeSocket.OPEN
    this.listeners[type]({ target: this })
  }
}

beforeEach(() => {
  sockets = []
  listeners = {}
  vi.clearAllMocks()
  vi.useFakeTimers()
  vi.stubGlobal('WebSocket', FakeSocket)
  vi.spyOn(window, 'addEventListener').mockImplementation((type, listener) => { listeners[type] = listener })
})

afterEach(() => {
  vi.clearAllTimers()
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('websocket reconnect timers', () => {
  it('restores subscriptions and history when focus arrives during the retry delay', () => {
    const client = new WebSocketClient()
    client.init()
    client.reconnect()
    listeners.focus()
    vi.advanceTimersByTime(1000)
    const current = sockets[1]
    current.emit('open')

    expect(current.sent).toEqual([
      { type: WS_EVENT.LIST_SUBSCRIBE_REPLACE, data: { uuids: ['conversation-a'] } },
      { type: WS_EVENT.CONVERSATION_SUBSCRIBE, data: { conversation_uuid: 'conversation-a' } }
    ])
    expect(conversationStore.refreshMessagesAfterReconnect).toHaveBeenCalledOnce()
  })

  it('lets focus restart retries after reaching the attempt limit', () => {
    const client = new WebSocketClient()
    client.init()
    client.reconnectAttempts = client.maxReconnectAttempts
    client.reconnect()
    expect(connectionStore.setConnectionFailed).toHaveBeenLastCalledWith(true)

    listeners.focus()
    vi.advanceTimersByTime(1000)
    sockets[1].emit('open')

    expect(sockets).toHaveLength(2)
    expect(connectionStore.setConnectionFailed).toHaveBeenLastCalledWith(false)
    expect(conversationStore.refreshMessagesAfterReconnect).toHaveBeenCalledOnce()
  })

  it('keeps a successful connection and its subscriptions after focus schedules another retry', () => {
    const client = new WebSocketClient()
    client.init()
    client.reconnect()
    vi.advanceTimersByTime(1000)
    const current = sockets[1]
    listeners.focus()
    current.emit('open')
    vi.advanceTimersByTime(1000)

    expect(sockets).toHaveLength(2)
    expect(client.socket).toBe(current)
    expect(current.closed).toBe(false)
    expect(client.reconnectTimer).toBeNull()
    expect(current.sent).toEqual([
      { type: WS_EVENT.LIST_SUBSCRIBE_REPLACE, data: { uuids: ['conversation-a'] } },
      { type: WS_EVENT.CONVERSATION_SUBSCRIBE, data: { conversation_uuid: 'conversation-a' } }
    ])
    expect(conversationStore.refreshMessagesAfterReconnect).toHaveBeenCalledOnce()
  })

  it('keeps the current retry when a superseded socket opens', () => {
    const client = new WebSocketClient()
    client.init()
    const superseded = sockets[0]
    client.reconnect()
    vi.advanceTimersByTime(1000)
    listeners.focus()
    const timer = client.reconnectTimer
    superseded.emit('open')

    expect(client.reconnectTimer).toBe(timer)
    expect(conversationStore.refreshMessagesAfterReconnect).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1000)
    expect(sockets).toHaveLength(3)
  })
})
