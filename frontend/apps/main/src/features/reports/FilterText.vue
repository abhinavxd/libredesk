<template>
  <span>{{ text }}</span>
</template>

<script setup>
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useConversationStore } from '@main/stores/conversation'
import { useInboxStore } from '@main/stores/inbox'
import { useTagStore } from '@main/stores/tag'
import { useTeamStore } from '@main/stores/team'
import { useUsersStore } from '@main/stores/users'
import { formatDates, rangeLabel } from './format'
import { CHANNEL_LABELS, FILTER_LABELS } from './groups'

// Writes saved filters as text, such as the dates and the names of the chosen teams.
const props = defineProps({
  filters: { type: Object, required: true },
  dates: { type: Boolean, default: true }
})

const { t } = useI18n()
const users = useUsersStore()
const teams = useTeamStore()
const tags = useTagStore()
const inboxes = useInboxStore()
const conversations = useConversationStore()

const valuesOf = (name) => (props.filters[name] ?? '').split(',').filter(Boolean)

const names = {
  teams: { options: () => teams.options, load: teams.ensureTeamIDs },
  agents: { options: () => users.options, load: users.ensureUserIDs },
  tags: { options: () => tags.tagOptions, load: tags.ensureTagIDs },
  inboxes: { options: () => inboxes.options, load: () => inboxes.fetchInboxes() },
  priorities: { options: () => conversations.priorityOptions, load: () => conversations.fetchPriorities() },
  channels: { options: () => Object.keys(CHANNEL_LABELS).map((value) => ({ value, label: t(CHANNEL_LABELS[value]) })) },
  words: { options: () => [] }
}

const nameOf = (name, value) => {
  if (value === '0') return t('globals.terms.none')
  return names[name].options().find((option) => String(option.value) === value)?.label ?? value
}

const text = computed(() => {
  const { from, to, range } = props.filters
  const parts = []
  if (props.dates && from && to) parts.push(formatDates(from, to))
  else if (props.dates) parts.push(t(rangeLabel(range || 'last30')))
  for (const name of Object.keys(names)) {
    const values = valuesOf(name)
    if (values.length) parts.push(`${t(FILTER_LABELS[name])}: ${values.map((value) => nameOf(name, value)).join(', ')}`)
  }
  if (props.filters.business_hours === '1') parts.push(t('report.businessHoursOnly'))
  return parts.join(' · ')
})

watch(
  () => props.filters,
  () => {
    for (const [name, { load }] of Object.entries(names)) {
      const ids = valuesOf(name).filter((id) => id !== '0')
      if (ids.length) load?.(ids)
    }
  },
  { immediate: true }
)
</script>
