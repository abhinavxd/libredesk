import { ChartBar, ChartLine, Grid3x3, Hash, List, Table2 } from 'lucide-vue-next'
import { METRICS } from './metrics'

// limit is how many metrics the card can show.
export const CARD_TYPES = {
  numbers: { icon: Hash, limit: 12 },
  line: { icon: ChartLine, limit: 2 },
  bars: { icon: ChartBar, limit: 1 },
  table: { icon: Table2, limit: 12 },
  heatmap: { icon: Grid3x3, limit: 1 },
  list: { icon: List, limit: 1 }
}
export const MAX_CARDS = 24

const ROW_GROUPS = ['agent', 'team', 'inbox', 'channel', 'priority', 'tag', 'started_by', 'contact', 'sla_policy', 'sla_target']
export const CARD_GROUPS = {
  bars: [...ROW_GROUPS, 'duration', 'rating'],
  table: ROW_GROUPS,
  heatmap: ['hour_of_week', 'hour_asked']
}

const REPLY_TIMES = ['first_response_time', 'response_time', 'agent_response_time']
// Some groups exist only for the metrics that record them.
const GROUP_METRICS = {
  duration: [...REPLY_TIMES, 'assignment_time', 'resolution_time', 'full_resolution_time', 'active_resolution_time', 'agent_resolution_time', 'unresolved'],
  rating: ['csat_ratings'],
  sla_policy: ['sla_rate', 'sla_missed'],
  sla_target: ['sla_rate', 'sla_missed'],
  hour_asked: REPLY_TIMES
}
const AGENT_ONLY = ['online_time', 'replies_per_hour', 'resolved_per_hour']

export const needsGroup = (type) => Boolean(CARD_GROUPS[type])

// Returns the metrics a card can show with its type and group.
export const cardMetrics = ({ type, group }) =>
  Object.keys(METRICS).filter((name) => {
    if (GROUP_METRICS[group]) return GROUP_METRICS[group].includes(name)
    if (type === 'numbers') return true
    if (type === 'list') return METRICS[name].list !== 'none'
    if (type === 'line') return !METRICS[name].now && !AGENT_ONLY.includes(name)
    if (type === 'heatmap') return !METRICS[name].now && !AGENT_ONLY.includes(name) && name !== 'backlog'
    return group === 'agent' || !AGENT_ONLY.includes(name)
  })

// Returns the card with the group and metrics its type allows, so every choice in the editor can be drawn.
export const fitCard = (card) => {
  const { type } = card
  const isAttribute = needsGroup(type) && type !== 'heatmap' && card.group?.startsWith('attribute:')
  const group = isAttribute || CARD_GROUPS[type]?.includes(card.group) ? card.group : (CARD_GROUPS[type]?.[0] ?? '')
  const allowed = cardMetrics({ type, group })
  let metrics = card.metrics.filter((name) => allowed.includes(name))
  if (!metrics.length) metrics = [allowed[0]]
  // Two lines share one axis, so they need the same unit.
  if (type === 'line') metrics = metrics.filter((name) => METRICS[name].kind === METRICS[metrics[0]].kind)
  return { ...card, group, metrics: metrics.slice(0, CARD_TYPES[type].limit) }
}

export const newCard = (card = {}) => ({ title: '', type: 'numbers', metrics: ['created'], group: '', wide: false, filters: {}, ...card })

const TIMES = ['assignment_time', 'first_response_time', 'response_time', 'agent_response_time', 'resolution_time', 'full_resolution_time', 'active_resolution_time', 'agent_resolution_time']

// The metrics on each report page.
export const PAGE_METRICS = {
  overview: {
    now: ['open', 'waiting', 'unassigned', 'overdue'],
    numbers: ['created', 'resolved', 'backlog', 'first_response_time', 'resolution_time', 'one_reply_rate', 'sla_rate', 'csat_score'],
    teams: ['created', 'resolved', 'backlog', 'first_response_time', 'resolution_time', 'sla_rate', 'csat_score']
  },
  conversations: {
    numbers: ['created', 'resolved', 'backlog', 'messages_received', 'reopen_rate', 'one_reply_rate'],
    groups: ['created', 'resolved', 'backlog', 'reopen_rate', 'one_reply_rate', 'csat_score']
  },
  responseTimes: {
    times: TIMES,
    numbers: [...TIMES, 'one_reply_rate'],
    groups: ['replies', 'assignment_time', 'first_response_time', 'response_time', 'agent_response_time', 'resolution_time', 'agent_resolution_time']
  },
  sla: { numbers: ['sla_rate', 'sla_missed'] },
  csat: { numbers: ['csat_score', 'csat_ratings', 'csat_response_rate'] },
  agents: {
    // The time since assignment leaves out the wait before the agent had the conversation.
    results: ['resolved', 'first_response_time', 'response_time', 'agent_response_time', 'agent_resolution_time', 'reopen_rate', 'sla_rate', 'csat_score'],
    workload: ['assigned', 'transfers', 'replies', 'assignment_time', 'backlog', 'online_time', 'replies_per_hour', 'resolved_per_hour']
  },
  teams: {
    results: ['resolved', 'first_response_time', 'response_time', 'resolution_time', 'reopen_rate', 'sla_rate', 'csat_score'],
    workload: ['created', 'assigned', 'transfers', 'replies', 'assignment_time', 'backlog']
  },
  aiAssistant: { numbers: ['ai_conversations', 'ai_resolution_rate', 'ai_handoff_rate', 'ai_csat_score'] }
}

