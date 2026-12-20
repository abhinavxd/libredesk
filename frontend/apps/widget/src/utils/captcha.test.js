// @vitest-environment jsdom
import { afterEach, expect, test, vi } from 'vitest'
import api, { registerStores } from '@widget/api/index.js'
import { cancelCaptcha, getCaptchaToken } from './captcha.js'

const http = vi.hoisted(() => ({
  post: vi.fn(),
  interceptors: { request: { use: vi.fn() }, response: { use: vi.fn() } }
}))

vi.mock('axios', () => ({ default: { create: () => http } }))

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  delete window.libredeskCaptchaLoaded
})

test('a dismissed reCAPTCHA times out and late callbacks leave the retry alone', async () => {
  vi.useFakeTimers()
  const render = vi.fn().mockReturnValueOnce(1).mockReturnValueOnce(2)
  const reset = vi.fn()
  vi.stubGlobal('grecaptcha', { render, execute: vi.fn(), reset })
  vi.spyOn(document.head, 'appendChild').mockImplementation(() => window.libredeskCaptchaLoaded())

  const first = getCaptchaToken('recaptcha', 'site-key')
  const failure = expect(first).rejects.toThrow('captcha check failed')
  await vi.advanceTimersByTimeAsync(120000)
  await failure
  expect(reset).toHaveBeenCalledWith(1)
  expect(document.body.childElementCount).toBe(0)

  const retry = getCaptchaToken('recaptcha', 'site-key')
  await vi.advanceTimersByTimeAsync(0)
  render.mock.calls[0][1].callback('late')
  render.mock.calls[1][1].callback('new')
  await expect(retry).resolves.toBe('new')
  expect(reset).toHaveBeenCalledTimes(2)
  expect(vi.getTimerCount()).toBe(0)
})

test('leaving chat during script loading cancels only the abandoned request', async () => {
  registerStores({
    widgetStore: { config: { captcha_provider: 'turnstile', captcha_site_key: 'site' } },
    userStore: { isVisitor: true }
  })
  vi.stubGlobal('turnstile', { render: vi.fn(), remove: vi.fn() })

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
