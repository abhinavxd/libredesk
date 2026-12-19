// @vitest-environment jsdom
import { afterEach, expect, test, vi } from 'vitest'
import { getCaptchaToken } from './captcha.js'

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
