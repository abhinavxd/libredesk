import { describe, expect, it, vi } from 'vitest'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key) => key }) }))
vi.mock('@/stores/conversation', () => ({
  useConversationStore: () => ({ statusOptions: [], priorityOptions: [] })
}))
vi.mock('@/stores/inbox', () => ({ useInboxStore: () => ({ options: [] }) }))
vi.mock('@/stores/sla', () => ({ useSlaStore: () => ({ options: [] }) }))
vi.mock('@/stores/customAttributes', () => ({
  useCustomAttributeStore: () => ({
    contactAttributeOptions: [
      { key: 'shared', label: 'Contact plan', data_type: 'text', values: [] }
    ],
    conversationAttributeOptions: [
      { key: 'shared', label: 'Conversation plan', data_type: 'checkbox', values: [] }
    ]
  })
}))

import { useConversationFilters } from './useConversationFilters'

describe('shared and personal view filters', () => {
  const timestampFields = [
    'created_at',
    'waiting_since',
    'snoozed_until',
    'last_message_at',
    'last_interaction_at',
    'next_sla_deadline_at',
    'first_reply_at',
    'last_resolved_at',
    'last_incoming_at',
    'csat_responded_at',
    'last_ai_handoff_at',
    'first_response_breached_at',
    'next_response_breached_at',
    'resolution_breached_at'
  ]
  const durations = ['older than', 'within the last', 'within the next']

  it.each(timestampFields)('offers date and duration operators on %s', (field) => {
    const filter = useConversationFilters().conversationsListFilters.value[field]
    expect(filter.type).toBe('date')
    expect(filter.operators).toEqual(expect.arrayContaining([
      'equals', 'not equals', 'set', 'not set', 'greater than', 'less than', 'between', ...durations
    ]))
  })

  it('keeps duration operators off other view fields', () => {
    const { conversationsListFilters } = useConversationFilters()
    for (const [field, filter] of Object.entries(conversationsListFilters.value)) {
      if (timestampFields.includes(field)) continue
      for (const operator of durations) expect(filter.operators, field).not.toContain(operator)
    }
  })
})

describe('automation filter configuration', () => {
  it('keeps contact and conversation attributes with identical keys separate', () => {
    const { contactCustomAttributes, conversationCustomAttributes } = useConversationFilters()
    expect(contactCustomAttributes.value.shared.type).toBe('text')
    expect(conversationCustomAttributes.value.shared.type).toBe('boolean')
    expect(contactCustomAttributes.value.shared.label).toBe('Contact plan')
    expect(conversationCustomAttributes.value.shared.label).toBe('Conversation plan')
  })

  it('exposes message and contact conditions on updates without exposing transient recipients', () => {
    const { conversationFilters, newConversationFilters } = useConversationFilters()
    for (const field of [
      'subject',
      'content',
      'contact_email',
      'channel',
      'tags',
      'within_business_hours'
    ]) {
      expect(conversationFilters.value[field]).toBeDefined()
      expect(newConversationFilters.value[field]).toBeDefined()
    }
    expect(newConversationFilters.value.to).toBeDefined()
    expect(conversationFilters.value.to).toBeUndefined()
  })

  it('offers only stored status categories and supported channels', () => {
    const { conversationFilters } = useConversationFilters()
    expect(conversationFilters.value.status_category.options.map((option) => option.value)).toEqual(
      ['open', 'waiting', 'resolved']
    )
    expect(conversationFilters.value.channel.options.map((option) => option.value)).toEqual([
      'email',
      'livechat',
      'whatsapp'
    ])
  })

  it('uses durations for every time condition', () => {
    const { conversationFilters } = useConversationFilters()
    const timeFields = Object.entries(conversationFilters.value).filter(([field]) => field.startsWith('hours_'))
    expect(timeFields).toHaveLength(10)
    for (const [, { type }] of timeFields) expect(type).toBe('duration')
  })

  it('matches countries by the stored two letter code', () => {
    const { contact_country } = useConversationFilters().conversationFilters.value
    expect(contact_country.type).toBe('select')
    expect(contact_country.options.find((option) => option.label === 'India').value).toBe('IN')
  })

  it('allows checking missing time values and missing ratings explicitly', () => {
    const { conversationFilters } = useConversationFilters()
    for (const field of [
      'hours_waiting',
      'hours_since_last_message',
      'hours_since_last_incoming',
      'hours_since_last_activity',
      'hours_until_sla_deadline',
      'csat_rating'
    ]) {
      expect(conversationFilters.value[field].operators).toContain('set')
      expect(conversationFilters.value[field].operators).toContain('not set')
    }
  })
})
