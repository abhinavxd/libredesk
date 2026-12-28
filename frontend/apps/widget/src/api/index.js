import axios from 'axios'
import { getCaptchaToken, isCaptchaProvider } from '@widget/utils/captcha.js'

let _sessionToken = ''
let _visitorToken = ''

function postToParent(data) {
  if (!window.parent || window.parent === window) return
  const target = new URLSearchParams(window.location.search).get('parent_origin')
  if (!target || target === 'null') return
  window.parent.postMessage(data, target)
}

function getInboxIDFromQuery() {
  const params = new URLSearchParams(window.location.search)
  return params.get('inbox_id') || null
}

export function setApiSessionToken(token) {
  _sessionToken = token || ''
}

export function setVisitorToken(token) {
  _visitorToken = token
  postToParent({ type: 'STORE_VISITOR_TOKEN', token })
}

export function clearVisitorToken(token) {
  if (!token || token !== _visitorToken) return
  _visitorToken = ''
  postToParent({ type: 'CLEAR_VISITOR_TOKEN', token })
}

export function getVisitorToken() {
  return _visitorToken || null
}

export function initVisitorToken(token) {
  _visitorToken = token || ''
}

// Stores registered by App.vue for use in the response interceptor.
let _stores = null
export function registerStores(stores) {
  _stores = stores
}

// Clears all session state, cookies, and closes widget on 401/session expiry.
function handleSessionExpired() {
  if (!_stores) return
  const { userStore, chatStore, widgetStore } = _stores
  const token = _sessionToken
  endSession(userStore)
  postToParent({ type: 'CLEAR_SESSION_TOKEN', token })
  chatStore.setCurrentConversation(null)
  chatStore.conversations = null
  widgetStore.closeWidget()
}

// Forgets both tokens. A visitor token left behind would merge this visitor's chats into the next person who signs in.
export function endSession(userStore) {
  userStore.clearSessionToken()
  clearVisitorToken(_visitorToken)
}

// Saves session token and user metadata from a server response.
// When isNewVisitor is true, also stores the token as the visitor token (for merge flow).
export function saveSession(sessionToken, user, userStore, isNewVisitor = false) {
  userStore.setSessionToken(sessionToken)
  setApiSessionToken(sessionToken)
  if (user) userStore.setUserMeta(user)
  if (isNewVisitor) setVisitorToken(sessionToken)
  postToParent({ type: 'STORE_SESSION', token: sessionToken })
}

// Returns visitor token if current user is a verified contact (for merge).
function getVisitorTokenForMerge() {
  const vt = getVisitorToken()
  if (!vt || !_sessionToken || vt === _sessionToken) {
    return null
  }
  return vt
}

const http = axios.create({
  timeout: 10000,
  responseType: 'json'
})

// Set content type and authentication headers
http.interceptors.request.use((request) => {
  if ((request.method === 'post' || request.method === 'put') && !request.headers['Content-Type']) {
    request.headers['Content-Type'] = 'application/json'
  }

  if (request.url && request.url.includes('/api/v1/widget/')) {
    const inboxId = getInboxIDFromQuery()

    if (_sessionToken) {
      request.headers['Authorization'] = `Bearer ${_sessionToken}`
    }

    if (inboxId) {
      request.headers['X-Libredesk-Inbox-ID'] = inboxId.toString()
    }

    const visitorTokenForMerge = getVisitorTokenForMerge()
    if (visitorTokenForMerge) {
      request.headers['X-Libredesk-Visitor-Token'] = visitorTokenForMerge
    }
  }

  return request
})

http.interceptors.response.use(
  (response) => {
    if (response.headers['x-libredesk-clear-visitor']) {
      clearVisitorToken(response.config.headers['X-Libredesk-Visitor-Token'])
    }
    return response
  },
  (error) => {
    if (error.response?.status === 401) {
      // Ignore a stale 401 when a newer session is already active.
      const reqAuth = error.config?.headers?.Authorization
      if (reqAuth && reqAuth === `Bearer ${_sessionToken}`) {
        handleSessionExpired()
      }
    }
    return Promise.reject(error)
  }
)

