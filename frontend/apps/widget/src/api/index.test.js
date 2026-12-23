// @vitest-environment jsdom
import { expect, test, vi } from 'vitest'
import axios from 'axios'
import { createPinia, setActivePinia } from 'pinia'

const send = vi.fn(async (config) => ({ data: {}, status: 200, headers: {}, config }))
axios.defaults.adapter = send
const { default: api, endSession, saveSession } = await import('@widget/api/index.js')
const { useUserStore } = await import('@widget/store/user.js')

const visitorHeader = async () => {
  await api.getAuthMe()
  return send.mock.lastCall[0].headers['X-Libredesk-Visitor-Token']
}

test('signing in brings the visitor chats along, and signing out forgets them', async () => {
  setActivePinia(createPinia())
  const user = useUserStore()
  saveSession('visitor', null /* user */, user, true /* isNewVisitor */)
  expect(await visitorHeader()).toBeUndefined()

  saveSession('customer', null /* user */, user)
  expect(await visitorHeader()).toBe('visitor')

  endSession(user)
  saveSession('next-customer', null /* user */, user)
  expect(await visitorHeader()).toBeUndefined()
})
