import { computed, ref, watch } from 'vue'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents'
import api from '@main/api'

const PAGE_SIZE = 10
const MAX_PAGE_SIZE = 500
export const ALL_STATUSES = 'all'

export function useContactConversations(contactId) {
  const emitter = useEmitter()
  const conversations = ref([])
  const status = ref(ALL_STATUSES)
  const total = ref(0)
  const allCount = ref(0)
  const isLoading = ref(false)
  const hasFailed = ref(false)
  const page = ref(0)
  let latestFetchId = 0
  let latestCountId = 0

  const reportError = (error) => {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  }

  // The tab count covers every status, even if the filter changes while it loads.
  const refreshCount = async () => {
    const countId = ++latestCountId
    try {
      const { data } = await api.getContactConversations(contactId, { page: 1, page_size: 1 })
      if (countId === latestCountId) allCount.value = data.data.total
    } catch (error) {
      if (countId === latestCountId) reportError(error)
    }
  }

  const fetchRows = async (nextPage) => {
    const fetchId = ++latestFetchId
    const params = { page: nextPage, page_size: PAGE_SIZE }
    if (status.value !== ALL_STATUSES) params.status_id = status.value
    isLoading.value = true
    hasFailed.value = false
    try {
      const { data } = await api.getContactConversations(contactId, params)
      if (fetchId !== latestFetchId) return
      const { results, total: count } = data.data
      const previous = nextPage === 1 ? [] : conversations.value
      const rows = new Map(previous.map(row => [row.uuid, row]))
      // An overlap means activity moved an unseen conversation into an earlier page.
      if (nextPage > 1 && (count !== total.value || results.some(row => rows.has(row.uuid)))) {
        rows.clear()
        const offset = (nextPage - 1) * PAGE_SIZE
        const size = Math.min(offset, MAX_PAGE_SIZE)
        for (let start = 0; start < offset && start < count; start += size) {
          const earlier = await api.getContactConversations(contactId, {
            ...params, page: start / size + 1, page_size: size
          })
          if (fetchId !== latestFetchId) return
          for (const row of earlier.data.data.results.slice(0, offset - start)) rows.set(row.uuid, row)
        }
      }
      for (const row of results) rows.set(row.uuid, row)
      conversations.value = [...rows.values()]
      page.value = nextPage
      total.value = count
      if (status.value === ALL_STATUSES) {
        latestCountId++
        allCount.value = count
      }
    } catch (error) {
      if (fetchId !== latestFetchId) return
      if (nextPage === 1) hasFailed.value = true
      reportError(error)
    } finally {
      if (fetchId === latestFetchId) isLoading.value = false
    }
  }

  const reload = () =>
    status.value === ALL_STATUSES ? fetchRows(1) : Promise.all([fetchRows(1), refreshCount()])
  const remaining = computed(() => Math.max(0, total.value - page.value * PAGE_SIZE))
  const loadMore = () => {
    if (isLoading.value || !remaining.value) return
    return fetchRows(page.value + 1)
  }

  watch(status, () => {
    conversations.value = []
    fetchRows(1)
  })

  return { conversations, status, allCount, remaining, isLoading, hasFailed, reload, loadMore }
}
