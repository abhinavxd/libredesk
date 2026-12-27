// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { HOLD_RESULT, useHeldReplyStore } from './heldReply'

const { toast } = vi.hoisted(() => ({
  toast: Object.assign(vi.fn(), { dismiss: vi.fn() })
}))
vi.mock('vue-sonner', () => ({ toast }))
vi.mock('@/features/conversation/UndoSendToast.vue', () => ({ default: {} }))

beforeEach(() => {
  vi.useFakeTimers()
  vi.clearAllMocks()
  setActivePinia(createPinia())
})

afterEach(() => vi.useRealTimers())

it('sends once the wait is over and stays held until released', async () => {
  const store = useHeldReplyStore()
  const sent = store.hold('conversation-a', 'Jordan Lee', 5)

  await vi.advanceTimersByTimeAsync(5000)

  expect(await sent).toBe(HOLD_RESULT.SEND)
  expect(store.isHeld('conversation-a')).toBe(true)
  store.release('conversation-a')
  expect(store.isHeld('conversation-a')).toBe(false)
})

it('undo cancels only its own reply', async () => {
  const store = useHeldReplyStore()
  const first = store.hold('conversation-a', 'Jordan Lee', 5)
  const second = store.hold('conversation-b', 'Sam Rivera', 5)

  toast.mock.calls[0][1].componentProps.onUndo()

  expect(await first).toBe(HOLD_RESULT.UNDO)
  await vi.advanceTimersByTimeAsync(5000)
  expect(await second).toBe(HOLD_RESULT.SEND)
})

it('does not send a reply that was paused past its countdown', async () => {
  const store = useHeldReplyStore()
  const held = store.hold('conversation-a', 'Jordan Lee', 5)

  vi.setSystemTime(Date.now() + 60 * 60 * 1000)
  await vi.advanceTimersByTimeAsync(5000)

  expect(await held).toBe(HOLD_RESULT.LATE)
})
