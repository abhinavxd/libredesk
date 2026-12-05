export const HEATMAP_HOURS = Array.from({ length: 24 }, (_, h) => h)

// Opacity of the accent colour for each activity level; level 0 is an empty cell.
export const HEATMAP_LEVELS = [0, 0.2, 0.4, 0.65, 0.9]

// heatmapRows turns the API response into one row per day with a count for every hour.
export function heatmapRows (data) {
  const byDay = new Map((data?.dates || []).map((date) => [date, new Array(24).fill(0)]))
  for (const cell of data?.cells || []) {
    const hours = byDay.get(cell.date)
    if (hours && cell.hour >= 0 && cell.hour < 24) hours[cell.hour] += cell.count
  }
  return [...byDay.entries()].map(([date, hours]) => ({ date, hours }))
}

// heatmapLevel maps a count to 0-4, relative to the busiest hour shown.
export function heatmapLevel (count, max) {
  if (!count || !max) return 0
  return Math.max(1, Math.ceil((count / max) * (HEATMAP_LEVELS.length - 1)))
}

// parseDay reads a YYYY-MM-DD string as a calendar day, without timezone shifts.
export function parseDay (date) {
  const [y, m, d] = date.split('-').map(Number)
  return new Date(y, m - 1, d)
}

export const hourLabel = (h) => `${String(h).padStart(2, '0')}:00`

// heatmapCSV lists every day and hour, including empty ones.
export function heatmapCSV (rows) {
  const lines = ['date,hour,count']
  for (const row of rows) {
    row.hours.forEach((count, hour) => lines.push(`${row.date},${hourLabel(hour)},${count}`))
  }
  return lines.join('\n') + '\n'
}
