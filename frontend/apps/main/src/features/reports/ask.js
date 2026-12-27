import { newCard } from './cards'
import { formatNumber } from './format'
import { useBreakdowns } from './groups'
import { metricLabel } from './metrics'

const GROUP_TYPES = { hour_of_week: 'heatmap', hour_asked: 'heatmap', duration: 'bars', rating: 'bars' }

// Returns the card with the numbers that a lookup of the AI returned.
export const sourceCard = ({ metrics, group = '', filters = {} }) => {
  const type = GROUP_TYPES[group] ?? (group ? 'table' : 'numbers')
  return newCard({ type, group, filters, metrics: GROUP_TYPES[group] ? metrics.slice(0, 1) : metrics, wide: true })
}

// Describes a lookup of the AI in one line.
export const useSourceText = (t) => {
  const { breakdownLabel } = useBreakdowns()
  return ({ tool, metrics = [], group, count = 0 }) => {
    const names = metrics.map((metric) => t(metricLabel(metric))).join(', ')
    if (tool === 'read_conversations') return t('report.ask.read', { count: formatNumber(count) }, count)
    if (tool === 'list_conversations') return t('report.ask.listed', { metric: names, count: formatNumber(count) }, count)
    if (tool === 'get_live_desk') return t('globals.terms.rightNow')
    if (tool === 'get_help_center') return t('globals.terms.helpCenter')
    return group ? t('report.metricByGroup', { metric: names, group: breakdownLabel(group).toLowerCase() }) : names
  }
}
