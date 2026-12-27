export const MIN_COLUMN_WIDTH = 60
export const MAX_COLUMN_WIDTH = 1000
// The server rejects a longer list.
export const MAX_COLUMNS = 50
export const MAX_CARD_TEXTS = 2
const ATTRIBUTE_COLUMN_WIDTH = 150

// `asc` and `desc` name the sorts in the conversation store that the column header offers.
// `mark` fields are icons on a card and can sit next to the contact name. `onCard` fields are always on the card.
export const LIST_FIELDS = [
  { key: 'subject', labelKey: 'globals.terms.subject', width: 380, onCard: true },
  { key: 'last_message', labelKey: 'globals.terms.lastMessage', width: 300, onCard: true },
  { key: 'status', labelKey: 'globals.terms.status', width: 120, mark: true },
  { key: 'priority', labelKey: 'globals.terms.priority', width: 120, desc: 'priority_first', mark: true },
  { key: 'assignee', labelKey: 'globals.terms.assignee', width: 160 },
  { key: 'team', labelKey: 'globals.terms.team', width: 150 },
  // The table shows the channel icon in its inbox column.
  { key: 'channel', labelKey: 'globals.terms.channel', mark: true },
  { key: 'inbox', labelKey: 'globals.terms.inbox', width: 160 },
  { key: 'sla', labelKey: 'globals.terms.sla', width: 90, asc: 'next_sla_target', mark: true },
  { key: 'waiting_since', labelKey: 'globals.terms.waitingSince', width: 120, asc: 'waiting_longest', mark: true, time: true },
  { key: 'snoozed_until', labelKey: 'globals.terms.snoozedUntil', width: 160 },
  { key: 'last_message_at', labelKey: 'globals.terms.lastMessageAt', width: 155, asc: 'oldest', desc: 'newest', time: true, onCard: true },
  { key: 'tags', labelKey: 'globals.terms.tag', plural: true, width: 200 },
  { key: 'reference_number', labelKey: 'globals.terms.referenceNumber', width: 150 },
  { key: 'email', labelKey: 'globals.terms.email', width: 220 },
  { key: 'created_at', labelKey: 'globals.terms.createdAt', width: 120, asc: 'started_first', desc: 'started_last', time: true },
  { key: 'first_reply_at', labelKey: 'globals.terms.firstReplyAt', width: 130, time: true },
  { key: 'last_reply_at', labelKey: 'globals.terms.lastReplyAt', width: 130, time: true },
  { key: 'resolved_at', labelKey: 'globals.terms.resolvedAt', width: 130, time: true }
]

export const CONTACT_COLUMN_WIDTH = 220

export const DEFAULT_COLUMNS = [
  'subject',
  'sla',
  'priority',
  'assignee',
  'waiting_since',
  'last_message_at'
]

// The attribute key follows the prefix, so a contact and a conversation attribute can share a key.
export const attributeFields = (attributes) =>
  attributes.map((attribute) => ({
    key: `${attribute.applies_to}_attribute:${attribute.key}`,
    label: attribute.name,
    attribute,
    width: ATTRIBUTE_COLUMN_WIDTH
  }))
