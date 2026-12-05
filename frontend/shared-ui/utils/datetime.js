import { format, setDefaultOptions, differenceInMinutes, differenceInHours, differenceInDays, differenceInMonths, differenceInYears } from 'date-fns'
import { da, de, enUS, es, faIR, fr, it, ja, nl, pt, ptBR, sv, zhCN } from 'date-fns/locale'

// date-fns locales for the UI languages. Languages without one fall back to English.
const DATE_LOCALES = {
  'da-DK': da,
  'de-DE': de,
  'en-US': enUS,
  'es-ES': es,
  'fa-IR': faIR,
  'fr-FR': fr,
  'it-IT': it,
  'ja-JP': ja,
  'nl-NL': nl,
  'pt-BR': ptBR,
  'pt-PT': pt,
  'sv-SE': sv,
  'zh-CN': zhCN
}

// Compact units for relative times, keyed by base language.
const RELATIVE_UNITS = {
  en: { now: 'now', m: 'm', h: 'h', d: 'd', mo: 'mo', y: 'y' },
  es: { now: 'ahora', m: 'min', h: 'h', d: 'd', mo: 'mes', y: 'a' }
}

let relativeUnits = RELATIVE_UNITS.en

export function dateLocaleFor (lang) {
  if (!lang) return enUS
  if (DATE_LOCALES[lang]) return DATE_LOCALES[lang]
  const base = lang.split('-')[0].toLowerCase()
  const match = Object.keys(DATE_LOCALES).find((code) => code.split('-')[0] === base)
  return match ? DATE_LOCALES[match] : enUS
}

// setDateLocale makes every date-fns format() call, and the relative times
// below, use the given UI language.
export function setDateLocale (lang) {
  setDefaultOptions({ locale: dateLocaleFor(lang) })
  const base = (lang || 'en').split('-')[0].toLowerCase()
  relativeUnits = RELATIVE_UNITS[base] || RELATIVE_UNITS.en
}

export function getRelativeTime (timestamp, now = new Date()) {
  try {
    const mins = differenceInMinutes(now, timestamp)
    const hours = differenceInHours(now, timestamp)
    const days = differenceInDays(now, timestamp)
    const months = differenceInMonths(now, timestamp)
    const years = differenceInYears(now, timestamp)
    const u = relativeUnits

    if (mins === 0) return u.now
    if (mins < 60) return `${mins}${u.m}`
    if (hours < 24) return `${hours}${u.h}`
    if (days < 31) return `${days}${u.d}`
    if (months < 12) return `${months}${u.mo}`
    return `${years}${u.y}`
  } catch (error) {
    console.error('Error parsing time', error, 'timestamp', timestamp)
    return ''
  }
}

export const formatDuration = (seconds, showSeconds = true) => {
  const totalSeconds = Math.floor(seconds)
  if (totalSeconds < 60) return `${totalSeconds}s`
  if (totalSeconds < 3600) return `${Math.floor(totalSeconds / 60)}m ${totalSeconds % 60}s`
  const hours = Math.floor(totalSeconds / 3600)
  const mins = Math.floor((totalSeconds % 3600) / 60)
  const secs = totalSeconds % 60
  return `${hours}h ${mins}m ${showSeconds ? `${secs}s` : ''}`
}

export const formatMessageTimestamp = (time) => {
  return format(time, 'd MMM, p')
}

export const formatFullTimestamp = (time) => {
  return format(time, 'd MMM yyyy, p')
}
