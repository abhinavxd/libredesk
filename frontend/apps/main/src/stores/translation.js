import { ref } from 'vue'
import { defineStore } from 'pinia'
import api from '../api'
import { useUserStore } from './user'

export const SUPPORTED_LANGUAGES = [
  { code: '', label: 'Off / Same as workspace' },
  { code: 'en', label: 'English' },
  { code: 'es', label: 'Spanish' },
  { code: 'fr', label: 'French' },
  { code: 'de', label: 'German' },
  { code: 'pt', label: 'Portuguese' },
  { code: 'it', label: 'Italian' },
  { code: 'nl', label: 'Dutch' },
  { code: 'hi', label: 'Hindi' },
  { code: 'ja', label: 'Japanese' },
  { code: 'ko', label: 'Korean' },
  { code: 'zh', label: 'Chinese' },
  { code: 'ar', label: 'Arabic' },
  { code: 'ru', label: 'Russian' },
  { code: 'tr', label: 'Turkish' },
  { code: 'pl', label: 'Polish' },
  { code: 'vi', label: 'Vietnamese' },
  { code: 'id', label: 'Indonesian' }
]

export const useTranslationStore = defineStore('translation', () => {
  // Keyed by `${messageUUID}:${targetLang}` -> TranslateResult
  const cache = ref({})
  // Keyed by messageUUID -> boolean (true = showing original instead of translated)
  const showOriginalMap = ref({})
  const inFlight = new Set()

  const userStore = useUserStore()

  const getPreferredLanguage = () => {
    return userStore.user?.meta?.preferred_language || ''
  }

  const isConversationAutoTranslateEnabled = (conversation) => {
    if (!getPreferredLanguage()) return false
    const convOverride = conversation?.meta?.auto_translate
    if (typeof convOverride === 'boolean') {
      return convOverride
    }
    return Boolean(userStore.user?.meta?.auto_translate)
  }

  const getTranslation = (messageUUID, targetLang) => {
    if (!messageUUID || !targetLang) return null
    return cache.value[`${messageUUID}:${targetLang}`] || null
  }

  const isShowingOriginal = (messageUUID) => {
    return Boolean(showOriginalMap.value[messageUUID])
  }

  const toggleOriginal = (messageUUID) => {
    showOriginalMap.value[messageUUID] = !showOriginalMap.value[messageUUID]
  }

  const translateMessages = async (conversationUUID, items, targetLang) => {
    if (!conversationUUID || !targetLang || !Array.isArray(items) || items.length === 0) {
      return
    }
    const pending = items.filter((item) => {
      if (!item?.message_uuid || !item?.text?.trim()) return false
      const key = `${item.message_uuid}:${targetLang}`
      return !cache.value[key] && !inFlight.has(key)
    })
    if (pending.length === 0) return

    pending.forEach((item) => inFlight.add(`${item.message_uuid}:${targetLang}`))
    try {
      const resp = await api.translateConversationMessages(conversationUUID, {
        target_lang: targetLang,
        items: pending
      })
      const results = resp?.data?.data?.results || []
      for (const res of results) {
        if (res?.message_uuid) {
          cache.value[`${res.message_uuid}:${targetLang}`] = res
        }
      }
    } catch {
      // Graceful fallback: keep original message visible if translation fails.
    } finally {
      pending.forEach((item) => inFlight.delete(`${item.message_uuid}:${targetLang}`))
    }
  }

  return {
    cache,
    showOriginalMap,
    getPreferredLanguage,
    isConversationAutoTranslateEnabled,
    getTranslation,
    isShowingOriginal,
    toggleOriginal,
    translateMessages
  }
})
