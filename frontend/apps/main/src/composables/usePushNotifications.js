import { ref } from 'vue'
import api from '@main/api'

const defaultBrowser = typeof window === 'undefined' ? {} : window

export const urlBase64ToUint8Array = (value) => {
  const padding = '='.repeat((4 - value.length % 4) % 4)
  const raw = atob((value + padding).replace(/-/g, '+').replace(/_/g, '/'))
  return Uint8Array.from(raw, character => character.charCodeAt(0))
}

// A subscription made with older server keys is refused by the push service, so it has to be
// replaced. Browsers that do not expose the key are trusted.
export const subscriptionMatchesKey = (subscription, vapidPublicKey) => {
  const key = subscription?.options?.applicationServerKey
  if (!key || !vapidPublicKey) return true
  const current = new Uint8Array(key)
  const expected = urlBase64ToUint8Array(vapidPublicKey)
  return current.length === expected.length && current.every((byte, i) => byte === expected[i])
}

export const createPushNotifications = (apiClient = api, browser = defaultBrowser) => {
  // Service workers and push only exist on https:// pages (and localhost).
  const secure = ref(browser.isSecureContext !== false)
  const supported = ref(Boolean(browser.Notification && browser.navigator?.serviceWorker && browser.PushManager))
  const permission = ref(browser.Notification?.permission || 'unsupported')
  const enabled = ref(false)
  let registration = null

  const registerWorker = async () => {
    registration ??= await browser.navigator.serviceWorker.register('/sw.js')
    return registration
  }

  const existingWorker = async () => {
    registration ??= await browser.navigator.serviceWorker.getRegistration('/sw.js')
    return registration
  }

  const save = async (subscription) => {
    const value = subscription.toJSON()
    await apiClient.createPushSubscription({
      endpoint: value.endpoint,
      p256dh: value.keys.p256dh,
      auth: value.keys.auth
    })
  }

  const subscribe = (worker, vapidPublicKey) => worker.pushManager.subscribe({
    userVisibleOnly: true,
    applicationServerKey: urlBase64ToUint8Array(vapidPublicKey)
  })

  const refresh = async (vapidPublicKey, savedEndpoints = []) => {
    if (!supported.value || !vapidPublicKey) return
    const worker = await registerWorker()
    let subscription = await worker.pushManager.getSubscription()
    enabled.value = Boolean(subscription) && savedEndpoints.includes(subscription.endpoint)
    if (!enabled.value) return
    if (!subscriptionMatchesKey(subscription, vapidPublicKey)) {
      // The server keys changed since this device subscribed: subscribe again with the new ones.
      const stale = subscription.endpoint
      await subscription.unsubscribe()
      enabled.value = false
      if (browser.Notification.permission !== 'granted') return
      subscription = await subscribe(worker, vapidPublicKey)
      await apiClient.deletePushSubscription(stale).catch(() => {})
      enabled.value = true
    }
    await save(subscription)
  }

  const enable = async (vapidPublicKey) => {
    if (!supported.value || !vapidPublicKey) return false
    permission.value = await browser.Notification.requestPermission()
    if (permission.value !== 'granted') return false
    await registerWorker()
    const worker = await browser.navigator.serviceWorker.ready
    let subscription = await worker.pushManager.getSubscription()
    if (subscription && !subscriptionMatchesKey(subscription, vapidPublicKey)) {
      await subscription.unsubscribe()
      subscription = null
    }
    subscription ||= await subscribe(worker, vapidPublicKey)
    await save(subscription)
    enabled.value = true
    return true
  }

  const disable = async () => {
    if (!supported.value) return
    const worker = await existingWorker()
    const subscription = await worker?.pushManager.getSubscription()
    if (!subscription) {
      enabled.value = false
      return
    }
    try {
      await apiClient.deletePushSubscription(subscription.endpoint)
    } finally {
      await subscription.unsubscribe()
      enabled.value = false
    }
  }

  const currentEndpoint = async () => {
    if (!supported.value) return ''
    const worker = await existingWorker()
    const subscription = await worker?.pushManager.getSubscription()
    return subscription?.endpoint || ''
  }

  // Sends a test notification to every device of the agent and returns what each push service said.
  const sendTest = async () => {
    const endpoint = await currentEndpoint()
    const { data } = await apiClient.testPushNotification(endpoint)
    return data.data
  }

  return { secure, supported, permission, enabled, refresh, enable, disable, currentEndpoint, sendTest }
}

const pushNotifications = createPushNotifications()

export const usePushNotifications = () => pushNotifications
