<template>
  <ReportCard :title="title" :hint="hint" :report="report" :empty="!rows.length">
    <template v-if="$slots.actions" #actions><slot name="actions" /></template>
    <ul class="space-y-3">
      <li v-for="row in visible" :key="row.id" class="grid grid-cols-[minmax(5rem,10rem)_1fr_auto] items-center gap-3 text-sm">
        <span class="truncate text-muted-foreground" :title="row.label">{{ row.label }}</span>
        <span class="h-2.5 rounded-sm bg-muted" aria-hidden="true">
          <span class="block h-full bg-primary transition-[clip-path] duration-200 ease-out motion-reduce:transition-none" :style="barStyle(row.value, largest)" />
        </span>
        <span class="min-w-14 text-right tabular-nums">
          <Button
            v-if="hasList(metric, row.stat)"
            type="button"
            variant="link"
            class="h-auto p-0 font-medium text-foreground no-underline can-hover:hover:underline"
            :aria-label="$t('report.viewConversations', { metric: `${row.label}, ${$t(metricLabel(metric))}`, value: write(row.value) })"
            @click="open({ metrics: metric, group, group_id: row.id })"
          >
            {{ write(row.value) }}
          </Button>
          <span v-else class="font-medium">{{ write(row.value) }}</span>
        </span>
      </li>
    </ul>
    <Button v-if="rows.length > LIMIT" type="button" variant="ghost" size="sm" class="mt-3" @click="showAll = !showAll">
      {{ $t(showAll ? 'globals.messages.showLess' : 'globals.messages.showMore') }}
    </Button>
  </ReportCard>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@shared-ui/components/ui/button'
import ReportCard from './ReportCard.vue'
import { useDrilldown } from './drilldown'
import { barStyle, formatMetric, statValue } from './format'
import { groupName } from './groups'
import { METRICS, hasList, metricLabel } from './metrics'
import { useReportOptions } from './options'

const LIMIT = 10

const props = defineProps({
  title: { type: String, required: true },
  hint: { type: String, default: '' },
  report: { type: Object, required: true },
  metric: { type: String, required: true },
  group: { type: String, required: true }
})

const { t } = useI18n()
const state = useReportOptions()
const open = useDrilldown()
const showAll = ref(false)

const kind = computed(() => METRICS[props.metric].kind)
const rows = computed(() =>
  (props.report.data.value?.groups ?? [])
    .map((row) => {
      const stat = row.values[props.metric]
      return { id: row.id, label: groupName(t, props.group, row), stat, value: statValue(kind.value, stat, state.statistic) }
    })
    .filter((row) => row.value !== null)
    .sort((a, b) => b.value - a.value)
)
const visible = computed(() => (showAll.value ? rows.value : rows.value.slice(0, LIMIT)))
// Percentages share one scale, so a bar of 50% is half full.
const largest = computed(() => (kind.value === 'rate' ? 100 : Math.max(1e-9, ...rows.value.map((row) => row.value))))
const write = (value) => formatMetric(kind.value, value, { businessHours: state.businessHours })
</script>
