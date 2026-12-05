import { getI18n } from '@main/i18n'

// The built-in statuses and priorities are stored by their English name, which
// the backend matches on. Only their display label is translated; custom names
// created by admins are shown as typed.
const STATUS_KEYS = {
  Open: 'conversation.statusName.open',
  Snoozed: 'conversation.statusName.snoozed',
  Resolved: 'conversation.statusName.resolved',
  Closed: 'conversation.statusName.closed'
}

const PRIORITY_KEYS = {
  Low: 'conversation.priorityName.low',
  Medium: 'conversation.priorityName.medium',
  High: 'conversation.priorityName.high',
  Urgent: 'conversation.priorityName.urgent'
}

function translate (keys, name, t) {
  const key = keys[name]
  if (!key) return name || ''
  const translator = t || getI18n()?.global?.t
  return translator ? translator(key) : name
}

export const statusLabel = (name, t) => translate(STATUS_KEYS, name, t)
export const priorityLabel = (name, t) => translate(PRIORITY_KEYS, name, t)

// actionValueLabel translates a macro action's value when it names a built-in
// status or priority.
export function actionValueLabel (type, value, t) {
  if (type === 'set_status') return statusLabel(value, t)
  if (type === 'set_priority') return priorityLabel(value, t)
  return value
}
