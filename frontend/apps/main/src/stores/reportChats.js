import { ref } from 'vue'
import { useStorage } from '@vueuse/core'
import { defineStore } from 'pinia'
import api from '@main/api'

// Holds the agent's past questions about reports and whether an AI provider is set up to answer.
export const useReportChatStore = defineStore('reportChats', () => {
  // Remembered between visits, so the sidebar does not grow an item after it is drawn.
  const enabled = useStorage('reportsAskAI', false)
  const chats = ref([])
  // The chat open in the side sheet, which stays the same from page to page.
  const currentID = ref(0)
  let request

  const fetchChats = () => {
    request = api
      .getReportChats()
      .then(({ data }) => {
        enabled.value = data.data.enabled
        chats.value = data.data.results
      })
      // Ask Juno stays hidden until the next attempt.
      .catch(() => (request = null))
    return request
  }
  // Without a provider it asks again, since one can be added in the meantime.
  const ensureChats = () => (enabled.value && request) || fetchChats()

  const deleteChat = async (id) => {
    await api.deleteReportChat(id)
    chats.value = chats.value.filter((chat) => chat.id !== id)
    if (currentID.value === id) currentID.value = 0
  }

  return { enabled, chats, currentID, fetchChats, ensureChats, deleteChat }
})
