// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import { hoursToGoDuration, isSignedGoDuration } from './string'

describe('isSignedGoDuration', () => {
  it.each(['23m', '1h30m', '24h', '-30m'])('accepts %j', (value) => {
    expect(isSignedGoDuration(value)).toBe(true)
  })

  it.each(['', '-', '24', '0.5', 'soon', '30 minutes', '30m1h'])('rejects %j', (value) => {
    expect(isSignedGoDuration(value)).toBe(false)
  })
})

describe('hoursToGoDuration', () => {
  it.each([
    ['24', '24h'], ['0.5', '0h30m'], ['1.5', '1h30m'], ['0', '0h'], ['-2', '-2h'], ['1.999', '2h'],
    ['30m', '30m'], ['', ''], ['soon', 'soon']
  ])('converts %j to %j', (value, expected) => {
    expect(hoursToGoDuration(value)).toBe(expected)
  })
})
