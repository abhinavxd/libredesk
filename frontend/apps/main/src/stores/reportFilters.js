import { computed, reactive } from 'vue'
import { useNow } from '@vueuse/core'
import { defineStore } from 'pinia'
import { addDays, endOfMonth, format, isValid, parseISO, startOfMonth, startOfWeek, subDays, subMonths } from 'date-fns'
import { useAppSettingsStore } from '@main/stores/appSettings'

const ISO = 'yyyy-MM-dd'
export const LISTS = ['agents', 'teams', 'inboxes', 'tags', 'priorities', 'channels', 'words']
const PARAMS = {
  agents: 'agent_ids',
  teams: 'team_ids',
  inboxes: 'inbox_ids',
  tags: 'tag_ids',
  priorities: 'priority_ids',
  channels: 'channels',
  words: 'words'
}
const isDate = (value) => /^\d{4}-\d{2}-\d{2}$/.test(value) && isValid(parseISO(value))

export const RANGES = ['today', 'yesterday', 'last7', 'last30', 'last90', 'thisWeek', 'lastWeek', 'thisMonth', 'lastMonth', 'last365']
export const STATISTICS = ['median', 'average', 'p90']

const defaults = () => ({
  range: 'last30',
  from: '',
  to: '',
  compare: true,
  businessHours: false,
  statistic: 'median',
  agents: [],
  teams: [],
  inboxes: [],
  tags: [],
  priorities: [],
  channels: [],
  words: []
})

// Reads filters written the way a report's URL and a saved report hold them.
const readFilters = (input) => {
  const out = defaults()
  if (isDate(input.from) && isDate(input.to) && input.from <= input.to) {
    Object.assign(out, { range: 'custom', from: input.from, to: input.to })
  } else if (RANGES.includes(input.range)) {
    out.range = input.range
  }
  out.compare = input.compare !== '0'
  out.businessHours = input.business_hours === '1'
  if (STATISTICS.includes(input.statistic)) out.statistic = input.statistic
  for (const name of LISTS) {
    if (typeof input[name] === 'string') out[name] = input[name].split(',').filter(Boolean)
  }
  return out
}

// Writes only the filters that differ from the defaults.
const writeFilters = (values) => {
  const out = {}
  if (values.range === 'custom') Object.assign(out, { from: values.from, to: values.to })
  else if (values.range !== 'last30') out.range = values.range
  if (!values.compare) out.compare = '0'
  if (values.businessHours) out.business_hours = '1'
  if (values.statistic !== 'median') out.statistic = values.statistic
  for (const name of LISTS) if (values[name].length) out[name] = values[name].join(',')
  return out
}

const listParamsOf = (values) =>
  Object.fromEntries(LISTS.filter((name) => values[name].length).map((name) => [PARAMS[name], values[name].join(',')]))

// Reports whether two sets of filters mean the same, so a default that is written out equals one that is left out.
export const sameFilters = (a, b) => {
  const text = (filters) => JSON.stringify(writeFilters(readFilters(filters)))
  return text(a) === text(b)
}

export const useReportFiltersStore = defineStore('reportFilters', () => {
  const settings = useAppSettingsStore()
  const state = reactive(defaults())

  // Undefined when the workspace timezone is one the browser does not know.
  const timeZone = computed(() => {
    const name = settings.settings?.['app.timezone'] || undefined
    try {
      new Intl.DateTimeFormat(undefined, { timeZone: name })
      return name
    } catch {
      return undefined
    }
  })

  // Reports use workspace dates, which can differ from the browser's. A page left open moves on to the new day at midnight.
  const now = useNow({ interval: 60_000 })
  const todayISO = computed(() =>
    new Intl.DateTimeFormat('en-CA', { timeZone: timeZone.value, year: 'numeric', month: '2-digit', day: '2-digit' }).format(now.value)
  )
  const today = () => parseISO(todayISO.value)

  const datesOf = ({ range, from, to: until }) => {
    const day = today()
    const to = format(day, ISO)
    switch (range) {
      case 'today':
        return { from: to, to }
      case 'yesterday':
        return { from: format(subDays(day, 1), ISO), to: format(subDays(day, 1), ISO) }
      case 'last7':
        return { from: format(subDays(day, 6), ISO), to }
      case 'last90':
        return { from: format(subDays(day, 89), ISO), to }
      case 'last365':
        return { from: format(subDays(day, 364), ISO), to }
      case 'thisWeek':
        return { from: format(startOfWeek(day, { weekStartsOn: 1 }), ISO), to }
      case 'lastWeek': {
        const week = subDays(startOfWeek(day, { weekStartsOn: 1 }), 7)
        return { from: format(week, ISO), to: format(addDays(week, 6), ISO) }
      }
      case 'thisMonth':
        return { from: format(startOfMonth(day), ISO), to }
      case 'lastMonth': {
        const month = subMonths(day, 1)
        return { from: format(startOfMonth(month), ISO), to: format(endOfMonth(month), ISO) }
      }
      case 'custom':
        return { from, to: until }
      default:
        return { from: format(subDays(day, 29), ISO), to }
    }
  }

  const paramsOf = (values) => ({
    ...datesOf(values),
    ...listParamsOf(values),
    ...(values.compare && { compare: true }),
    ...(values.businessHours && { business_hours: true })
  })

  const dates = computed(() => datesOf(state))
  const listParams = computed(() => listParamsOf(state))
  const params = computed(() => paramsOf(state))
  const query = computed(() => writeFilters(state))

  // Returns the request parameters for saved filters.
  const paramsFor = (filters) => paramsOf(readFilters(filters))

  const applyQuery = (input) => Object.assign(state, readFilters(input))

  const clearLists = () => LISTS.forEach((name) => (state[name] = []))

  return { state, timeZone, dates, params, paramsFor, listParams, query, applyQuery, clearLists, today }
})
