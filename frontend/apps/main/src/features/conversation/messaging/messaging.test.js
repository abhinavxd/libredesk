import { describe, expect, it } from 'vitest'
import {
  businessReaction,
  canReact,
  groupReactions,
  interactivePayload,
  interactiveProblem,
  interactiveOptions,
  isScheduledMessage,
  schedulePresets,
  scheduleProblem,
  toLocalInputValue
} from './messaging.js'

const now = new Date(2026, 11, 2, 15, 20, 10) // Wednesday

describe('scheduled replies', () => {
  it('tells a waiting reply from a due or sent one', () => {
    const later = new Date(now.getTime() + 60000).toISOString()
    expect(isScheduledMessage({ status: 'pending', scheduled_at: later }, now)).toBe(true)
    expect(isScheduledMessage({ status: 'sent', scheduled_at: later }, now)).toBe(false)
    expect(isScheduledMessage({ status: 'pending', scheduled_at: now.toISOString() }, now)).toBe(false)
    expect(isScheduledMessage({ status: 'pending' }, now)).toBe(false)
  })

  it('offers in an hour, tomorrow 9:00 and next Monday 9:00', () => {
    const [hour, tomorrow, monday] = schedulePresets(now)
    expect(hour.at.getHours()).toBe(16)
    expect(hour.at.getMinutes()).toBe(20)
    expect(hour.at.getSeconds()).toBe(0)
    expect([tomorrow.at.getDate(), tomorrow.at.getHours()]).toEqual([3, 9])
    expect([monday.at.getDay(), monday.at.getDate(), monday.at.getHours()]).toEqual([1, 7, 9])
    // On a Monday, "next Monday" is a week ahead.
    const onMonday = schedulePresets(new Date(2026, 11, 7, 8, 0))[2].at
    expect(onMonday.getDate()).toBe(14)
  })

  it('formats a local datetime input value', () => {
    expect(toLocalInputValue(new Date(2026, 0, 5, 7, 4))).toBe('2026-01-05T07:04')
  })

  it('refuses times too close, too far or invalid', () => {
    expect(scheduleProblem(new Date('x'), now)).toBe('invalid')
    expect(scheduleProblem(new Date(now.getTime() + 10000), now)).toBe('past')
    expect(scheduleProblem(new Date(now.getTime() + 31 * 86400000), now)).toBe('tooFar')
    expect(scheduleProblem(new Date(now.getTime() + 3600000), now)).toBe('')
  })
})

describe('reactions', () => {
  const reactions = [
    { emoji: '👍', sender_type: 'contact', name: 'Ana' },
    { emoji: '❤️', sender_type: 'agent', name: 'Luis' },
    { emoji: '👍', sender_type: 'agent', name: 'Eva' }
  ]
  it('groups by emoji', () => {
    expect(groupReactions(reactions)).toEqual([
      { emoji: '👍', count: 2, names: ['Ana', 'Eva'] },
      { emoji: '❤️', count: 1, names: ['Luis'] }
    ])
    expect(groupReactions(null)).toEqual([])
  })
  it('finds the business reaction', () => {
    expect(businessReaction(reactions)).toBe('❤️')
    expect(businessReaction([{ emoji: '👍', sender_type: 'contact' }])).toBe('')
  })
  it('allows reacting to delivered WhatsApp messages only', () => {
    expect(canReact({ uuid: 'a', type: 'incoming' }, 'whatsapp')).toBe(true)
    expect(canReact({ uuid: 'a', type: 'outgoing', status: 'sent' }, 'whatsapp')).toBe(true)
    expect(canReact({ uuid: 'a', type: 'outgoing', status: 'pending' }, 'whatsapp')).toBe(false)
    expect(canReact({ uuid: 'a', type: 'incoming', private: true }, 'whatsapp')).toBe(false)
    expect(canReact({ uuid: 'a', type: 'activity' }, 'whatsapp')).toBe(false)
    expect(canReact({ uuid: 'pending-1', type: 'incoming' }, 'whatsapp')).toBe(false)
    expect(canReact({ uuid: 'a', type: 'incoming' }, 'email')).toBe(false)
  })
})

describe('buttons and lists', () => {
  it('builds the payload without blank rows', () => {
    const form = { type: 'button', footer: ' pie ', buttons: [{ title: ' Sí ' }, { title: '' }, { title: 'No' }], rows: [{ title: 'x' }] }
    expect(interactivePayload(form)).toEqual({ type: 'button', footer: 'pie', buttons: [{ title: 'Sí' }, { title: 'No' }] })
    const list = { type: 'list', footer: '', list_button: ' Ver ', rows: [{ title: 'Uno', description: ' d ' }, { title: 'Dos', description: '' }, { title: ' ' }] }
    expect(interactivePayload(list)).toEqual({ type: 'list', list_button: 'Ver', rows: [{ title: 'Uno', description: 'd' }, { title: 'Dos' }] })
  })

  it('checks Meta limits', () => {
    const buttons = (...titles) => ({ type: 'button', buttons: titles.map((title) => ({ title })) })
    expect(interactiveProblem(buttons('Sí', 'No'), 'texto')).toBe('')
    expect(interactiveProblem(buttons('Sí'), '  ')).toBe('body')
    expect(interactiveProblem(buttons('a', 'b', 'c', 'd'), 't')).toBe('buttons')
    expect(interactiveProblem(buttons('Sí', 'sí'), 't')).toBe('buttons')
    expect(interactiveProblem(buttons('x'.repeat(21)), 't')).toBe('buttons')
    expect(interactiveProblem({ ...buttons('a'), footer: 'x'.repeat(61) }, 't')).toBe('footer')
    const list = (button, rows) => ({ type: 'list', list_button: button, rows })
    expect(interactiveProblem(list('Ver', [{ title: 'Uno' }]), 't')).toBe('')
    expect(interactiveProblem(list('', [{ title: 'Uno' }]), 't')).toBe('list')
    expect(interactiveProblem(list('Ver', [{ title: 'Uno', description: 'x'.repeat(73) }]), 't')).toBe('list')
    expect(interactiveProblem(list('Ver', Array.from({ length: 11 }, (_, i) => ({ title: `o${i}` }))), 't')).toBe('list')
  })

  it('lists the options of a sent message', () => {
    expect(interactiveOptions({ type: 'button', buttons: [{ title: 'a' }] })).toEqual([{ title: 'a' }])
    expect(interactiveOptions({ type: 'list', rows: [{ title: 'r' }] })).toEqual([{ title: 'r' }])
    expect(interactiveOptions(null)).toEqual([])
  })
})
