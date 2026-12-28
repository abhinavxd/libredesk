import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import { useBusinessHours } from './useBusinessHours.js'

vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal()),
  useI18n: () => i18n.global
}))

const i18n = createI18n({
  legacy: false,
  locale: 'es-ES',
  messages: {
    'es-ES': {
      'globals.messages.wellBeBack': 'Estaremos de vuelta {when}',
      'globals.messages.backOnDayAt': 'el {day} a las {time}'
    },
    'en-US': {
      'globals.messages.wellBeBack': "We'll be back {when}",
      'globals.messages.backOnDayAt': 'on {day} at {time}'
    }
  }
})

const fridayOnly = {
  is_always_open: false,
  hours: { Friday: { open: '09:00', close: '17:00' } },
  holidays: []
}

describe('back online message', () => {
  const monday = new Date(2026, 2, 2, 12, 0)
  const utcOffset = -monday.getTimezoneOffset()

  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(monday)
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  test('shows a Spanish day and a 24-hour time in Spanish', () => {
    i18n.global.locale.value = 'es-ES'
    const { getBusinessHoursStatus } = useBusinessHours()
    expect(getBusinessHoursStatus(fridayOnly, utcOffset).status).toBe('Estaremos de vuelta el viernes a las 9:00')
  })

  test('keeps the 12-hour time in English', () => {
    i18n.global.locale.value = 'en-US'
    const { getBusinessHoursStatus } = useBusinessHours()
    expect(getBusinessHoursStatus(fridayOnly, utcOffset).status).toMatch(/^We'll be back on Friday at 9:00\sAM$/)
  })

  test('follows a language change while the chat is open', () => {
    i18n.global.locale.value = 'en-US'
    const { getBusinessHoursStatus } = useBusinessHours()
    expect(getBusinessHoursStatus(fridayOnly, utcOffset).status).toContain('Friday')
    i18n.global.locale.value = 'es-ES'
    expect(getBusinessHoursStatus(fridayOnly, utcOffset).status).toContain('viernes a las 9:00')
  })
})
