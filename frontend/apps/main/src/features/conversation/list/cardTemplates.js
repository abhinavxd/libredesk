const TOP = ['status', 'channel', 'sla', 'priority', 'waiting_since']

const DEFAULT_CARD = {
  // Icons next to the contact name, in order.
  top: TOP,
  // Fields in the line under the message, in order.
  bottom: [],
  compact: false,
  hide_subject: false,
  // 'photo', 'channel' for the channel icon in its place, or 'none'.
  picture: 'photo',
  hide_assignee: false
}

export const CUSTOM_CARD = 'custom'

export const CARD_TEMPLATE_LABELS = {
  default: 'globals.terms.default',
  compact: 'globals.terms.compact',
  simple: 'globals.terms.simple',
  details_below: 'conversation.list.detailsBelow'
}

export const CARD_TEMPLATES = {
  default: DEFAULT_CARD,
  compact: { ...DEFAULT_CARD, compact: true, hide_subject: true, picture: 'none' },
  simple: { ...DEFAULT_CARD, top: ['status'], hide_assignee: true },
  details_below: { ...DEFAULT_CARD, top: ['status'], bottom: TOP.slice(1) }
}
