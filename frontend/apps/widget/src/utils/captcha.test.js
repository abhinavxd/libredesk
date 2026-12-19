// @vitest-environment jsdom
import { expect, test, vi } from 'vitest'
import api, { registerStores } from '@widget/api/index.js'
import { cancelCaptcha, getCaptchaToken } from './captcha.js'

const http = vi.hoisted(() => ({
  post: vi.fn(),
  interceptors: { request: { use: vi.fn() }, response: { use: vi.fn() } }
}))

vi.mock('axios', () => ({ default: { create: () => http } }))

test('a dismissed reCAPTCHA times out and a retry accepts only its own token', async () => {
  vi.useFakeTimers()
  window.grecaptcha = { render: vi.fn().mockReturnValue(1), execute: vi.fn(), reset: vi.fn() }
  try {
    const first = getCaptchaToken('recaptcha', 'site')
    window.libredeskCaptchaLoaded()
    await Promise.resolve()
    const [box, challenge] = window.grecaptcha.render.mock.calls[0]
    vi.runOnlyPendingTimers()
    await expect(first).rejects.toThrow('captcha check failed')
    expect(box.isConnected).toBe(false)
    expect(window.grecaptcha.reset).toHaveBeenCalledWith(1)

    const retry = getCaptchaToken('recaptcha', 'site')
    await Promise.resolve()
    challenge.callback('late')
    window.grecaptcha.render.mock.calls[1][1].callback('fresh')
    await expect(retry).resolves.toBe('fresh')
    expect(vi.getTimerCount()).toBe(0)
  } finally {
    vi.useRealTimers()
  }
})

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
