import { computed, ref, watch } from 'vue'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents'
import api from '@main/api'

const PAGE_SIZE = 10
// The API returns at most this many rows in one request.
const MAX_ROWS = 500
export const ALL_STATUSES = 'all'

export function useContactConversations(contactId) {
  const emitter = useEmitter()
  const conversations = ref([])
  const statuses = ref([])
  const status = ref(ALL_STATUSES)
  const total = ref(0)
  const isLoading = ref(false)
  const hasFailed = ref(false)
  let latestFetchId = 0

  // The API leaves out statuses without conversations, but the filter still has to name the selected one.
  const withSelectedStatus = (latest) => {
    const selected = statuses.value.find(({ id }) => String(id) === status.value)
    if (!selected || latest.some(({ id }) => id === selected.id)) return latest
    return [...latest, { ...selected, count: 0 }]
  }

  const allCount = computed(() => statuses.value.reduce((sum, { count }) => sum + count, 0))

  // Every fetch starts at the newest row, so a conversation that moves up is never skipped.
  const fetchRows = async (limit, { isReload }) => {
    const fetchId = ++latestFetchId
    isLoading.value = true
    if (isReload) hasFailed.value = false
    try {
      const params = { page: 1, page_size: limit }
      if (status.value !== ALL_STATUSES) params.status_id = status.value
      const { data } = await api.getContactConversations(contactId, params)
      if (fetchId !== latestFetchId) return
      conversations.value = data.data.results
      statuses.value = withSelectedStatus(data.data.statuses)
      total.value = data.data.total
    } catch (error) {
      if (fetchId !== latestFetchId) return
      if (isReload) hasFailed.value = true
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
    } finally {
      if (fetchId === latestFetchId) isLoading.value = false
    }
  }

  const reload = () => fetchRows(PAGE_SIZE, { isReload: true })
  const loadMore = () =>
    fetchRows(Math.min(conversations.value.length + PAGE_SIZE, MAX_ROWS), { isReload: false })
  const remaining = computed(() =>
    conversations.value.length < MAX_ROWS ? total.value - conversations.value.length : 0
  )

  watch(status, () => {
    conversations.value = []
    reload()
  })

  return { conversations, statuses, status, allCount, remaining, isLoading, hasFailed, reload, loadMore }
}
