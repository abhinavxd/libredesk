// @vitest-environment jsdom
import { beforeEach, expect, it, vi } from 'vitest'
import axios from 'axios'

const send = vi.fn(async (config) => ({ data: {}, status: 200, headers: {}, config }))
axios.defaults.adapter = send
const { default: api } = await import('@main/api')

beforeEach(() => send.mockClear())

it('sends every request that has a normal id', async () => {
  const requests = Object.values(api)
  await Promise.all(requests.map((request) => request('7', '7', '7')))
  expect(send).toHaveBeenCalledTimes(requests.length)
})

it('refuses an id that leads to another endpoint', async () => {
  for (const id of ['../../../uploads/7', '..\\..\\uploads\\7', '%2e%2e/7']) {
    await expect(api.getConversation(id)).rejects.toThrow('Invalid request URL')
  }
  expect(send).not.toHaveBeenCalled()
})
