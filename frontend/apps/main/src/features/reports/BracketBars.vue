<template>
  <ReportCard :title="title" :hint="hint" :report="report" :empty="!total">
    <template v-if="$slots.actions" #actions><slot name="actions" /></template>
    <ul class="space-y-3">
      <li v-for="row in rows" :key="row.id" class="grid grid-cols-[7.5rem_1fr_auto] items-center gap-3 text-sm">
        <span class="text-muted-foreground">{{ row.label }}</span>
        <span class="h-2.5 rounded-sm bg-muted" aria-hidden="true">
          <span class="block h-full bg-primary transition-[clip-path] duration-200 ease-out motion-reduce:transition-none" :style="barStyle(row.count, largest)" />
        </span>
        <span class="w-24 text-right tabular-nums">
          <Button
            v-if="row.count"
            type="button"
            variant="link"
            class="h-auto p-0 font-medium text-foreground no-underline can-hover:hover:underline"
            :aria-label="$t('report.viewConversations', { metric: row.label, value: formatNumber(row.count) })"
            @click="open({ metrics: metric, group, group_id: row.id })"
          >
            {{ formatNumber(row.count) }}
          </Button>
          <span v-else class="font-medium">{{ formatNumber(row.count) }}</span>
          <span class="inline-block w-10 text-muted-foreground">{{ share(row.count) }}</span>
        </span>
      </li>
    </ul>
  </ReportCard>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@shared-ui/components/ui/button'
import ReportCard from './ReportCard.vue'
import { useDrilldown } from './drilldown'
import { barStyle, formatNumber, formatSpan } from './format'
import { METRICS } from './metrics'
import { useReportOptions } from './options'

const props = defineProps({
  title: { type: String, required: true },
  hint: { type: String, default: '' },
  report: { type: Object, required: true },
  metric: { type: String, required: true },
  // Splits by time brackets, or by rating.
  group: { type: String, default: 'duration' },
  getGroups: { type: Function, default: (data) => data?.groups }
})

const { t } = useI18n()
const open = useDrilldown()
const state = useReportOptions()

// How long a conversation has been unresolved is never counted in business hours.
const write = (limit) => formatSpan(limit, { businessHours: state.businessHours && !METRICS[props.metric].now })

const labels = computed(() => {
  if (props.group === 'rating') return [5, 4, 3, 2, 1].map((n) => [String(n), t('report.stars', { count: n }, n)])
  const limits = props.report.data.value?.brackets ?? []
  return [...limits, null].map((limit, i) => {
    if (i === 0) return ['0', t('report.under', { time: write(limit) })]
    if (limit === null) return [String(i), t('report.over', { time: write(limits[i - 1]) })]
    return [String(i), t('report.between', { from: write(limits[i - 1]), to: write(limit) })]
  })
})

const rows = computed(() => {
  const groups = props.getGroups(props.report.data.value) ?? []
  return labels.value.map(([id, label]) => {
    const stat = groups.find((group) => group.id === id)?.values[props.metric]
    return { id, label, count: stat?.count ?? stat?.value ?? 0 }
  })
})
const total = computed(() => rows.value.reduce((sum, row) => sum + row.count, 0))
const largest = computed(() => Math.max(1, ...rows.value.map((row) => row.count)))
const share = (count) => {
  const percent = (count / total.value) * 100
  return percent > 0 && percent < 1 ? '<1%' : `${Math.round(percent)}%`
}
</script>
