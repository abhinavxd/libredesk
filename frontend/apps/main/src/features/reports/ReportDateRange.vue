<template>
  <Popover v-model:open="open">
    <PopoverTrigger as-child>
      <Button type="button" variant="outline" class="max-w-full">
        <CalendarIcon aria-hidden="true" />
        <span class="truncate">
          <template v-if="state.range !== 'custom'">{{ $t(rangeLabel(state.range)) }}: </template>
          <span class="font-normal text-muted-foreground">{{ formatDates(dates.from, dates.to) }}</span>
        </span>
      </Button>
    </PopoverTrigger>
    <PopoverContent align="start" class="w-auto max-w-[calc(100vw-2rem)] p-0">
      <div class="flex flex-col sm:flex-row">
        <div class="grid grid-cols-2 gap-1 border-b border-border p-2 sm:flex sm:w-40 sm:flex-col sm:border-b-0 sm:border-r">
          <Button
            v-for="range in RANGES"
            :key="range"
            type="button"
            size="sm"
            :variant="state.range === range ? 'secondary' : 'ghost'"
            class="justify-start"
            :aria-pressed="state.range === range"
            @click="pickRange(range)"
          >
            {{ $t(rangeLabel(range)) }}
          </Button>
        </div>
        <RangeCalendar
          :model-value="draft || selected"
          :max-value="parseDate(format(store.today(), 'yyyy-MM-dd'))"
          :number-of-months="isMobile ? 1 : 2"
          :week-starts-on="1"
          @update:model-value="pickDates"
        />
      </div>
      <div class="flex items-center gap-2 border-t border-border px-4 py-3">
        <Switch id="report-compare" v-model:checked="state.compare" />
        <Label for="report-compare" class="font-normal">{{ $t('report.compare') }}</Label>
      </div>
    </PopoverContent>
  </Popover>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { storeToRefs } from 'pinia'
import { parseDate } from '@internationalized/date'
import { format } from 'date-fns'
import { Calendar as CalendarIcon } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Label } from '@shared-ui/components/ui/label'
import { Popover, PopoverContent, PopoverTrigger } from '@shared-ui/components/ui/popover'
import { RangeCalendar } from '@shared-ui/components/ui/range-calendar'
import { Switch } from '@shared-ui/components/ui/switch'
import { useIsMobile } from '@shared-ui/composables/useIsMobile'
import { RANGES, useReportFiltersStore } from '@main/stores/reportFilters'
import { formatDates, rangeLabel } from './format'

const store = useReportFiltersStore()
const { state } = store
const { dates } = storeToRefs(store)
const isMobile = useIsMobile()

const open = ref(false)
const draft = ref(null)

const selected = computed(() => ({ start: parseDate(dates.value.from), end: parseDate(dates.value.to) }))

watch(open, () => (draft.value = null))

const pickRange = (range) => {
  state.range = range
  open.value = false
}

const pickDates = (value) => {
  draft.value = value
  if (!value?.start || !value?.end) return
  Object.assign(state, { range: 'custom', from: value.start.toString(), to: value.end.toString() })
  open.value = false
}
</script>
