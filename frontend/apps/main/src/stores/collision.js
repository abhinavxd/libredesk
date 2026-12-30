import { computed, ref, watch } from 'vue'
import { defineStore } from 'pinia'
import { useConversationStore } from '@main/stores/conversation'
import { useUserStore } from '@main/stores/user'
import { useUsersStore } from '@main/stores/users'
import { leaveConversation } from '@main/websocket'

// Longer than a pause between sentences, so the notice stays while a teammate thinks.
const REPLYING_TIMEOUT = 10000

export const useCollisionStore = defineStore('collision', () => {
  const conversationStore = useConversationStore()
  const userStore = useUserStore()
  const usersStore = useUsersStore()

  const viewers = ref({ uuid: '', agentIDs: [] })
  const replyingIDs = ref(new Set())
  const replyingTimers = new Map()
  // The newest message each unsent reply was started after, by conversation UUID.
  const replyStarts = new Map()

  const openUUID = computed(() =>
    conversationStore.isConversationOpen ? conversationStore.current.uuid : ''
  )

  const otherViewers = computed(() => {
    if (!openUUID.value || viewers.value.uuid !== openUUID.value) return []
    return viewers.value.agentIDs
      .filter((id) => id !== Number(userStore.userID))
      .map((id) => usersStore.users.find((user) => Number(user.id) === id))
      .filter(Boolean)
  })

  const replyingViewers = computed(() =>
    otherViewers.value.filter((user) => replyingIDs.value.has(Number(user.id)))
  )

  function setViewers ({ conversation_uuid, agent_ids }) {
    viewers.value = { uuid: conversation_uuid, agentIDs: agent_ids }
    usersStore.ensureUserIDs(agent_ids.filter((id) => id !== Number(userStore.userID)))
    for (const id of [...replyingIDs.value]) {
      if (!agent_ids.includes(id)) stopReplying(id)
    }
  }

  function setReplying ({ conversation_uuid, agent_id }) {
    if (conversation_uuid !== viewers.value.uuid) return
    clearTimeout(replyingTimers.get(agent_id))
    replyingIDs.value.add(agent_id)
    replyingTimers.set(agent_id, setTimeout(() => stopReplying(agent_id), REPLYING_TIMEOUT))
  }

  function stopReplying (agentID) {
    clearTimeout(replyingTimers.get(agentID))
    replyingTimers.delete(agentID)
    replyingIDs.value.delete(agentID)
  }

  function clearReplying (uuid, agentID) {
    if (uuid === viewers.value.uuid) stopReplying(agentID)
  }

  // Keeps the first UUID, since later messages arrive while the reply is being written.
  function startReply (uuid, messageUUID) {
    if (messageUUID && !replyStarts.has(uuid)) replyStarts.set(uuid, messageUUID)
  }

  function setReplyStart (uuid, messageUUID) {
    if (messageUUID) replyStarts.set(uuid, messageUUID)
  }

  watch(openUUID, (uuid, previousUUID) => {
    if (!previousUUID) return
    leaveConversation(previousUUID)
    setViewers({ conversation_uuid: '', agent_ids: [] })
  })

  return {
    otherViewers,
    replyingViewers,
    setViewers,
    setReplying,
    clearReplying,
    startReply,
    getReplyStart: (uuid) => replyStarts.get(uuid) || '',
    setReplyStart,
    clearReply: (uuid) => replyStarts.delete(uuid)
  }
})
