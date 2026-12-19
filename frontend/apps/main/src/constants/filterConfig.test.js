import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { OPERATOR, operatorLabel } from './filterConfig'

const messages = JSON.parse(readFileSync(new URL('../../../../../i18n/en-US.json', import.meta.url), 'utf8'))
const translate = (key) => messages[key]

describe('filter operator labels', () => {
  it.each(Object.values(OPERATOR))('has a translation for %s', (operator) => {
    const key = operatorLabel(operator, (key) => key)
    expect(messages[key]).toBe(operator)
  })

  it('distinguishes matching a single value from matching a list', () => {
    expect(operatorLabel(OPERATOR.CONTAINS, translate)).toBe('contains')
    expect(operatorLabel(OPERATOR.NOT_CONTAINS, translate)).toBe('not contains')
    expect(operatorLabel(OPERATOR.CONTAINS, translate, { multiple: true })).toBe('contains any of')
    expect(operatorLabel(OPERATOR.NOT_CONTAINS, translate, { multiple: true })).toBe('contains none of')
  })
})
