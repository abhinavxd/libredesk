// better says which direction is an improvement. Metrics without it are neutral, such as how much work came in.
// A rate opens the conversations that matched it unless list says to open all of them or the ones that missed.
export const METRICS = {
  created: { kind: 'count' },
  messages_received: { kind: 'count' },
  replies: { kind: 'count' },
  resolved: { kind: 'count', better: 'up' },
  assigned: { kind: 'count' },
  transfers: { kind: 'count' },
  backlog: { kind: 'count', better: 'down' },
  first_response_time: { kind: 'duration', better: 'down' },
  response_time: { kind: 'duration', better: 'down' },
  agent_response_time: { kind: 'duration', better: 'down' },
  assignment_time: { kind: 'duration', better: 'down' },
  resolution_time: { kind: 'duration', better: 'down' },
  full_resolution_time: { kind: 'duration', better: 'down' },
  active_resolution_time: { kind: 'duration', better: 'down' },
  agent_resolution_time: { kind: 'duration', better: 'down' },
  // A sum over many days reads better in hours than in days of 24 hours.
  online_time: { kind: 'hours', list: 'none' },
  replies_per_hour: { kind: 'per_hour', better: 'up', list: 'none' },
  resolved_per_hour: { kind: 'per_hour', better: 'up', list: 'none' },
  reopen_rate: { kind: 'rate', better: 'down' },
  one_reply_rate: { kind: 'rate', better: 'up' },
  sla_rate: { kind: 'rate', better: 'up', list: 'missed' },
  sla_missed: { kind: 'count', better: 'down' },
  csat_ratings: { kind: 'count' },
  csat_score: { kind: 'rate', better: 'up', list: 'all' },
  csat_response_rate: { kind: 'rate', better: 'up' },
  ai_conversations: { kind: 'count' },
  ai_resolution_rate: { kind: 'rate', better: 'up' },
  ai_handoff_rate: { kind: 'rate', better: 'down' },
  ai_csat_score: { kind: 'rate', better: 'up', list: 'all' },

  // These describe the desk right now.
  open: { kind: 'count', now: true },
  waiting: { kind: 'count', now: true },
  longest_wait: { kind: 'duration', now: true },
  unassigned: { kind: 'count', now: true },
  overdue: { kind: 'count', now: true },
  due_soon: { kind: 'count', now: true },
  on_hold: { kind: 'count', now: true },
  unresolved: { kind: 'count', now: true }
}

export const COLORS = {
  primary: 'hsl(var(--primary))',
  secondary: 'hsl(var(--link))',
  previous: 'hsl(var(--foreground-lighter))'
}

// Reports whether the list behind a value has any conversations to open.
export const hasList = (metric, stat) => {
  const { kind, list } = METRICS[metric]
  if (!stat || list === 'none') return false
  if (kind !== 'rate') return (stat.count ?? stat.value) > 0
  if (list === 'all') return stat.count > 0
  return (list === 'missed' ? stat.count - stat.hits : stat.hits) > 0
}

export const metricLabel = (key) => `report.metric.${key}`
export const metricHint = (key) => `report.metricHint.${key}`