const numbers = (metrics, title = '') => newCard({ title, metrics, wide: true })
const line = (metrics, title = '', wide = false) => newCard({ title, type: 'line', metrics, wide })
const spread = (metric, group, title) => newCard({ title, type: 'bars', metrics: [metric], group })
const table = (metrics, group, title) => newCard({ title, type: 'table', metrics, group, wide: true })
const heatmap = (metric, group, title) => newCard({ title, type: 'heatmap', metrics: [metric], group, wide: true })
const list = (metric, title) => newCard({ title, type: 'list', metrics: [metric], wide: true })

// The cards of each report page, which a report saved from that page starts with.
export const PAGE_CARDS = {
  overview: (t) => [
    numbers(PAGE_METRICS.overview.now, t('globals.terms.rightNow')),
    numbers(PAGE_METRICS.overview.numbers),
    line(['created', 'resolved'], t('report.newAndResolved')),
    line(['backlog']),
    heatmap('created', 'hour_of_week', t('report.busiestTimes')),
    table(PAGE_METRICS.overview.teams, 'team', t('globals.terms.team', 2))
  ],
  conversations: (t, { group = 'tag', hourMetric = 'created' } = {}) => [
    numbers(PAGE_METRICS.conversations.numbers),
    line(['created', 'resolved'], t('report.newAndResolved'), true),
    table(PAGE_METRICS.conversations.groups, group, t('report.whatCustomersAsk')),
    heatmap(hourMetric, 'hour_of_week', t('report.busiestTimes'))
  ],
  responseTimes: (t, { group = 'team', metric = 'first_response_time' } = {}) => [
    numbers(PAGE_METRICS.responseTimes.numbers),
    line([metric], '', true),
    spread('first_response_time', 'duration', t('report.firstResponseSpread')),
    spread('resolution_time', 'duration', t('report.resolutionSpread')),
    heatmap('first_response_time', 'hour_asked', t('report.slowestTimes')),
    table(PAGE_METRICS.responseTimes.groups, group, t('globals.terms.breakdown'))
  ],
  sla: (t, { group = 'team' } = {}) => [
    numbers(PAGE_METRICS.sla.numbers),
    line(['sla_rate'], '', true),
    table(PAGE_METRICS.sla.numbers, 'sla_target', t('report.byTarget')),
    table(PAGE_METRICS.sla.numbers, group, t('globals.terms.breakdown')),
    heatmap('sla_missed', 'hour_of_week', t('report.missedTimes')),
    list('sla_missed', t('report.latestMissed'))
  ],
  csat: (t, { group = 'agent' } = {}) => [
    numbers(PAGE_METRICS.csat.numbers),
    line(['csat_score']),
    spread('csat_ratings', 'rating', t('globals.terms.rating', 2)),
    table(PAGE_METRICS.csat.numbers, group, t('globals.terms.breakdown')),
    list('csat_score', t('report.lowestRatings'))
  ],
  agents: (t) => [
    table(PAGE_METRICS.agents.results, 'agent', t('globals.terms.result', 2)),
    table(PAGE_METRICS.agents.workload, 'agent', t('globals.terms.workload'))
  ],
  teams: (t) => [
    table(PAGE_METRICS.teams.results, 'team', t('globals.terms.result', 2)),
    table(PAGE_METRICS.teams.workload, 'team', t('globals.terms.workload'))
  ],
  aiAssistant: (t, { group = 'tag' } = {}) => [
    numbers(PAGE_METRICS.aiAssistant.numbers),
    line(['ai_conversations']),
    line(['ai_resolution_rate', 'ai_handoff_rate'], t('report.resolvedAndHandedOff')),
    table(PAGE_METRICS.aiAssistant.numbers, group, t('globals.terms.breakdown')),
    list('ai_handoff_rate', t('report.metric.ai_handoff_rate'))
  ]
}

export const VISIBILITY_LABELS = { user: 'globals.terms.onlyMe', team: 'globals.terms.team', all: 'globals.terms.everyone' }
