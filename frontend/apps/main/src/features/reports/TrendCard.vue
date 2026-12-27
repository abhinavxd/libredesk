<template>
  <ReportCard :title="title" :hint="hint" :report="report" :empty="isEmpty" height="min-h-64">
    <template #actions>
      <slot name="actions" />
      <ul v-if="lines.length > 1 && !showTable" class="flex flex-wrap items-center gap-x-3 gap-y-1">
        <li v-for="line in lines" :key="line.key" class="flex items-center gap-1.5 text-xs text-muted-foreground">
          <span
            class="w-4 shrink-0 border-t-2"
            :style="{ borderTopColor: line.color, borderTopStyle: line.dashed ? 'dashed' : 'solid' }"
            aria-hidden="true"
          />
          {{ line.label }}
        </li>
      </ul>
      <Button
        type="button"
        variant="ghost"
        size="icon"
        class="size-7 text-muted-foreground"
        :aria-label="showTable ? $t('globals.messages.showChart') : $t('globals.messages.showTable')"
        :title="showTable ? $t('globals.messages.showChart') : $t('globals.messages.showTable')"
        @click="showTable = !showTable"
      >
        <component :is="showTable ? ChartLine : Table2" aria-hidden="true" />
      </Button>
    </template>

    <div v-if="showTable" class="h-64 overflow-auto">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead scope="col">{{ $t('globals.terms.date') }}</TableHead>
            <TableHead v-for="line in lines" :key="line.key" scope="col" class="text-right">{{ line.label }}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="(row, i) in rows" :key="i">
            <TableCell>{{ labels[i] || '-' }}</TableCell>
            <TableCell v-for="line in lines" :key="line.key" class="text-right tabular-nums">
              <Button
                v-if="line.key !== 'previous' && hasList(line.key, line.series[i])"
                type="button"
                variant="link"
                class="h-auto p-0 font-normal text-foreground no-underline can-hover:hover:underline"
                :aria-label="$t('report.viewConversations', { metric: `${line.label}, ${labels[i]}`, value: write(row[line.key]) })"
                @click="openBucket(line.key, i)"
              >
                {{ write(row[line.key]) }}
              </Button>
              <template v-else>{{ write(row[line.key]) }}</template>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
    <div v-else class="h-64 cursor-pointer" @click="openNearest">
      <VisXYContainer
        :data="rows"
        :height="256"
        :margin="{ top: 8, right: 12, bottom: 4, left: 4 }"
        :y-domain="[ticks[0], ticks.at(-1)]"
        :aria-label="title"
      >
        <VisArea
          v-if="kind === 'count'"
          :x="areaX"
          :y="(d) => d[lines[0].key]"
          :color="lines[0].color"
          :opacity="0.08"
          :duration="duration"
          :curve-type="CurveType.Linear"
        />
        <VisLine
          v-for="line in drawn"
          :key="line.key"
          :x="x"
          :y="(d) => d[line.key]"
          :color="line.color"
          :line-width="line.dashed ? 1.5 : 2"
          :line-dash-array="line.dashed ? [5, 4] : undefined"
          :interpolate-missing-data="true"
          :duration="duration"
          :curve-type="CurveType.Linear"
        />
        <VisScatter
          v-for="line in drawn"
          :key="`${line.key}-points`"
          :x="x"
          :y="(d, i) => (isAlone(line.key, i) ? d[line.key] : undefined)"
          :color="line.color"
          :size="7"
          :duration="duration"
        />
        <VisAxis type="x" :duration="duration" :tick-values="xTicks" :tick-format="(i) => labels[i]" :grid-line="false" :tick-line="false" :domain-line="false" tick-text-color="hsl(var(--vis-text-color))" />
        <VisAxis type="y" :duration="duration" :tick-values="ticks" :tick-format="writeAxis" :tick-line="false" :domain-line="false" tick-text-color="hsl(var(--vis-text-color))" :attributes="{ [Axis.selectors.grid]: { class: 'text-muted' } }" />
        <VisCrosshair v-bind="crosshair" />
        <VisTooltip />
      </VisXYContainer>
    </div>
  </ReportCard>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { usePreferredReducedMotion } from '@vueuse/core'
import { Axis, Crosshair, CurveType } from '@unovis/ts'
import { VisArea, VisAxis, VisCrosshair, VisLine, VisScatter, VisTooltip, VisXYContainer } from '@unovis/vue'
import { ChartLine, Table2 } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@shared-ui/components/ui/table'
import { useIsMobile } from '@shared-ui/composables/useIsMobile'
import ReportCard from './ReportCard.vue'
import { useDrilldown } from './drilldown'
import { axisTicks, bucketLabel, formatBucket, formatMetric, statValue } from './format'
import { COLORS, METRICS, hasList, metricLabel } from './metrics'
import { useReportOptions } from './options'

const props = defineProps({
  title: { type: String, required: true },
  hint: { type: String, default: '' },
  report: { type: Object, required: true },
  // One metric is drawn against the previous period, and two metrics of the same kind against each other.
  metrics: { type: Array, required: true }
})

