import { expect, test, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import api from '@widget/api/index.js'
import { useUserStore } from './user.js'

vi.mock('@widget/api/index.js', () => ({ default: { getAuthMe: vi.fn() } }))

test('a delayed visitor response cannot undo an upgrade in the same session', async () => {
  setActivePinia(createPinia())
  const user = useUserStore()
  user.setSessionToken('session')
  user.setUserMeta({ user_id: 7, is_visitor: true })
  const opening = Promise.withResolvers()
  api.getAuthMe.mockReturnValueOnce(opening.promise)
  const pending = user.refreshUserMeta()
  api.getAuthMe.mockResolvedValueOnce({ data: { data: { user_id: 7, is_visitor: false } } })
  await user.refreshUserMeta()
  opening.resolve({ data: { data: { user_id: 7, is_visitor: true } } })
  await pending
  expect(user.isVisitor).toBe(false)

  user.setSessionToken('another')
  api.getAuthMe.mockResolvedValueOnce({ data: { data: { user_id: 8, is_visitor: true } } })
  await user.refreshUserMeta()
  expect(user.isVisitor).toBe(true)
})
