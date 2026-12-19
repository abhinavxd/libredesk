// @vitest-environment jsdom
import { expect, test, vi } from 'vitest'
import api, { registerStores } from '@widget/api/index.js'
import { cancelCaptcha } from './captcha.js'

const http = vi.hoisted(() => ({
  post: vi.fn(),
  interceptors: { request: { use: vi.fn() }, response: { use: vi.fn() } }
}))

vi.mock('axios', () => ({ default: { create: () => http } }))

test('leaving chat during script loading cancels only the abandoned request', async () => {
  registerStores({
    widgetStore: { config: { captcha_provider: 'turnstile', captcha_site_key: 'site' } },
    userStore: { isVisitor: true }
  })
  window.turnstile = { render: vi.fn(), remove: vi.fn() }

  const first = api.initChatConversation({ message: 'first' })
  cancelCaptcha()
  await expect(first).rejects.toMatchObject({ name: 'AbortError' })

  const second = api.initChatConversation({ message: 'second' })
  window.libredeskCaptchaLoaded()
  await Promise.resolve()
  expect(window.turnstile.render).toHaveBeenCalledTimes(1)
  expect(http.post).not.toHaveBeenCalled()

  const [box, options] = window.turnstile.render.mock.calls[0]
  options.callback('token')
  await second
  expect(box.isConnected).toBe(false)
  expect(http.post).toHaveBeenCalledExactlyOnceWith('/api/v1/widget/chat/conversations/init', {
    message: 'second',
    captcha_token: 'token'
  })
})
