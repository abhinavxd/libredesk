import { onScopeDispose, ref, watch } from 'vue'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import api from '@main/api'
import { useReportChatStore } from '@main/stores/reportChats'

const POLL_MS = 1500

// Loads the chat with the ID in chatID, sends questions and follows the answer while the server writes it.
export function useReportChat(chatID) {
  const store = useReportChatStore()
  const chat = ref(null)
  const loading = ref(false)
  const sending = ref(false)
  const error = ref('')
  let timer
  let isDisposed = false

  // A request can still answer after the page closed.
  const poll = () => {
    clearTimeout(timer)
    if (!isDisposed) timer = setTimeout(load, POLL_MS)
  }
  const show = (next) => {
    chat.value = next
    clearTimeout(timer)
    if (next?.running) poll()
  }

  const load = async () => {
    const id = chatID.value
    error.value = ''
    try {
      const { data } = await api.getReportChat(id)
      if (chatID.value === id) show(data.data)
    } catch (err) {
      if (chatID.value !== id) return
      // The server keeps writing the answer when one request for it is lost.
      if (chat.value?.running && !(err.response?.status < 500)) {
        poll()
        return
      }
      if (chat.value) chat.value.running = false
      error.value = handleHTTPError(err).message
    }
  }

  // Returns whether the question was sent.
  const ask = async (message, context) => {
    sending.value = true
    error.value = ''
    const id = chatID.value
    try {
      const payload = { message, ...context }
      const { data } = await (id ? api.askReportChat(id, payload) : api.createReportChat(payload))
      store.fetchChats()
      if (chatID.value !== id) return true
      show(data.data)
      chatID.value = data.data.id
      return true
    } catch (err) {
      if (chatID.value === id) error.value = handleHTTPError(err).message
      return false
    } finally {
      sending.value = false
    }
  }

  watch(
    chatID,
    async (id) => {
      if (id && chat.value?.id === id) return
      show(null)
      error.value = ''
      loading.value = false
      if (!id) return
      loading.value = true
      await load()
      if (chatID.value === id) loading.value = false
    },
    { immediate: true }
  )
  onScopeDispose(() => {
    isDisposed = true
    clearTimeout(timer)
  })

  return { chat, loading, sending, error, load, ask }
}