const { t } = useI18n()
const state = useReportOptions()
const open = useDrilldown()
const isMobile = useIsMobile()
const showTable = ref(false)
const reducedMotion = usePreferredReducedMotion()
const duration = computed(() => (reducedMotion.value === 'reduce' ? 0 : 200))
const hovered = ref(null)

const kind = computed(() => METRICS[props.metrics[0]].kind)
const data = computed(() => props.report.data.value)

const lines = computed(() => {
  const out = props.metrics.map((metric, i) => ({
    key: metric,
    label: t(metricLabel(metric)),
    color: i ? COLORS.secondary : COLORS.primary,
    series: data.value?.metrics[metric]?.series ?? []
  }))
  const previous = data.value?.metrics[props.metrics[0]]?.previous_series
  if (props.metrics.length === 1 && previous?.length) {
    out.push({ key: 'previous', label: t('globals.terms.previousPeriod'), color: COLORS.previous, dashed: true, series: previous })
  }
  return out
})
// The previous period can touch one more week or month, which gets a row without a date.
const labels = computed(() =>
  Array.from({ length: Math.max(...lines.value.map((line) => line.series.length)) }, (_, i) => {
    const bucket = data.value.buckets[i]
    return bucket ? formatBucket(bucket, data.value.bucket) : ''
  })
)
// The current period is drawn last so it sits on top.
const drawn = computed(() => [...lines.value].reverse())

const rows = computed(() =>
  labels.value.map((_, i) =>
    Object.fromEntries(
      lines.value.map((line) => [line.key, statValue(kind.value, line.series[i], state.statistic) ?? undefined])
    )
  )
)
const values = computed(() => rows.value.flatMap((row) => Object.values(row)).filter((value) => value !== undefined))
// A rate or a time of 0 is a result, and a count of 0 means nothing happened.
const isEmpty = computed(() => !values.value.some((value) => value > 0) && !(['rate', 'duration'].includes(kind.value) && values.value.length))
const ticks = computed(() => axisTicks(kind.value, Math.max(0, ...values.value)))
const xTicks = computed(() => {
  const step = Math.max(1, Math.ceil(labels.value.length / (isMobile.value ? 4 : 8)))
  return labels.value.map((_, i) => i).filter((i) => i % step === 0)
})

const x = (_, i) => i
// The area counts a missing value as 0, so rows after the end of its line stay at the last point.
const areaX = (_, i) => Math.min(i, lines.value[0].series.length - 1)
const write = (value) => formatMetric(kind.value, value ?? null, { businessHours: state.businessHours })
const writeAxis = (value) => write(value)
// A value with nothing on either side has no line to show it, so it gets a dot.
const isAlone = (key, i) =>
  rows.value[i]?.[key] !== undefined && rows.value[i - 1]?.[key] === undefined && rows.value[i + 1]?.[key] === undefined

const tooltip = (point) => {
  const index = rows.value.indexOf(point)
  const box = document.createElement('div')
  box.className = 'rounded-md border border-border bg-popover px-3 py-2 text-xs text-popover-foreground shadow-md'
  const heading = document.createElement('p')
  heading.className = 'mb-1 font-medium'
  heading.textContent = labels.value[index] ?? ''
  box.append(heading)
  for (const line of lines.value) {
    const row = document.createElement('p')
    row.className = 'flex items-center gap-2'
    const key = document.createElement('span')
    key.className = 'w-3 border-t-2'
    key.style.borderTopColor = line.color
    if (line.dashed) key.style.borderTopStyle = 'dashed'
    const name = document.createElement('span')
    name.className = 'text-muted-foreground'
    name.textContent =
      line.key === 'previous' && data.value.previous_buckets?.[index]
        ? formatBucket(data.value.previous_buckets[index], data.value.bucket)
        : line.label
    const value = document.createElement('span')
    value.className = 'ml-auto pl-3 font-medium tabular-nums'
    value.textContent = write(point[line.key])
    row.append(key, name, value)
    box.append(row)
  }
  return box
}

// Passed as an object because the component ignores hyphenated prop names.
const crosshair = computed(() => ({
  template: tooltip,
  // The marker stays under the pointer.
  duration: 0,
  x,
  y: lines.value.map((line) => (row) => row[line.key]),
  color: lines.value.map((line) => line.color),
  onCrosshairMove: (_x, _row, index) => (hovered.value = index ?? null)
}))

const openBucket = (metric, index) => {
  if (index === null || !hasList(metric, data.value?.metrics[metric]?.series[index])) return
  open({ metrics: metric, at: data.value.buckets[index] }, bucketLabel(data.value, index))
}

// The crosshair marks each line with a circle in its color, and the one closest to the pointer names the line that was clicked.
const openNearest = (event) => {
  const distance = (circle) => {
    const { top, height } = circle.getBoundingClientRect()
    return Math.abs(top + height / 2 - event.clientY)
  }
  const [nearest] = [...event.currentTarget.querySelectorAll(`.${Crosshair.selectors.root} circle`)].sort((a, b) => distance(a) - distance(b))
  const line = lines.value.find(({ color }) => color === nearest?.style.fill)
  openBucket(props.metrics.includes(line?.key) ? line.key : props.metrics[0], hovered.value)
}
</script>
