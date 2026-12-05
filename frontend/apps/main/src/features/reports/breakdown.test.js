import { describe, expect, it } from 'vitest'
import { filterBreakdownRows, sortBreakdownRows } from './breakdown'

const row = (id, name, extra = {}) => ({
  id, name, conversations: 0, resolved: 0, open: 0, replies: 0,
  avg_first_response_seconds: 0, avg_resolution_seconds: 0, csat_average: 0, csat_responses: 0, ...extra
})

const rows = [
  row(1, 'Ana', { conversations: 5, avg_first_response_seconds: 300 }),
  row(2, 'Bruno', { conversations: 9, avg_first_response_seconds: 60 }),
  row(3, 'Carla'),
  row(0, '', { open: 2 })
]
const nameOf = (r) => (r.id === 0 ? 'Sin asignar' : r.name)

describe('report breakdown', () => {
  it('hides rows without activity and filters by name', () => {
    expect(filterBreakdownRows(rows, { hideInactive: true, nameOf }).map((r) => r.id)).toEqual([1, 2, 0])
    expect(filterBreakdownRows(rows, { search: 'SIN', nameOf }).map((r) => r.id)).toEqual([0])
    expect(filterBreakdownRows(rows)).toHaveLength(4)
  })

  it('sorts numbers both ways and names alphabetically', () => {
    expect(sortBreakdownRows(rows, 'conversations', true, nameOf).map((r) => r.id)).toEqual([2, 1, 3, 0])
    expect(sortBreakdownRows(rows, 'name', false, nameOf).map((r) => r.id)).toEqual([1, 2, 3, 0])
  })

  it('keeps rows without a time last, whichever the direction', () => {
    expect(sortBreakdownRows(rows, 'avg_first_response_seconds', false, nameOf).map((r) => r.id)).toEqual([2, 1, 3, 0])
    expect(sortBreakdownRows(rows, 'avg_first_response_seconds', true, nameOf).map((r) => r.id)).toEqual([1, 2, 3, 0])
  })
})
