// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useHeldReplyStore } from './heldReply'

const { custom, dismiss } = vi.hoisted(() => ({ custom: vi.fn(() => 'toast'), dismiss: vi.fn() }))
vi.mock('vue-sonner', () => ({ toast: { custom, dismiss } }))
vi.mock('@/features/conversation/UndoSendToast.vue', () => ({ default: {} }))

beforeEach(() => {
  vi.useFakeTimers()
  vi.clearAllMocks()
  setActivePinia(createPinia())
})

afterEach(() => vi.useRealTimers())

it('sends once the wait is over and stays held until released', async () => {
  const store = useHeldReplyStore()
  const sent = store.hold('conversation-a', '101', 5)

  await vi.advanceTimersByTimeAsync(5000)

  expect(await sent).toBe(true)
  expect(store.isHeld('conversation-a')).toBe(true)
  store.release('conversation-a')
  expect(store.isHeld('conversation-a')).toBe(false)
})

it('undo cancels only its own reply', async () => {
  const store = useHeldReplyStore()
  const first = store.hold('conversation-a', '101', 5)
  const second = store.hold('conversation-b', '102', 5)

  custom.mock.calls[0][1].componentProps.onUndo()

  expect(await first).toBe(false)
  expect(store.isHeld('conversation-a')).toBe(false)
  await vi.advanceTimersByTimeAsync(5000)
  expect(await second).toBe(true)
})
