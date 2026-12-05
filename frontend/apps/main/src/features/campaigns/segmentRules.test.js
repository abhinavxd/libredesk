import { describe, expect, it } from 'vitest'
import { changeField, fromPayload, isComplete, needsValue, newCondition, toPayload } from './segmentRules.js'

describe('segment rules', () => {
  it('starts each field with its first operator and a default value', () => {
    expect(newCondition('channel')).toEqual({ field: 'channel', op: 'has', key: '', value: 'whatsapp' })
    expect(newCondition('created')).toMatchObject({ op: 'within_days', value: '30' })
    expect(newCondition('nope').field).toBe('tag')
    expect(changeField({ field: 'tag', op: 'not_has', value: '3' }, 'consent')).toMatchObject({ op: 'is', value: 'granted' })
  })

  it('checks conditions like the API', () => {
    expect(isComplete({ field: 'tag', op: 'has', value: '' })).toBe(false)
    expect(isComplete({ field: 'tag', op: 'has', value: '3' })).toBe(true)
    expect(isComplete({ field: 'tag', op: 'is', value: '3' })).toBe(false)
    expect(isComplete({ field: 'attribute', op: 'exists', key: 'plan', value: '' })).toBe(true)
    expect(isComplete({ field: 'attribute', op: 'equals', key: 'bad key', value: 'x' })).toBe(false)
    expect(isComplete({ field: 'created', op: 'within_days', value: '0' })).toBe(false)
    expect(isComplete({ field: 'created', op: 'within_days', value: '2.5' })).toBe(false)
    expect(isComplete({ field: 'last_conversation', op: 'older_than_days', value: '90' })).toBe(true)
    expect(needsValue({ op: 'not_exists' })).toBe(false)
  })

  it('round-trips the API shape', () => {
    const payload = toPayload({
      match: 'something',
      conditions: [
        { field: 'attribute', op: 'not_exists', key: ' plan ', value: 'ignored' },
        { field: 'country', op: 'is', key: 'x', value: ' ES ' }
      ]
    })
    expect(payload).toEqual({
      match: 'all',
      conditions: [
        { field: 'attribute', op: 'not_exists', key: 'plan', value: '' },
        { field: 'country', op: 'is', value: 'ES' }
      ]
    })
    expect(fromPayload({ match: 'any', conditions: [{ field: 'created', op: 'within_days', value: 30 }] })).toEqual({
      match: 'any',
      conditions: [{ field: 'created', op: 'within_days', key: '', value: '30' }]
    })
    expect(fromPayload(null)).toEqual({ match: 'all', conditions: [] })
  })
})
