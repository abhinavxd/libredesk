<template>
  <div class="box flex min-w-0 flex-col gap-1 bg-card p-4">
    <div class="-mr-1.5 flex items-center justify-between gap-1">
      <h2 class="text-sm text-muted-foreground">{{ $t(metricLabel(metric)) }}</h2>
      <HelpTooltip :text="$t(metricHint(metric))" :label="$t(metricLabel(metric))" />
    </div>
    <p v-if="report.error.value" class="text-sm text-muted-foreground">{{ report.error.value }}</p>
    <!-- Numbers line up at the bottom of a row, whatever the length of the names above them. The delay keeps quick answers from flashing. -->
    <div v-else class="mt-auto space-y-1 tabular-nums transition-opacity duration-150" :class="{ 'opacity-50 delay-150': report.loading.value }">
      <Skeleton v-if="!report.data.value" class="h-8 w-24" />
      <div v-else class="flex flex-wrap items-baseline gap-x-2">
        <Button
          v-if="canOpen"
          type="button"
          variant="link"
          class="h-auto p-0 text-2xl font-semibold text-foreground no-underline can-hover:hover:underline"
          :aria-label="$t('report.viewConversations', { metric: $t(metricLabel(metric)), value: text })"
          @click="open({ metrics: metric })"
        >
          {{ text }}
        </Button>
        <span v-else class="text-2xl font-semibold">{{ text }}</span>
        <ChangeBadge
          :metric="metric"
          :current="result"
          :previous="result?.previous"
          :statistic="state.statistic"
        />
      </div>
      <p v-if="note || sparkline" class="min-h-4 truncate text-xs text-muted-foreground">{{ note }}</p>
      <TrendSparkline v-if="sparkline" :values="points" />
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@shared-ui/components/ui/button'
import { Skeleton } from '@shared-ui/components/ui/skeleton'
import HelpTooltip from '@main/components/HelpTooltip.vue'
import ChangeBadge from './ChangeBadge.vue'
import TrendSparkline from './TrendSparkline.vue'
import { useDrilldown } from './drilldown'
import { formatMetric, statValue } from './format'
import { METRICS, hasList, metricHint, metricLabel } from './metrics'
import { useReportOptions } from './options'

const props = defineProps({
  metric: { type: String, required: true },
  report: { type: Object, required: true },
  // The teammates' average, shown in place of the previous value.
  team: { type: Object, default: null },
  sparkline: { type: Boolean, default: true }
})

const { t } = useI18n()
const state = useReportOptions()
const open = useDrilldown()

const kind = computed(() => METRICS[props.metric].kind)
const result = computed(() => props.report.data.value?.metrics?.[props.metric])
const write = (stat) =>
  formatMetric(kind.value, statValue(kind.value, stat, state.statistic), { businessHours: state.businessHours })

const hasValue = (stat) => statValue(kind.value, stat, state.statistic) !== null

const text = computed(() => write(result.value))
const note = computed(() => {
  if (props.team) return t('report.teamAverage', { value: write(props.team) })
  const previous = result.value?.previous
  return hasValue(previous) ? t('report.previousValue', { value: write(previous) }) : ''
})
const canOpen = computed(() => hasList(props.metric, result.value))
const points = computed(() =>
  (result.value?.series ?? []).map((stat) => statValue(kind.value, stat, state.statistic))
)
</script>
