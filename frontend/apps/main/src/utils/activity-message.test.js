import { describe, it, expect, vi } from 'vitest'

vi.mock('@main/i18n', () => ({ getI18n: () => null }))

import { activityMessageText } from './activity-message'
import { statusLabel, actionValueLabel } from './default-names'

const es = {
  'conversation.activity.selfAssign': '{actor} se asignó esta conversación',
  'conversation.activity.statusChange': '{actor} marcó la conversación como {value}',
  'conversation.activity.assignedTeamChange': '{actor} asignó la conversación al equipo {value}',
  'conversation.activity.assignedUserChange': '{actor} asignó la conversación a {value}',
  'conversation.statusName.resolved': 'Resuelta',
  'conversation.priorityName.high': 'Alta',
  'globals.terms.system': 'Sistema'
}
const t = (key, params = {}) =>
  (es[key] || key).replace(/\{(\w+)\}/g, (_, k) => params[k] ?? '')

describe('activityMessageText', () => {
  it('renders new activities from their meta', () => {
    const message = {
      content: 'Sistema se asignó esta conversación',
      meta: { activity_type: 'status_change', activity_actor: 'System', activity_value: 'Resolved', activity_actor_system: 'true' }
    }
    expect(activityMessageText(message, t)).toBe('Sistema marcó la conversación como Resuelta')
  })

  it('translates activities stored in English', () => {
    expect(activityMessageText({ content: 'System self-assigned this conversation', meta: { activity_type: 'self_assign' } }, t))
      .toBe('Sistema se asignó esta conversación')
    expect(activityMessageText({ content: 'Assigned to Support team by Ana Pérez', meta: '{}' }, t))
      .toBe('Ana Pérez asignó la conversación al equipo Support')
    expect(activityMessageText({ content: 'Assigned to Luis by Ana', meta: null }, t))
      .toBe('Ana asignó la conversación a Luis')
  })

  it('keeps text it does not recognise', () => {
    expect(activityMessageText({ content: 'Algo distinto', meta: {} }, t)).toBe('Algo distinto')
  })
})

describe('default names', () => {
  it('translates built-in names only', () => {
    expect(statusLabel('Resolved', t)).toBe('Resuelta')
    expect(statusLabel('Waiting on vendor', t)).toBe('Waiting on vendor')
    expect(actionValueLabel('set_priority', 'High', t)).toBe('Alta')
    expect(actionValueLabel('set_tags', 'High', t)).toBe('High')
  })
})
