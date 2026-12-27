<template>
  <Sheet v-model:open="open">
    <SheetContent class="flex w-full flex-col gap-0 p-0 sm:max-w-xl">
      <SheetHeader class="space-y-1 border-b border-border p-5 pr-12 text-left">
        <SheetTitle>{{ title }}</SheetTitle>
        <SheetDescription>{{ description }}</SheetDescription>
      </SheetHeader>
      <div class="min-h-0 flex-1 overflow-y-auto p-5">
        <ConversationList v-if="request" ref="listRef" :request="request" :personal="personal" :live="live" />
      </div>
      <div v-if="listRef?.list?.total" class="flex items-center justify-between gap-3 border-t border-border px-5 py-4">
        <div class="text-sm text-muted-foreground">
          <p>{{ $t('globals.messages.conversationCount', { count: formatNumber(listRef.list.total) }, listRef.list.total) }}</p>
          <p v-if="listRef.list.total > MAX_EXPORT_ROWS">{{ $t('report.exportLimit', { count: formatNumber(MAX_EXPORT_ROWS) }) }}</p>
        </div>
        <Button as="a" variant="outline" size="sm" :href="exportURL" download>
          <Download aria-hidden="true" />
          {{ $t('globals.messages.exportCSV') }}
        </Button>
      </div>
    </SheetContent>
  </Sheet>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { format } from 'date-fns'
import { Download } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@shared-ui/components/ui/sheet'
import { useReportFiltersStore } from '@main/stores/reportFilters'
import ConversationList from './ConversationList.vue'
import { formatDates, formatNumber } from './format'
import { METRICS, metricLabel } from './metrics'

// The server's limit for one CSV file.
const MAX_EXPORT_ROWS = 100000
// These lists hold part of what the number counts, so the title names that part.
const TITLES = ['sla_rate', 'reopen_rate', 'csat_score', 'csat_response_rate', 'ai_csat_score']

const props = defineProps({
  request: { type: Object, default: null },
  // Names the period when the list covers only part of the request's dates.
  label: { type: String, default: '' },
  personal: { type: Boolean, default: false }
})
const open = defineModel('open', { type: Boolean, default: false })

const { t } = useI18n()
const { today } = useReportFiltersStore()
const listRef = ref(null)

const metric = computed(() => props.request?.metrics)
const live = computed(() => Boolean(METRICS[metric.value]?.now))
const title = computed(() => {
  if (!metric.value) return ''
  if (TITLES.includes(metric.value)) return t(`report.listTitle.${metric.value}`)
  // One conversation can hold several replies, so the title repeats the number that was opened.
  const events = METRICS[metric.value].kind === 'count' ? listRef.value?.list?.events : null
  return events ? `${t(metricLabel(metric.value))} (${formatNumber(events)})` : t(metricLabel(metric.value))
})
const description = computed(() => {
  if (!props.request) return ''
  const { from, to } = props.request
  if (live.value) return t('globals.terms.rightNow')
  if (metric.value !== 'backlog') return props.label || formatDates(from, to)
  if (!props.label && to >= format(today(), 'yyyy-MM-dd')) return t('globals.terms.rightNow')
  return t('report.atEndOf', { time: props.label || formatDates(to, to) })
})
const exportURL = computed(() => {
  const path = props.personal ? 'me/conversations' : 'conversations'
  return `/api/v1/reports/${path}?${new URLSearchParams({ ...props.request, format: 'csv' })}`
})
</script>
