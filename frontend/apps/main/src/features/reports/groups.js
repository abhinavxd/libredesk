import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useCustomAttributeStore } from '@main/stores/customAttributes'
import { useUserStore } from '@main/stores/user'
import { METRICS, metricLabel } from './metrics'

export const CHANNEL_LABELS = {
  email: 'globals.terms.email',
  livechat: 'globals.terms.liveChat',
  whatsapp: 'globals.terms.whatsapp'
}
const ATTRIBUTE = 'attribute:'
const STARTERS = { customer: 'globals.terms.contact', agent: 'globals.terms.agent' }
const SLA_TARGETS = ['first_response', 'next_response', 'resolution']

// Returns the row's name. Conversations without a value for the group share the ID 0, or an empty one for custom attributes.
export const groupName = (t, group, row) => {
  if (group.startsWith(ATTRIBUTE)) return row.id || t('globals.terms.none')
  if (group === 'channel' && CHANNEL_LABELS[row.id]) return t(CHANNEL_LABELS[row.id])
  if (group === 'sla_target' && SLA_TARGETS.includes(row.id)) return t(`report.slaTarget.${row.id}`)
  if (group === 'started_by' && STARTERS[row.id]) return t(STARTERS[row.id])
  if (row.id !== '0' && group === 'team' && !row.name) return t('report.deletedTeam', { id: row.id })
  if (row.id !== '0') return row.name || row.id
  if (group === 'agent' || group === 'team') return t('globals.terms.unassigned')
  return t('globals.terms.none')
}

export const metricColumns = (metrics, t) =>
  metrics.map((metric) => ({ metric, kind: METRICS[metric].kind, label: t(metricLabel(metric)) }))

// Opens the agents report for the team, keeping the other filters.
export const teamLink = (store, row) =>
  row.id === '0' ? null : { name: 'reports-agents', query: { ...store.query, teams: row.id } }

export const FILTER_LABELS = {
  teams: 'globals.terms.team',
  agents: 'globals.terms.agent',
  inboxes: 'globals.terms.inbox',
  channels: 'globals.terms.channel',
  tags: 'globals.terms.tag',
  priorities: 'globals.terms.priority',
  words: 'report.words'
}

const GROUP_LABELS = {
  agent: 'globals.terms.agent',
  team: 'globals.terms.team',
  inbox: 'globals.terms.inbox',
  channel: 'globals.terms.channel',
  priority: 'globals.terms.priority',
  tag: 'globals.terms.tag',
  sla_policy: 'globals.terms.slaPolicy',
  sla_target: 'report.target',
  started_by: 'report.startedBy',
  contact: 'globals.terms.contact',
  duration: 'report.timeBracket',
  rating: 'globals.terms.rating',
  hour_of_week: 'report.hourOfWeek',
  hour_asked: 'report.hourAsked'
}

// Names every breakdown. Custom attributes need a fixed set of values, since free text, numbers and dates rarely repeat.
export const useBreakdowns = () => {
  const { t } = useI18n()
  const attributes = useCustomAttributeStore()
  const { can } = useUserStore()
  onMounted(attributes.fetchCustomAttributes)

  const attributeOptions = computed(() =>
    attributes.conversationAttributeOptions
      .filter((attribute) => ['list', 'checkbox'].includes(attribute.data_type))
      .map((attribute) => ({ value: ATTRIBUTE + attribute.key, label: attribute.label }))
  )
  const breakdownLabel = (group) => {
    if (GROUP_LABELS[group]) return t(GROUP_LABELS[group])
    return attributes.conversationAttributeOptions.find(({ key }) => ATTRIBUTE + key === group)?.label ?? group.replace(ATTRIBUTE, '')
  }
  // Contacts are named only for people who may read every contact.
  const breakdownOptions = (groups) => [
    ...groups
      .filter((group) => group !== 'contact' || can('contacts:read_all'))
      .map((value) => ({ value, label: t(GROUP_LABELS[value]) })),
    ...attributeOptions.value
  ]
  return { breakdownLabel, breakdownOptions }
}

// Holds a page's choice of breakdown, starting with the first group.
export const useGroupOptions = (groups) => {
  const { t } = useI18n()
  const group = ref(groups[0])
  const groupOptions = computed(() => groups.map((value) => ({ value, label: t(GROUP_LABELS[value]) })))
  const groupLabel = computed(() => t(GROUP_LABELS[group.value]))
  return { group, groupOptions, groupLabel }
}
