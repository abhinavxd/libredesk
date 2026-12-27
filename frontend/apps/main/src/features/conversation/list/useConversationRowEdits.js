import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useConversationStore } from '@main/stores/conversation'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents'
import api from '@main/api'

// The live update that follows each change refreshes the row.
export function useConversationRowEdits() {
  const conversationStore = useConversationStore()
  const emitter = useEmitter()

  const save = async (request) => {
    try {
      await request
      conversationStore.fetchSidebarCounts({ force: true })
    } catch (error) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
    }
  }

  const setPriority = (uuid, priority) => save(api.updateConversationPriority(uuid, { priority }))

  const assign = (uuid, type, value) =>
    save(
      value === 'none'
        ? api.removeAssignee(uuid, type)
        : api.updateAssignee(uuid, type, { assignee_id: parseInt(value, 10) })
    )

  return { setStatus: conversationStore.updateStatus, setPriority, assign }
}
