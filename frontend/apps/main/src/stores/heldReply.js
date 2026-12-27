import { computed, markRaw, ref } from 'vue'
import { defineStore } from 'pinia'
import { useEventListener } from '@vueuse/core'
import { toast } from 'vue-sonner'
import UndoSendToast from '@/features/conversation/UndoSendToast.vue'

export const HOLD_RESULT = { SEND: 'send', UNDO: 'undo', LATE: 'late' }

// A timer this late means the computer slept. The reply then stays a draft.
const MAX_LATE_MS = 60 * 1000

export const useHeldReplyStore = defineStore('heldReply', () => {
  // Conversations whose reply is waiting or being sent.
  const heldUUIDs = ref(new Set())

  const hasHeld = computed(() => heldUUIDs.value.size > 0)

  const isHeld = (uuid) => heldUUIDs.value.has(uuid)

  const release = (uuid) => heldUUIDs.value.delete(uuid)

  // Resolves to a HOLD_RESULT. The reply stays held until the sender calls release.
  const hold = (uuid, seconds) => {
    heldUUIDs.value.add(uuid)
    const sendAt = Date.now() + seconds * 1000
    return new Promise((resolve) => {
      const timer = setTimeout(() => {
        toast.dismiss(toastID)
        resolve(Date.now() - sendAt > MAX_LATE_MS ? HOLD_RESULT.LATE : HOLD_RESULT.SEND)
      }, seconds * 1000)
      // Without an ID the library numbers toasts from 0, and dismissing 0 closes all of them.
      const toastID = `held-reply-${uuid}-${sendAt}`
      // Closing the toast only hides it, the reply is still sent.
      toast(markRaw(UndoSendToast), {
        id: toastID,
        duration: Infinity,
        classes: { toast: 'w-[260px] py-[7px] inset-x-0 min-[601px]:mx-auto', content: 'flex-1' },
        componentProps: {
          onUndo: () => {
            clearTimeout(timer)
            toast.dismiss(toastID)
            resolve(HOLD_RESULT.UNDO)
          }
        }
      })
    })
  }

  // Closing the tab drops the wait, so the reply would stay a draft.
  useEventListener('beforeunload', (event) => {
    if (hasHeld.value) event.preventDefault()
  })

  return { hasHeld, isHeld, hold, release }
})
