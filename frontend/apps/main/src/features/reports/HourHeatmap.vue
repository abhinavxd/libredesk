<template>
  <ReportCard :title="title" :hint="hint || $t('report.schedule.timezone', { timezone: settings.settings['app.timezone'] })" :report="report" :empty="values.every(isBlank)" height="min-h-[19rem]">
    <template v-if="$slots.actions" #actions><slot name="actions" /></template>
    <p v-if="peak" class="ui-description mb-3">
      {{ $t(peakLabel, { metric: $t(metricLabel(metric)), day: days[peak.day - 1], hour: hourLabel(peak.hour), value: write(peak.value) }) }}
    </p>
    <div ref="frame" class="relative">
      <div class="overflow-x-auto pb-1">
        <table class="w-full min-w-[440px] table-fixed border-separate border-spacing-0.5 text-xs" @pointerleave="shown = null" @focusout="shown = null">
          <thead>
            <tr>
              <th scope="col" class="w-12"><span class="sr-only">{{ $t('globals.terms.day') }}</span></th>
              <th v-for="hour in 24" :key="hour" scope="col" class="font-normal text-muted-foreground">
                <span :class="{ 'sr-only': (hour - 1) % 3 }">{{ hourLabel(hour - 1) }}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(day, i) in days" :key="day">
              <th scope="row" class="pr-2 text-left font-normal text-muted-foreground">{{ day }}</th>
              <td v-for="hour in 24" :key="hour" class="p-0" @pointerenter="show($event, i + 1, hour - 1)" @focusin="show($event, i + 1, hour - 1)">
                <button
                  type="button"
                  class="block h-7 w-full rounded-sm bg-muted transition-[background-color,transform] duration-150 ease-out focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none motion-safe:active:scale-95 motion-reduce:transition-none can-hover:hover:ring-2 can-hover:hover:ring-ring"
                  :style="shade(i + 1, hour - 1)"
                  :disabled="!hasList(metric, stats.get(key(i + 1, hour - 1)))"
                  :aria-label="`${day} ${hourLabel(hour - 1)}: ${write(valueAt(i + 1, hour - 1))}`"
                  @click="open({ metrics: metric, group, group_id: String(key(i + 1, hour - 1)) })"
                />
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p
        v-if="shown"
        class="pointer-events-none absolute z-10 flex gap-3 whitespace-nowrap rounded-md border border-border bg-popover px-3 py-2 text-xs text-popover-foreground shadow-md"
        :style="shown.style"
        aria-hidden="true"
      >
        <span class="text-muted-foreground">{{ days[shown.day - 1] }} {{ hourLabel(shown.hour) }}</span>
        <span class="font-medium tabular-nums">{{ write(valueAt(shown.day, shown.hour)) }}</span>
      </p>
    </div>
    <div class="mt-3 flex items-center justify-end gap-2 text-xs text-muted-foreground">
      <span>{{ write(0) }}</span>
      <span class="flex gap-0.5" aria-hidden="true">
        <span v-for="step in LEVELS" :key="step" class="size-3 rounded-sm" :style="fill(step)" />
      </span>
      <span>{{ write(largest) }}</span>
    </div>
  </ReportCard>
</template>

<script setup>
import { computed, ref } from 'vue'
import { addDays, format } from 'date-fns'
import { useAppSettingsStore } from '@main/stores/appSettings'
import ReportCard from './ReportCard.vue'
import { useDrilldown } from './drilldown'
import { formatMetric, statValue } from './format'
import { METRICS, hasList, metricLabel } from './metrics'
import { useReportOptions } from './options'

const LEVELS = [0.15, 0.35, 0.55, 0.75, 1]
// One slow reply would otherwise set the scale for the whole week.
const MIN_REPLIES = 3
const PEAKS = ['created', 'messages_received', 'first_response_time', 'sla_missed']

const props = defineProps({
  title: { type: String, required: true },
  hint: { type: String, default: '' },
  report: { type: Object, required: true },
  metric: { type: String, required: true },
  group: { type: String, default: 'hour_of_week' }
})

const state = useReportOptions()
const settings = useAppSettingsStore()
const open = useDrilldown()

// 5 January 2026 is a Monday.
const days = Array.from({ length: 7 }, (_, i) => format(addDays(new Date(2026, 0, 5), i), 'EEE'))
const hourLabel = (hour) => `${String(hour).padStart(2, '0')}:00`
const key = (day, hour) => day * 24 + hour

const kind = computed(() => METRICS[props.metric].kind)
const peakLabel = computed(() => `report.peak.${PEAKS.includes(props.metric) ? props.metric : 'other'}`)
const stats = computed(
  () =>
    new Map(
      (props.report.data.value?.groups ?? [])
        .filter((group) => kind.value !== 'duration' || group.values[props.metric]?.count >= MIN_REPLIES)
        .map((group) => [Number(group.id), group.values[props.metric]])
    )
)
const valueOf = (stat) => statValue(kind.value, stat, state.statistic) ?? (kind.value === 'count' ? 0 : null)
const valueAt = (day, hour) => valueOf(stats.value.get(key(day, hour)))
// An hour with nothing counted is blank, while a rate or time of 0 was measured.
const isBlank = (value) => value === null || (kind.value === 'count' && !value)
const values = computed(() => [...stats.value.values()].map(valueOf))
const largest = computed(() => Math.max(0, ...values.value))
const peak = computed(() => {
  const entry = largest.value && [...stats.value].find(([, stat]) => valueOf(stat) === largest.value)
  return entry ? { day: Math.floor(entry[0] / 24), hour: entry[0] % 24, value: largest.value } : null
})

const write = (value) => formatMetric(kind.value, value, { businessHours: state.businessHours })
const fill = (level) => ({ backgroundColor: `hsl(var(--primary) / ${level})` })
const shade = (day, hour) => {
  const value = valueAt(day, hour)
  if (isBlank(value)) return undefined
  return fill(LEVELS[Math.min(LEVELS.length - 1, Math.floor((value / (largest.value || 1)) * LEVELS.length))])
}

const frame = ref(null)
const shown = ref(null)
// Places the value above its cell. It leans towards the middle of the day, so the first and last hours stay inside the card.
const show = ({ currentTarget }, day, hour) => {
  const cell = currentTarget.getBoundingClientRect()
  const { left, top } = frame.value.getBoundingClientRect()
  shown.value = {
    day,
    hour,
    style: { left: `${cell.left + cell.width / 2 - left}px`, top: `${cell.top - top - 4}px`, transform: `translate(${(-hour / 23) * 100}%, -100%)` }
  }
}
</script>
