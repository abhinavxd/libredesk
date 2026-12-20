const SCRIPT_TIMEOUT_MS = 10000
const RECAPTCHA_CHALLENGE_TIMEOUT_MS = 120000
const ONLOAD_CALLBACK = 'libredeskCaptchaLoaded'

// Each provider's render draws one check into the box, reports a token or an error, and returns a cleanup function.
const providers = {
  // The box appears only when Cloudflare asks the visitor to click.
  turnstile: {
    scriptUrl: `https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit&onload=${ONLOAD_CALLBACK}`,
    render: (box, siteKey, onToken, onError) => {
      const id = window.turnstile.render(box, {
        sitekey: siteKey,
        appearance: 'interaction-only',
        callback: onToken,
        'error-callback': onError
      })
      return () => window.turnstile.remove(id)
    }
  },
  hcaptcha: {
    scriptUrl: `https://js.hcaptcha.com/1/api.js?render=explicit&onload=${ONLOAD_CALLBACK}`,
    render: (box, siteKey, onToken, onError) => {
      const id = window.hcaptcha.render(box, {
        sitekey: siteKey,
        size: 'invisible',
        callback: onToken,
        'error-callback': onError,
        'chalexpired-callback': onError,
        'close-callback': onError
      })
      window.hcaptcha.execute(id)
      return () => window.hcaptcha.reset(id)
    }
  },
  // recaptcha.net serves reCAPTCHA where google.com is blocked.
  recaptcha: {
    scriptUrl: `https://www.recaptcha.net/recaptcha/api.js?render=explicit&onload=${ONLOAD_CALLBACK}`,
    render: (box, siteKey, onToken, onError) => {
      const id = window.grecaptcha.render(box, {
        sitekey: siteKey,
        size: 'invisible',
        // The default corner badge would sit inside the centered box, so it shows inline there.
        badge: 'inline',
        callback: onToken,
        'expired-callback': onError,
        'error-callback': onError
      })
      window.grecaptcha.execute(id)
      // Closing an invisible reCAPTCHA challenge can leave both success and error callbacks silent.
      const timer = setTimeout(onError, RECAPTCHA_CHALLENGE_TIMEOUT_MS)
      return () => {
        clearTimeout(timer)
        window.grecaptcha.reset(id)
      }
    }
  }
}

const scriptLoading = {}
let cancelPending = null

// loadScript resolves once the provider's script calls the onload callback, which is when its render API is ready.
function loadScript(provider) {
  scriptLoading[provider] ||= new Promise((resolve, reject) => {
    const script = document.createElement('script')
    const fail = () => {
      delete scriptLoading[provider]
      script.remove()
      reject(new Error('captcha script did not load'))
    }
    const timer = setTimeout(fail, SCRIPT_TIMEOUT_MS)
    window[ONLOAD_CALLBACK] = () => {
      clearTimeout(timer)
      resolve()
    }
    script.src = providers[provider].scriptUrl
    script.async = true
    script.onerror = fail
    document.head.appendChild(script)
  })
  return scriptLoading[provider]
}

export const isCaptchaProvider = (provider) => Object.hasOwn(providers, provider ?? '')

export function cancelCaptcha() {
  cancelPending?.()
}

// getCaptchaToken runs one captcha check with the given provider and resolves with its single-use token.
export function getCaptchaToken(provider, siteKey) {
  cancelCaptcha()
  return new Promise((resolve, reject) => {
    const box = document.createElement('div')
    let cleanup
    const finish = (settle, value) => {
      if (cancelPending !== cancel) return
      cancelPending = null
      cleanup?.()
      box.remove()
      settle(value)
    }
    const cancel = () => finish(reject, new DOMException('captcha check cancelled', 'AbortError'))
    cancelPending = cancel

    loadScript(provider)
      .then(() => {
        if (cancelPending !== cancel) return
        // A full-width row keeps the 300px Turnstile box whole in a 400px widget.
        box.className = 'fixed inset-x-0 top-1/2 z-50 flex -translate-y-1/2 justify-center'
        document.body.appendChild(box)
        cleanup = providers[provider].render(
          box,
          siteKey,
          (token) => finish(resolve, token),
          () => finish(reject, new Error('captcha check failed'))
        )
      })
      .catch((error) => finish(reject, error))
  })
}
