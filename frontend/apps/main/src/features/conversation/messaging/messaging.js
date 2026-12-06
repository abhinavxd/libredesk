// Helpers for scheduled replies, reactions and WhatsApp buttons/lists. Limits mirror the server's.

export const QUICK_REACTIONS = ['👍', '❤️', '😂', '😮', '😢', '🙏']

export const INTERACTIVE_LIMITS = {
  body: 1024,
  footer: 60,
  buttons: 3,
  buttonTitle: 20,
  listButton: 20,
  rows: 10,
  rowTitle: 24,
  rowDescription: 72
}

// The server refuses a schedule closer than 30 seconds or further than 30 days.
export const MIN_SCHEDULE_MS = 60 * 1000
export const MAX_SCHEDULE_MS = 30 * 24 * 60 * 60 * 1000

const chars = (s) => [...(s || '')].length

/** A reply still waiting for its scheduled time. */
export function isScheduledMessage (message, now = new Date()) {
  return (
    message?.status === 'pending' &&
    !!message.scheduled_at &&
    new Date(message.scheduled_at).getTime() > now.getTime()
  )
}

/** Quick picks for "send later": in one hour, tomorrow at 9:00 and next Monday at 9:00, in local time. */
export function schedulePresets (now = new Date()) {
  const inAnHour = new Date(now.getTime() + 60 * 60 * 1000)
  inAnHour.setSeconds(0, 0)
  const tomorrow = new Date(now)
  tomorrow.setDate(now.getDate() + 1)
  tomorrow.setHours(9, 0, 0, 0)
  const monday = new Date(now)
  monday.setDate(now.getDate() + (((8 - now.getDay()) % 7) || 7))
  monday.setHours(9, 0, 0, 0)
  return [
    { key: 'inAnHour', at: inAnHour },
    { key: 'tomorrowMorning', at: tomorrow },
    { key: 'nextMonday', at: monday }
  ]
}

/** The value of a datetime-local input for a date, in local time. */
export function toLocalInputValue (date) {
  const pad = (n) => String(n).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}

/** Why a chosen schedule time is refused: 'invalid', 'past', 'tooFar', or '' when it is fine. */
export function scheduleProblem (date, now = new Date()) {
  if (!(date instanceof Date) || Number.isNaN(date.getTime())) return 'invalid'
  if (date.getTime() < now.getTime() + MIN_SCHEDULE_MS) return 'past'
  if (date.getTime() > now.getTime() + MAX_SCHEDULE_MS) return 'tooFar'
  return ''
}

/** Reactions grouped by emoji, in first-seen order, with who put them. */
export function groupReactions (reactions) {
  const groups = []
  const byEmoji = new Map()
  for (const r of reactions || []) {
    if (!r?.emoji) continue
    let g = byEmoji.get(r.emoji)
    if (!g) {
      g = { emoji: r.emoji, count: 0, names: [] }
      byEmoji.set(r.emoji, g)
      groups.push(g)
    }
    g.count++
    if (r.name) g.names.push(r.name)
  }
  return groups
}

/** The business's (any agent's) reaction on a message, or ''. WhatsApp keeps one per message. */
export function businessReaction (reactions) {
  return (reactions || []).find((r) => r.sender_type === 'agent')?.emoji || ''
}

/** Whether an agent can react to a message: a delivered WhatsApp message that is not a note. */
export function canReact (message, channel) {
  return (
    channel === 'whatsapp' &&
    !!message &&
    !message.private &&
    (message.type === 'incoming' || (message.type === 'outgoing' && ['sent', 'received'].includes(message.status))) &&
    !String(message.uuid || '').startsWith('pending-')
  )
}

export function emptyInteractive (type = 'button') {
  return { type, footer: '', buttons: [{ title: '' }, { title: '' }], list_button: '', rows: [{ title: '', description: '' }] }
}

/** The payload the server takes, with blank rows dropped. */
export function interactivePayload (form) {
  const clean = (rows, keepDescription) =>
    (rows || [])
      .map((r) => ({ title: (r.title || '').trim(), description: keepDescription ? (r.description || '').trim() : '' }))
      .filter((r) => r.title)
      .map((r) => (r.description ? r : { title: r.title }))
  const out = { type: form.type }
  if ((form.footer || '').trim()) out.footer = form.footer.trim()
  if (form.type === 'list') {
    out.list_button = (form.list_button || '').trim()
    out.rows = clean(form.rows, true)
  } else {
    out.buttons = clean(form.buttons, false)
  }
  return out
}

/** What is wrong with buttons or a list before sending: 'buttons', 'list', 'footer', 'body', or ''. */
export function interactiveProblem (form, bodyText) {
  const L = INTERACTIVE_LIMITS
  const body = (bodyText || '').trim()
  if (!body || chars(body) > L.body) return 'body'
  const p = interactivePayload(form)
  if (chars(p.footer) > L.footer) return 'footer'
  const distinct = (rows) => new Set(rows.map((r) => r.title.toLowerCase())).size === rows.length
  if (p.type === 'list') {
    const ok =
      p.list_button &&
      chars(p.list_button) <= L.listButton &&
      p.rows.length > 0 &&
      p.rows.length <= L.rows &&
      p.rows.every((r) => chars(r.title) <= L.rowTitle && chars(r.description) <= L.rowDescription) &&
      distinct(p.rows)
    return ok ? '' : 'list'
  }
  const ok =
    p.buttons.length > 0 &&
    p.buttons.length <= L.buttons &&
    p.buttons.every((b) => chars(b.title) <= L.buttonTitle) &&
    distinct(p.buttons)
  return ok ? '' : 'buttons'
}

/** The options a sent interactive message offered, for the timeline. */
export function interactiveOptions (interactive) {
  if (!interactive) return []
  return interactive.type === 'list' ? interactive.rows || [] : interactive.buttons || []
}
