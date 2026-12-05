// Segment rules as the API takes them: { match: 'all' | 'any', conditions: [...] }.
// Each condition is { field, op, key?, value }.

export const CHANNELS = ['whatsapp', 'email', 'phone', 'telegram', 'messenger', 'instagram', 'livechat', 'api']
export const CONSENTS = ['granted', 'revoked', 'unknown']

// FIELDS lists each field with its operators and the kind of value input it needs.
export const FIELDS = {
  tag: { ops: ['has', 'not_has'], input: 'tag' },
  channel: { ops: ['has', 'not_has'], input: 'channel' },
  consent: { ops: ['is', 'is_not'], input: 'consent' },
  country: { ops: ['is', 'is_not'], input: 'country' },
  attribute: { ops: ['equals', 'not_equals', 'contains', 'exists', 'not_exists'], input: 'text', needsKey: true },
  created: { ops: ['within_days', 'older_than_days'], input: 'days' },
  last_conversation: { ops: ['within_days', 'older_than_days'], input: 'days' }
}

const DEFAULT_VALUES = { channel: 'whatsapp', consent: 'granted', created: '30', last_conversation: '30' }

export function newCondition (field = 'tag') {
  if (!FIELDS[field]) field = 'tag'
  return { field, op: FIELDS[field].ops[0], key: '', value: DEFAULT_VALUES[field] || '' }
}

// changeField resets the operator and value when the field changes.
export function changeField (_condition, field) {
  return newCondition(field)
}

export function needsValue (condition) {
  return !['exists', 'not_exists'].includes(condition.op)
}

// isComplete tells whether a condition has everything the API checks.
export function isComplete (condition) {
  const def = FIELDS[condition.field]
  if (!def || !def.ops.includes(condition.op)) return false
  if (def.needsKey && !/^[a-zA-Z0-9_-]{1,100}$/.test(condition.key || '')) return false
  if (!needsValue(condition)) return true
  const value = String(condition.value ?? '').trim()
  if (value === '') return false
  if (def.input === 'days') {
    const n = Number(value)
    return Number.isInteger(n) && n >= 1 && n <= 3650
  }
  return true
}

// toPayload drops fields the API does not use and trims values.
export function toPayload (rules) {
  return {
    match: rules?.match === 'any' ? 'any' : 'all',
    conditions: (rules?.conditions || []).map((c) => {
      const out = { field: c.field, op: c.op, value: needsValue(c) ? String(c.value ?? '').trim() : '' }
      if (FIELDS[c.field]?.needsKey) out.key = (c.key || '').trim()
      return out
    })
  }
}

// fromPayload fills the editable shape from what the API returns.
export function fromPayload (rules) {
  return {
    match: rules?.match === 'any' ? 'any' : 'all',
    conditions: (rules?.conditions || []).map((c) => ({
      field: c.field,
      op: c.op,
      key: c.key || '',
      value: c.value == null ? '' : String(c.value)
    }))
  }
}
