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

  // Assignments and statuses can change which rows are visible without changing the total.
  const readFromStart = async (limit, fetchId) => {
    const params = {}
    if (status.value !== ALL_STATUSES) params.status_id = status.value
    const size = Math.min(limit, MAX_PAGE_SIZE)
    const rows = new Map()
    let count = limit
    for (let start = 0; start < Math.min(limit, count); start += size) {
      const { data } = await api.getContactConversations(contactId, {
        ...params, page: start / size + 1, page_size: size
      })
      if (fetchId !== latestFetchId) return
      const { results, total } = data.data
      // An empty page beyond the end has no row to carry the total.
      if (!results.length) {
        count = rows.size
        break
      }
      count = total
      for (const row of results.slice(0, limit - start)) rows.set(row.uuid, row)
    }
    return { rows, count }
  }

  const fetchRows = async (limit) => {
    const fetchId = ++latestFetchId
    isLoading.value = true
    hasFailed.value = false
    try {
      const loaded = await readFromStart(limit, fetchId)
      if (fetchId !== latestFetchId) return
      conversations.value = [...loaded.rows.values()]
      total.value = loaded.count
      if (status.value === ALL_STATUSES) {
        latestCountId++
        allCount.value = loaded.count
      }
    } catch (error) {
      if (fetchId !== latestFetchId) return
      if (limit === PAGE_SIZE) hasFailed.value = true
      reportError(error)
    } finally {
      if (fetchId === latestFetchId) isLoading.value = false
    }
  }

  const reload = () =>
    status.value === ALL_STATUSES ? fetchRows(PAGE_SIZE) : Promise.all([fetchRows(PAGE_SIZE), refreshCount()])
  const remaining = computed(() => Math.max(0, total.value - conversations.value.length))
  const loadMore = () => {
    if (isLoading.value || !remaining.value) return
    return fetchRows(conversations.value.length + PAGE_SIZE)
  }

  watch(status, () => {
    conversations.value = []
    fetchRows(PAGE_SIZE)
  })

  return { conversations, status, allCount, remaining, isLoading, hasFailed, reload, loadMore }
}
