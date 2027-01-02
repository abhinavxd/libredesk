import { beforeEach, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import api from '@main/api'
import { useContactConversations } from './useContactConversations'

vi.mock('@main/api', () => ({ default: { getContactConversations: vi.fn() } }))
vi.mock('@main/composables/useEmitter', () => ({ useEmitter: () => ({ emit: vi.fn() }) }))
vi.mock('@shared-ui/utils/http.js', () => ({ handleHTTPError: error => error }))

let history
beforeEach(() => {
  history = Array.from({ length: 501 }, (_, i) => ({ uuid: String(i), status_id: i % 2 + 1 }))
  api.getContactConversations.mockReset().mockImplementation(async (_, { page, page_size, status_id }) => {
    const rows = status_id ? history.filter(row => row.status_id === status_id) : history
    const results = rows.slice((page - 1) * page_size, page * page_size)
    return { data: { data: { results, total: rows.length } } }
  })
})

it('keeps the last conversation reachable past 500 rows', async () => {
  const list = useContactConversations(7)
  await list.reload()
  for (let page = 2; page <= 50; page++) await list.loadMore()
  expect(list.remaining.value).toBe(1)
  await list.loadMore()
  expect(list.conversations.value).toEqual(history)
  expect(list.remaining.value).toBe(0)
})

it('includes a conversation that moves to the first page while loading more', async () => {
  const list = useContactConversations(7)
  await list.reload()
  history.unshift(history.pop())
  await list.loadMore()
  expect(list.conversations.value).toEqual(history.slice(0, 20))
})

it('replaces reassigned conversations even when the total stays the same', async () => {
  history = history.slice(0, 11)
  const list = useContactConversations(7)
  await list.reload()
  history[0] = { uuid: 'replacement', status_id: 1 }
  await list.loadMore()
  expect(list.conversations.value).toEqual(history)
  expect(list.remaining.value).toBe(0)
})

it('keeps the remaining matches when the last page empties', async () => {
  history = history.slice(0, 11)
  const list = useContactConversations(7)
  await list.reload()
  history.shift()
  await list.loadMore()
  expect(list.conversations.value).toEqual(history)
  expect(list.remaining.value).toBe(0)
  expect(list.allCount.value).toBe(10)
})

it('replaces a row when two conversations swap statuses between pages', async () => {
  const list = useContactConversations(7)
  list.status.value = 1
  await nextTick()
  await list.reload()
  history[0].status_id = 2
  history[1].status_id = 1
  await list.loadMore()
  expect(list.conversations.value).toEqual(history.filter(row => row.status_id === 1).slice(0, 20))
})

it('updates the tab count after creation while keeping the status filter', async () => {
  const list = useContactConversations(7)
  await list.reload()
  list.status.value = 1
  await nextTick()
  history.unshift({ uuid: 'new', status_id: 1 })
  await list.reload()
  expect(list.allCount.value).toBe(502)
  expect(list.conversations.value).toEqual(history.filter(row => row.status_id === 1).slice(0, 10))
})
