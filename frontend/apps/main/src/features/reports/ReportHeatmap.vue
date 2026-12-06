<template>
  <div class="box w-full p-5">
    <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
      <div class="flex items-center gap-2">
        <h3 class="ui-heading">{{ title }}</h3>
        <LiveBadge />
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <Select v-model="days">
          <SelectTrigger class="h-8 w-auto gap-2" :aria-label="$t('report.heatmap.period')">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem v-for="option in DAY_OPTIONS" :key="option" :value="String(option)">
              {{ $t('report.heatmap.lastDays', { days: option }) }}
            </SelectItem>
          </SelectContent>
        </Select>
        <Select v-model="inbox">
          <SelectTrigger class="h-8 w-auto max-w-48 gap-2" :aria-label="$t('globals.terms.inbox')">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{{ $t('report.heatmap.allInboxes') }}</SelectItem>
            <SelectItem v-for="option in inboxStore.options" :key="option.value" :value="option.value">
              {{ option.label }}
            </SelectItem>
          </SelectContent>
        </Select>
        <Button
          variant="outline"
          size="icon"
          class="size-8"
          :title="$t('report.heatmap.download')"
          :aria-label="$t('report.heatmap.download')"
          :disabled="!rows.length"
          @click="download"
        >
          <Download class="size-4" />
        </Button>
      </div>
    </div>

    <div class="overflow-x-auto" :class="{ 'opacity-50': loading }">
      <div class="heatmap-grid" role="grid" :aria-label="title">
        <template v-for="row in rows" :key="row.date">
          <div class="pr-2 text-right leading-tight" role="rowheader">
            <p class="text-xs font-semibold">{{ weekday(row.date) }}</p>
            <p class="text-[0.7rem] text-muted-foreground">{{ shortDate(row.date) }}</p>
          </div>
          <div
            v-for="(count, hour) in row.hours"
            :key="hour"
            role="gridcell"
            class="h-7 rounded-sm border border-border/60"
            :style="cellStyle(count)"
            :title="cellTitle(row.date, hour, count)"
          ></div>
        </template>
        <div></div>
        <div
          v-for="hour in HEATMAP_HOURS"
          :key="hour"
          class="pt-1 text-center text-[0.65rem] tabular-nums text-muted-foreground whitespace-nowrap"
          :class="{ 'invisible xl:visible': hour % 2 }"
        >
          <!-- Narrow columns fit a label every two hours; the cell titles still give the exact hour. -->
          {{ hourLabel(hour) }}
        </div>
      </div>
    </div>

    <div class="mt-3 flex items-center justify-end gap-1 text-xs text-muted-foreground">
      <span>{{ $t('report.heatmap.less') }}</span>
      <span
        v-for="(alpha, level) in HEATMAP_LEVELS"
        :key="level"
        class="size-3 rounded-sm border border-border/60"
        :style="levelStyle(alpha)"
      ></span>
      <span>{{ $t('report.heatmap.more') }}</span>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { format } from 'date-fns'
import { Download } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button/index.js'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue
} from '@shared-ui/components/ui/select'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { useInboxStore } from '@main/stores/inbox'
import api from '@main/api'
import LiveBadge from './LiveBadge.vue'
import {
  HEATMAP_HOURS,
  HEATMAP_LEVELS,
  heatmapCSV,
  heatmapLevel,
  heatmapRows,
  hourLabel,
  parseDay
} from './heatmap.js'

const props = defineProps({
  // 'conversations' (created) or 'resolutions'.
  metric: { type: String, required: true },
  title: { type: String, required: true },
  // Changes whenever the dashboard refreshes, so the heatmap refreshes with it.
  refreshKey: { type: Number, default: 0 }
})

const DAY_OPTIONS = [7, 14, 30]

const { t } = useI18n()
const emitter = useEmitter()
const inboxStore = useInboxStore()
const days = ref('7')
const inbox = ref('all')
const data = ref({ dates: [], cells: [] })
const loading = ref(false)

const rows = computed(() => heatmapRows(data.value))
const max = computed(() => Math.max(0, ...rows.value.flatMap((r) => r.hours)))

let request = 0
const fetchHeatmap = async () => {
  const current = ++request
  loading.value = true
  try {
    const resp = await api.getOverviewHeatmap({
      metric: props.metric,
      days: Number(days.value),
      inbox_id: inbox.value === 'all' ? 0 : Number(inbox.value)
    })
    if (current === request) data.value = resp.data.data || { dates: [], cells: [] }
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    if (current === request) loading.value = false
  }
}

const capitalize = (s) => s.charAt(0).toUpperCase() + s.slice(1)
const weekday = (date) => capitalize(format(parseDay(date), 'EEEE'))
const shortDate = (date) => format(parseDay(date), 'PP')

const levelStyle = (alpha) =>
  alpha ? { backgroundColor: `hsl(var(--primary) / ${alpha})` } : { backgroundColor: 'hsl(var(--muted) / 0.4)' }
const cellStyle = (count) => levelStyle(HEATMAP_LEVELS[heatmapLevel(count, max.value)])

const cellTitle = (date, hour, count) => {
  const key =
    props.metric === 'resolutions' ? 'report.heatmap.cellResolutions' : 'report.heatmap.cellConversations'
  const when = `${weekday(date)} ${shortDate(date)}, ${hourLabel(hour)}–${hourLabel((hour + 1) % 24)}`
  return `${t(key, { count }, count)} · ${when}`
}

const download = () => {
  const blob = new Blob([heatmapCSV(rows.value)], { type: 'text/csv;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  const dates = data.value.dates || []
  link.href = url
  link.download = `${props.metric}-${dates[0] || ''}-${dates[dates.length - 1] || ''}.csv`
  link.click()
  URL.revokeObjectURL(url)
}

watch([days, inbox], fetchHeatmap)
watch(() => props.refreshKey, fetchHeatmap)

onMounted(() => {
  inboxStore.fetchInboxes()
  fetchHeatmap()
})
</script>

<style scoped>
.heatmap-grid {
  display: grid;
  grid-template-columns: 6.5rem repeat(24, minmax(1.4rem, 1fr));
  gap: 0.25rem;
  min-width: 46rem;
}
</style>
