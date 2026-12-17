const SCRIPT_URL = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'
const SCRIPT_TIMEOUT_MS = 10000

let scriptLoading = null
let cancelPending = null

function loadScript() {
  if (window.turnstile) return Promise.resolve()
  scriptLoading ||= new Promise((resolve, reject) => {
    const script = document.createElement('script')
    const fail = () => {
      scriptLoading = null
      script.remove()
      reject(new Error('turnstile script did not load'))
    }
    const timer = setTimeout(fail, SCRIPT_TIMEOUT_MS)
    script.src = SCRIPT_URL
    script.onload = () => {
      clearTimeout(timer)
      resolve()
    }
    script.onerror = fail
    document.head.appendChild(script)
  })
  return scriptLoading
}

// cancelTurnstile removes a check box that is still waiting for the visitor's click.
export function cancelTurnstile() {
  cancelPending?.()
}

// getTurnstileToken runs one Cloudflare Turnstile check and resolves with its single-use token. The box appears only when Cloudflare asks the visitor to click.
export async function getTurnstileToken(siteKey) {
  await loadScript()
  const box = document.createElement('div')
  box.className = 'fixed left-1/2 top-1/2 z-50 -translate-x-1/2 -translate-y-1/2'
  document.body.appendChild(box)
  return new Promise((resolve, reject) => {
    const finish = (settle, value) => {
      cancelPending = null
      window.turnstile.remove(id)
      box.remove()
      settle(value)
    }
    const id = window.turnstile.render(box, {
      sitekey: siteKey,
      appearance: 'interaction-only',
      callback: (token) => finish(resolve, token),
      'error-callback': () => finish(reject, new Error('turnstile check failed'))
    })
    cancelPending = () => finish(reject, new Error('turnstile check cancelled'))
  })
}
