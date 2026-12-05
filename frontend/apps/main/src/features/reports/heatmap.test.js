import { describe, it, expect } from 'vitest'
import { heatmapRows, heatmapLevel, heatmapCSV, parseDay } from './heatmap.js'

describe('heatmap', () => {
  const data = {
    dates: ['2026-12-04', '2026-12-05'],
    cells: [
      { date: '2026-12-05', hour: 9, count: 3 },
      { date: '2026-12-05', hour: 23, count: 1 },
      { date: '2026-11-01', hour: 1, count: 7 } // outside the covered days
    ]
  }

  it('builds a full row per covered day', () => {
    const rows = heatmapRows(data)
    expect(rows.map((r) => r.date)).toEqual(['2026-12-04', '2026-12-05'])
    expect(rows[0].hours.every((c) => c === 0)).toBe(true)
    expect(rows[1].hours[9]).toBe(3)
    expect(rows[1].hours[23]).toBe(1)
    expect(heatmapRows(null)).toEqual([])
  })

  it('scales levels to the busiest hour', () => {
    expect(heatmapLevel(0, 10)).toBe(0)
    expect(heatmapLevel(1, 10)).toBe(1)
    expect(heatmapLevel(10, 10)).toBe(4)
    expect(heatmapLevel(5, 0)).toBe(0)
  })

  it('exports every hour to CSV', () => {
    const csv = heatmapCSV(heatmapRows(data)).trim().split('\n')
    expect(csv[0]).toBe('date,hour,count')
    expect(csv).toHaveLength(1 + 2 * 24)
    expect(csv).toContain('2026-12-05,09:00,3')
  })

  it('reads dates as calendar days', () => {
    const d = parseDay('2026-12-05')
    expect([d.getFullYear(), d.getMonth(), d.getDate()]).toEqual([2026, 11, 5])
  })
})