const getWidgetSettings = (inboxID) =>
  http.get('/api/v1/widget/chat/settings', {
    params: { inbox_id: inboxID }
  })
const getLanguage = (lang) => http.get(`/api/v1/lang/${lang}`)
const getAvailableLanguages = () => http.get('/api/v1/lang')
const exchangeJWTForSession = (jwt) => http.post('/api/v1/widget/chat/auth/exchange', { jwt })
const getAuthMe = () => http.get('/api/v1/widget/chat/auth/me')
const initChatConversation = async (data) => {
  const config = _stores?.widgetStore.config
  if (isCaptchaProvider(config?.captcha_provider) && _stores.userStore.isVisitor) {
    // A failed check sends an empty token, and the server replies with the translated error.
    const token = await getCaptchaToken(config.captcha_provider, config.captcha_site_key).catch(
      (error) => {
        if (error.name === 'AbortError') throw error
        return ''
      }
    )
    data = { ...data, captcha_token: token }
  }
  return http.post('/api/v1/widget/chat/conversations/init', data)
}
const getChatConversations = () => http.get('/api/v1/widget/chat/conversations')
const getChatConversation = (uuid) => http.get(`/api/v1/widget/chat/conversations/${uuid}`)
const downloadTranscript = (uuid) =>
  http.get(`/api/v1/widget/chat/conversations/${uuid}/transcript`, { responseType: 'blob' })
const getHelp = (locale, fallbackLocale) =>
  http.get('/api/v1/widget/chat/help', {
    params: { locale, fallback_locale: fallbackLocale !== locale ? fallbackLocale : undefined }
  })
const searchHelp = (q, locale) =>
  http.get('/api/v1/widget/chat/help/search', { params: { q, locale } })
const getHelpArticle = (slug, locale) =>
  http.get(`/api/v1/widget/chat/help/articles/${encodeURIComponent(slug)}`, { params: { locale } })
const sendChatMessage = (uuid, data) =>
  http.post(`/api/v1/widget/chat/conversations/${uuid}/message`, data)
const submitHandoffForm = (uuid, formData) =>
  http.post(`/api/v1/widget/chat/conversations/${uuid}/handoff-form`, { form_data: formData })
const closeChatConversation = (uuid) => http.post(`/api/v1/widget/chat/conversations/${uuid}/close`)
const uploadMedia = (conversationUUID, files) => {
  const formData = new FormData()
  formData.append('conversation_uuid', conversationUUID)
  for (let i = 0; i < files.length; i++) {
    formData.append('files', files[i])
  }
  return http.post('/api/v1/widget/media/upload', formData, {
    headers: { 'Content-Type': 'multipart/form-data' },
    timeout: 120000
  })
}
const updateConversationLastSeen = (uuid) =>
  http.post(`/api/v1/widget/chat/conversations/${uuid}/update-last-seen`)
const submitCSATResponse = (csatUuid, rating, feedback) =>
  http.post(`/api/v1/csat/${csatUuid}/response`, {
    rating,
    feedback
  })

const nextCampaign = (data) => http.post('/api/v1/widget/chat/campaigns/next', data)
const campaignEvent = (data) => http.post('/api/v1/widget/chat/campaigns/event', data)

export default {
  nextCampaign,
  campaignEvent,
  getWidgetSettings,
  getLanguage,
  getAvailableLanguages,
  exchangeJWTForSession,
  getAuthMe,
  initChatConversation,
  getChatConversations,
  getChatConversation,
  downloadTranscript,
  getHelp,
  searchHelp,
  getHelpArticle,
  sendChatMessage,
  submitHandoffForm,
  closeChatConversation,
  uploadMedia,
  updateConversationLastSeen,
  submitCSATResponse
}
