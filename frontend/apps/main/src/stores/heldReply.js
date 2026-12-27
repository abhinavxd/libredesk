import { markRaw, ref } from 'vue'
import { defineStore } from 'pinia'
import { useEventListener } from '@vueuse/core'
import { toast } from 'vue-sonner'
import UndoSendToast from '@/features/conversation/UndoSendToast.vue'

export const useHeldReplyStore = defineStore('heldReply', () => {
  // Conversations with a reply that is waiting to be sent or is being sent.
  const heldUUIDs = ref(new Set())

  const isHeld = (uuid) => heldUUIDs.value.has(uuid)

  const release = (uuid) => heldUUIDs.value.delete(uuid)

  // Resolves to true once the wait is over and to false on undo. After true the reply stays held until the sender calls release.
  const hold = (uuid, referenceNumber, seconds) => {
    heldUUIDs.value.add(uuid)
    return new Promise((resolve) => {
      const timer = setTimeout(() => {
        toast.dismiss(toastID)
        resolve(true)
      }, seconds * 1000)
      const toastID = toast.custom(markRaw(UndoSendToast), {
        duration: Infinity,
        dismissible: false,
        componentProps: {
          referenceNumber,
          sendAt: Date.now() + seconds * 1000,
          onUndo: () => {
            clearTimeout(timer)
            toast.dismiss(toastID)
            release(uuid)
            resolve(false)
          }
        }
      })
    })
  }

  // Closing the tab drops the wait, so the reply would stay a draft.
  useEventListener('beforeunload', (event) => {
    if (heldUUIDs.value.size > 0) event.preventDefault()
  })

  return { isHeld, hold, release }
})
