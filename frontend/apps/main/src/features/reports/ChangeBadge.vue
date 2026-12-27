<template>
  <span
    v-if="change"
    class="inline-flex items-center gap-0.5 whitespace-nowrap text-xs font-medium tabular-nums"
    :class="{ good: 'text-success', bad: 'text-destructive', neutral: 'text-muted-foreground' }[change.tone]"
  >
    <component :is="icons[change.direction]" class="size-3.5 shrink-0" aria-hidden="true" />
    <span class="sr-only">{{ $t(`report.change.${change.direction}`) }}</span>
    {{ change.unit === 'points' ? $t('report.points', { count: change.amount }) : `${change.amount}%` }}
  </span>
</template>

<script setup>
import { computed } from 'vue'
import { ArrowDown, ArrowRight, ArrowUp } from 'lucide-vue-next'
import { compareValues, statValue } from './format'
import { METRICS } from './metrics'

const props = defineProps({
  metric: { type: String, required: true },
  current: { type: Object, default: null },
  previous: { type: Object, default: null },
  statistic: { type: String, default: 'median' }
})

const icons = { up: ArrowUp, down: ArrowDown, flat: ArrowRight }

const change = computed(() => {
  const { kind, better } = METRICS[props.metric]
  return compareValues(
    kind,
    statValue(kind, props.current, props.statistic),
    statValue(kind, props.previous, props.statistic),
    better
  )
})
</script>
