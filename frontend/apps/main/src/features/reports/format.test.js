import { describe, expect, it } from 'vitest'
import { bucketRange, compareValues, toCSV } from './format'

describe('report formatting', () => {
  it('compares rates in points and the rest in percent', () => {
    expect(compareValues('rate', 80, 75, 'up')).toEqual({ amount: 5, direction: 'up', tone: 'good', unit: 'points' })
    expect(compareValues('duration', 50, 100, 'down')).toEqual({ amount: 50, direction: 'down', tone: 'good', unit: 'percent' })
    expect(compareValues('count', 200, 100)).toMatchObject({ amount: 100, tone: 'neutral' })
    expect(compareValues('count', 5, 0)).toBe(null)
    expect(compareValues('rate', null, 10, 'up')).toBe(null)
    expect(compareValues('count', 5, 5, 'up')).toMatchObject({ direction: 'flat', tone: 'neutral' })
  })

  it('cuts a bucket to the period', () => {
    const report = { bucket: 'week', from: '2026-12-02', to: '2026-12-10', buckets: ['2026-11-30T00:00', '2026-12-07T00:00'] }
    expect(bucketRange(report, 0)).toEqual({ from: '2026-12-02', to: '2026-12-06' })
    expect(bucketRange(report, 1)).toEqual({ from: '2026-12-07', to: '2026-12-10' })
  })

  it('quotes CSV text and stops formulas', () => {
    expect(toCSV([['a,b', '=1+1', -5, null, 'say "hi"']])).toBe(`"a,b",'=1+1,-5,,"say ""hi"""`)
  })
})
