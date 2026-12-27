import { addDays, addHours, addMonths, format, min, parseISO } from 'date-fns'

const MINUTE = 60
const HOUR = 3600
const DAY = 86400
const EMPTY = '-'

// Working time has no 24 hour days, so it stays in hours.
export const formatSpan = (seconds, { businessHours = false } = {}) => {
  if (seconds === null || seconds === undefined) return EMPTY
  const total = Math.round(seconds)
  if (total < MINUTE) return `${total}s`
  if (total < HOUR) return `${Math.floor(total / MINUTE)}m`
  if (total < DAY || businessHours) {
    const minutes = Math.floor((total % HOUR) / MINUTE)
    return `${Math.floor(total / HOUR)}h${minutes ? ` ${minutes}m` : ''}`
  }
  const hours = Math.floor((total % DAY) / HOUR)
  return `${Math.floor(total / DAY)}d${hours ? ` ${hours}h` : ''}`
}

export const formatNumber = (value) => {
  if (value === null || value === undefined) return EMPTY
  if (Math.abs(value) >= 100000) {
    return new Intl.NumberFormat(undefined, { notation: 'compact', maximumFractionDigits: 1 }).format(value)
  }
  return new Intl.NumberFormat(undefined, { maximumFractionDigits: Math.abs(value) < 10 ? 1 : 0 }).format(value)
}

export const formatPercent = (value) =>
  value === null || value === undefined ? EMPTY : `${Number(value.toFixed(1))}%`

export const formatMetric = (kind, value, options) => {
  if (kind === 'duration') return formatSpan(value, options)
  if (kind === 'hours') return formatSpan(value, { businessHours: true })
  if (kind === 'rate') return formatPercent(value)
  return formatNumber(value)
}

// Time metrics carry a median, an average and a 90th percentile. The rest have one value.
export const statValue = (kind, stat, statistic = 'median') => {
  if (!stat) return null
  // A longest wait or a total has no average or percentile.
  if (kind === 'duration' && statistic !== 'median') return stat[statistic] ?? stat.value ?? null
  return stat.value ?? null
}

// Rates change by percentage points and everything else by percent. Null when there is nothing to compare with.
export const compareValues = (kind, current, previous, better) => {
  if (current === null || previous === null || current === undefined || previous === undefined) return null
  if (kind !== 'rate' && previous === 0) return null
  const change = kind === 'rate' ? current - previous : ((current - previous) / previous) * 100
  const rounded = Number(change.toFixed(Math.abs(change) < 10 ? 1 : 0))
  const direction = rounded > 0 ? 'up' : rounded < 0 ? 'down' : 'flat'
  let tone = 'neutral'
  if (better && direction !== 'flat') tone = direction === better ? 'good' : 'bad'
  return { amount: Math.abs(rounded), direction, tone, unit: kind === 'rate' ? 'points' : 'percent' }
}

export const formatBucket = (bucket, size) => {
  const date = parseISO(bucket)
  if (size === 'hour') return format(date, 'HH:mm')
  if (size === 'month') return format(date, 'MMM yyyy')
  return format(date, 'd MMM')
}

// Returns the dates a bucket covers, cut to the report's own period.
export const bucketRange = (report, index) => {
  const start = parseISO(report.buckets[index])
  let end = start
  if (report.bucket === 'week') end = addDays(start, 6)
  if (report.bucket === 'month') end = addDays(addMonths(start, 1), -1)
  const from = format(start, 'yyyy-MM-dd')
  return {
    from: from < report.from ? report.from : from,
    to: format(min([end, parseISO(report.to)]), 'yyyy-MM-dd')
  }
}

export const formatDates = (from, to) => {
  const start = parseISO(from)
  const end = parseISO(to)
  if (from === to) return format(start, 'd MMM yyyy')
  const sameYear = start.getFullYear() === end.getFullYear()
  return `${format(start, sameYear ? 'd MMM' : 'd MMM yyyy')} - ${format(end, 'd MMM yyyy')}`
}

export const rangeLabel = (range) =>
  ['today', 'yesterday'].includes(range) ? `globals.terms.${range}` : `report.range.${range}`

// Names the time a bucket covers in full, for use away from the chart.
export const bucketLabel = (report, index) => {
  if (report.bucket !== 'hour') {
    const { from, to } = bucketRange(report, index)
    return formatDates(from, to)
  }
  const start = parseISO(report.buckets[index])
  return `${format(start, 'd MMM yyyy, HH:mm')} - ${format(addHours(start, 1), 'HH:mm')}`
}

// Writes a moment in the workspace timezone, which every report counts its days in.
export const formatMoment = (time, timeZone) =>
  new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short', timeZone }).format(new Date(time))

// Picks round axis steps, since a plain numeric scale would label durations 1h 23m.
export const axisTicks = (kind, max) => {
  if (kind === 'rate') return [0, 25, 50, 75, 100]
  if (!max) return [0, 1]
  const steps =
    kind === 'duration'
      ? [15, 30, 60, 300, 600, 900, 1800, HOUR, 2 * HOUR, 4 * HOUR, 6 * HOUR, 12 * HOUR, DAY, 2 * DAY, 4 * DAY, 7 * DAY, 14 * DAY, 30 * DAY, 60 * DAY, 120 * DAY]
      : Array.from({ length: 8 }, (_, i) => [1, 2, 5].map((n) => n * 10 ** i)).flat()
  const step = steps.find((s) => max / s <= 5) ?? steps.at(-1)
  return Array.from({ length: Math.ceil(max / step) + 1 }, (_, i) => i * step)
}

// Shows a bar's share of the largest one. A value above 0 stays visible however small it is.
export const barStyle = (value, largest) => ({
  clipPath: `inset(0 ${100 - (value > 0 ? Math.max(1, (value / largest) * 100) : 0)}% 0 0 round 2px)`
})

// Spreadsheets run cells that start with these characters, so they get a leading quote.
const csvCell = (value) => {
  const text = value === null || value === undefined ? '' : String(value)
  const safe = typeof value === 'string' && /^[=+\-@\t\r]/.test(text) ? `'${text}` : text
  return /[",\n\r]/.test(safe) ? `"${safe.replaceAll('"', '""')}"` : safe
}

export const toCSV = (rows) => rows.map((row) => row.map(csvCell).join(',')).join('\r\n')

export const downloadCSV = (filename, rows) => {
  const url = URL.createObjectURL(new Blob([toCSV(rows)], { type: 'text/csv;charset=utf-8' }))
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  link.click()
  URL.revokeObjectURL(url)
}
