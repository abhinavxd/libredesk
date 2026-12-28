import { expect, test } from 'vitest'
import { deepMerge } from './object'

test('merges nested objects and replaces custom attributes', () => {
  const target = { contact: { name: 'Sam', email: 'a' }, custom_attributes: { plan: 'free', old: 1 } }
  deepMerge(target, { contact: { email: 'b' }, custom_attributes: { plan: 'pro' } })
  expect(target).toEqual({ contact: { name: 'Sam', email: 'b' }, custom_attributes: { plan: 'pro' } })
})

test('ignores keys that reach the shared object prototype', () => {
  deepMerge({ contact: {} }, JSON.parse('{"contact":{"__proto__":{"polluted":1},"constructor":{"prototype":{"polluted":1}}}}'))
  expect({}.polluted).toBe(undefined)
})
