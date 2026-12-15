import { describe, it, expect, beforeEach, vi } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useTranslationStore } from './translation'
import { useUserStore } from './user'
import api from '../api'

vi.mock('../composables/useEmitter', () => ({
  useEmitter: () => ({ emit: vi.fn(), on: vi.fn(), off: vi.fn() })
}))

vi.mock('../api', () => ({
  default: {
    translateConversationMessages: vi.fn()
  }
}))

describe('useTranslationStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('respects user preference and per-conversation override', () => {
    const userStore = useUserStore()
    userStore.setCurrentUser({
      id: 1,
      meta: { preferred_language: 'en', auto_translate: true }
    })
    const store = useTranslationStore()

    expect(store.getPreferredLanguage()).toBe('en')
    expect(store.isConversationAutoTranslateEnabled({ meta: {} })).toBe(true)
    expect(store.isConversationAutoTranslateEnabled({ meta: { auto_translate: false } })).toBe(false)
  })

  it('caches translated messages and toggles original view', async () => {
    api.translateConversationMessages.mockResolvedValue({
      data: {
        data: {
          results: [
            {
              message_uuid: 'msg-1',
              translated_text: 'Hello world',
              detected_language: 'es',
              detected_language_name: 'Spanish',
              target_language: 'en',
              translated: true
            }
          ]
        }
      }
    })

    const store = useTranslationStore()
    await store.translateMessages('conv-1', [{ message_uuid: 'msg-1', text: 'Hola mundo' }], 'en')

    expect(store.getTranslation('msg-1', 'en')?.translated_text).toBe('Hello world')
    expect(store.isShowingOriginal('msg-1')).toBe(false)
    store.toggleOriginal('msg-1')
    expect(store.isShowingOriginal('msg-1')).toBe(true)

    // Second call should hit in-memory cache and not call API again.
    await store.translateMessages('conv-1', [{ message_uuid: 'msg-1', text: 'Hola mundo' }], 'en')
    expect(api.translateConversationMessages).toHaveBeenCalledTimes(1)
  })
})
