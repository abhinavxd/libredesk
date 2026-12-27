<template>
  <TrendCard v-if="card.type === 'line'" :title="title" :hint="hint" :report="report" :metrics="card.metrics">
    <template v-if="$slots.actions" #actions><slot name="actions" /></template>
  </TrendCard>

  <BracketBars v-else-if="isBrackets" :title="title" :hint="hint" :report="report" :metric="metric" :group="card.group">
    <template v-if="$slots.actions" #actions><slot name="actions" /></template>
  </BracketBars>

  <GroupBars v-else-if="card.type === 'bars'" :title="title" :hint="hint" :report="report" :metric="metric" :group="card.group">
    <template v-if="$slots.actions" #actions><slot name="actions" /></template>
  </GroupBars>

  <HourHeatmap v-else-if="card.type === 'heatmap'" :title="title" :hint="hint" :report="report" :metric="metric" :group="card.group">
    <template v-if="$slots.actions" #actions><slot name="actions" /></template>
  </HourHeatmap>

  <BreakdownTable
    v-else-if="card.type === 'table'"
    :title="title"
    :hint="hint"
    :report="report"
    :group="card.group"
    :group-label="breakdownLabel(card.group)"
    :metrics="card.metrics"
    :row-link="rowLink"
  >
    <template v-if="$slots.actions" #actions><slot name="actions" /></template>
  </BreakdownTable>

  <ReportSection v-else-if="card.type === 'list'" :title="title" :hint="hint">
    <template v-if="$slots.actions" #actions><slot name="actions" /></template>
    <ConversationList :request="{ ...params, metrics: metric }" :page-size="10" :live="Boolean(METRICS[metric]?.now)" />
  </ReportSection>

  <section v-else class="min-w-0 space-y-3">
    <div v-if="card.title || hint || $slots.actions" class="flex min-h-8 flex-wrap items-center gap-x-1 gap-y-2">
      <h2 v-if="card.title" class="ui-heading">{{ card.title }}</h2>
      <HelpTooltip v-if="hint" :text="hint" :label="title" />
      <div v-if="$slots.actions" class="ml-auto"><slot name="actions" /></div>
    </div>
    <div class="grid gap-3" :class="numberColumns">
      <MetricCard v-for="name in card.metrics" :key="name" :metric="name" :report="report" :sparkline="hasSparklines" />
    </div>
  </section>
</template>

<script setup>
import { computed, provide, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '@main/api'
import HelpTooltip from '@main/components/HelpTooltip.vue'
import { useReportFiltersStore } from '@main/stores/reportFilters'
import BracketBars from './BracketBars.vue'
import BreakdownTable from './BreakdownTable.vue'
import ConversationList from './ConversationList.vue'
import GroupBars from './GroupBars.vue'
import HourHeatmap from './HourHeatmap.vue'
import MetricCard from './MetricCard.vue'
import ReportSection from './ReportSection.vue'
import TrendCard from './TrendCard.vue'
import { needsGroup } from './cards'
import { DRILLDOWN_KEY, useDrilldown } from './drilldown'
import { teamLink, useBreakdowns } from './groups'
import { METRICS, metricHint, metricLabel } from './metrics'
import { OPTIONS_KEY } from './options'
import { useReport } from './useReport'

const props = defineProps({
  card: { type: Object, required: true },
  // Uses only the card's own filters, for a card that is not part of a report page.
  standalone: { type: Boolean, default: false }
})

const { t } = useI18n()
const store = useReportFiltersStore()
const { breakdownLabel } = useBreakdowns()
const open = useDrilldown()

const metric = computed(() => props.card.metrics[0])
const isBrackets = computed(() => ['duration', 'rating'].includes(props.card.group))
const filters = computed(() => ({ ...(props.standalone ? {} : store.query), ...props.card.filters }))
const params = computed(() => store.paramsFor(filters.value))

const title = computed(() => {
  const { title: own, metrics, group, type } = props.card
  if (own) return own
  const names = metrics.map((name) => t(metricLabel(name))).join(', ')
  if (!needsGroup(type) || type === 'heatmap' || isBrackets.value) return names
  return t('report.metricByGroup', { metric: names, group: breakdownLabel(group).toLowerCase() })
})
const hint = computed(() => {
  const { metrics, type, filters: own } = props.card
  const parts = type !== 'numbers' && metrics.length === 1 ? [t(metricHint(metrics[0]))] : []
  if (!props.standalone && Object.keys(own ?? {}).length) parts.push(t('report.cardHasFilters'))
  return parts.join(' ')
})
// Cards in one row keep the same layout, so a live number leaves the space of the line empty.
const hasSparklines = computed(() => props.card.metrics.some((name) => !METRICS[name].now))
const numberColumns = computed(() => {
  const count = props.card.metrics.length
  if (!props.card.wide) return count === 1 ? 'grid-cols-1' : 'grid-cols-2'
  if (count === 3) return 'grid-cols-1 sm:grid-cols-3'
  return count % 3 === 0 && count % 4 !== 0 ? 'grid-cols-2 xl:grid-cols-3' : 'grid-cols-2 xl:grid-cols-4'
})

provide(OPTIONS_KEY, reactive({
  statistic: computed(() => filters.value.statistic ?? 'median'),
  businessHours: computed(() => filters.value.business_hours === '1')
}))
provide(DRILLDOWN_KEY, (extra, period) => open({ ...params.value, ...extra }, period))

const report = useReport(api.getReportMetrics, () => {
  if (props.card.type === 'list') return null
  const { metrics, group } = props.card
  return { ...params.value, metrics: metrics.join(','), ...(group && { group }) }
}, { live: props.card.metrics.every((name) => METRICS[name].now) })

const rowLink = (row) => {
  if (props.standalone) return null
  if (props.card.group === 'agent' && row.type === 'agent') return { name: 'reports-agent', params: { id: row.id } }
  return props.card.group === 'team' ? teamLink(filters.value, row) : null
}
</script>
