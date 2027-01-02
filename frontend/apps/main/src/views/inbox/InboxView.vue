<template>
  <ConversationPlaceholder v-if="['inbox', 'team-inbox', 'view-inbox'].includes(route.name)" />
  <router-view />
</template>

<script setup>
import { computed, watch, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { useIntervalFn, useDocumentVisibility } from '@vueuse/core'
import { useConversationStore } from '@main/stores/conversation'
import { CONVERSATION_LIST_TYPE } from '@main/constants/conversation'
import ConversationPlaceholder from '@/features/conversation/ConversationPlaceholder.vue'

const route = useRoute()
const type = computed(() => route.params.type)
const teamID = computed(() => route.params.teamID)
const viewID = computed(() => route.params.viewID)

const conversationStore = useConversationStore()

let lastFetchedKey = ''

const storeHasCurrentList = () => {
  const c = conversationStore.conversations
  if (!c.initialized) return false
  if (viewID.value) return c.listType === CONVERSATION_LIST_TYPE.VIEW && String(c.viewID) === String(viewID.value)
  if (type.value) return c.listType === type.value
  if (teamID.value) return c.listType === CONVERSATION_LIST_TYPE.TEAM_UNASSIGNED && String(c.teamID) === String(teamID.value)
  return false
}

const fetchForCurrentRoute = () => {
  if (!type.value && !teamID.value && !viewID.value) return

  const key = `${type.value || ''}|${teamID.value || ''}|${viewID.value || ''}`
  if (key === lastFetchedKey) return
  lastFetchedKey = key

  // List already loaded: soft-refresh in place. A full fetch resets the list first and blanks it.
  if (storeHasCurrentList()) {
    // Coming back shows a view as saved again, and ends All in the other lists.
    const status = viewID.value ? '' : conversationStore.getListStatus || conversationStore.persistedListStatus
    if (status !== conversationStore.getListStatus) conversationStore.setListStatus(status)
    else conversationStore.refreshConversationList()
    return
  }

  if (viewID.value) {
    // Drops a request that is still loading another status of this view.
    conversationStore.resetConversations()
    conversationStore.setListStatus('', false)
    conversationStore.fetchConversationsList(true, CONVERSATION_LIST_TYPE.VIEW, 0, [], viewID.value)
    return
  }

  // A status picked in a view and All both end here, which restores the status the lists had.
  if (conversationStore.conversations.listType === CONVERSATION_LIST_TYPE.VIEW || !conversationStore.getListStatus) {
    conversationStore.resetConversations()
    conversationStore.setListStatus(conversationStore.persistedListStatus, false)
  }
  if (type.value) {
    conversationStore.fetchConversationsList(true, type.value)
  } else {
    conversationStore.fetchConversationsList(true, CONVERSATION_LIST_TYPE.TEAM_UNASSIGNED, teamID.value)
  }
}

onMounted(fetchForCurrentRoute)

const visibility = useDocumentVisibility()
const { pause, resume } = useIntervalFn(
  () => conversationStore.refreshConversationList(),
  120000
)
watch(visibility, v => {
  if (v === 'visible') {
    conversationStore.refreshConversationList()
    resume()
  } else {
    pause()
  }
})

watch([type, teamID, viewID], fetchForCurrentRoute)
</script>
