<template>
  <div class="space-y-3">
    <ReportState :report="report" :empty="!list?.results.length && !list?.hidden" height="min-h-80">
      <ul ref="rows" class="divide-y divide-border">
        <li v-for="row in list?.results" :key="row.uuid" class="scroll-mt-16 py-3 first:pt-0">
          <div class="flex items-start justify-between gap-4">
            <div class="min-w-0 space-y-0.5">
              <RouterLink
                :to="{ name: 'inbox-conversation', params: { uuid: row.uuid, type: 'assigned' } }"
                target="_blank"
                class="line-clamp-1 text-sm font-medium can-hover:hover:underline"
              >
                {{ row.subject || row.contact || `#${row.reference_number}` }}
              </RouterLink>
              <p class="line-clamp-1 text-xs text-muted-foreground">
                {{ [`#${row.reference_number}`, row.contact, row.inbox, row.agent || $t('globals.terms.unassigned')].filter(Boolean).join(' · ') }}
              </p>
            </div>
            <div class="shrink-0 text-right">
              <p v-if="list.unit === 'rating'" class="text-sm font-medium">{{ $t('report.ratingOutOf', { rating: row.value }) }}</p>
              <p v-else-if="list.unit === 'duration'" class="text-sm font-medium tabular-nums">
                {{ formatSpan(row.value, { businessHours: Boolean(request.business_hours) && !live }) }}
              </p>
              <Badge v-else variant="outline">{{ row.status }}</Badge>
              <p class="text-xs text-muted-foreground">{{ formatMoment(row.at, timeZone) }}</p>
            </div>
          </div>
          <p v-if="detailOf(row)" class="mt-1.5 text-sm [overflow-wrap:anywhere]">{{ detailOf(row) }}</p>
        </li>
      </ul>
    </ReportState>
    <p v-if="list?.hidden" class="text-xs text-muted-foreground">
      {{ $t('report.hiddenConversations', { count: formatNumber(list.hidden) }, list.hidden) }}
    </p>
    <div v-if="paged && list && list.total > list.per_page" class="flex items-center justify-between">
      <span class="text-xs text-muted-foreground">
        {{ $t('report.rowsOf', { from: formatNumber((page - 1) * list.per_page + 1), to: formatNumber(Math.min(page * list.per_page, list.total)), total: formatNumber(list.total) }) }}
      </span>
      <div class="flex gap-2">
        <Button type="button" variant="outline" size="sm" :disabled="page === 1 || report.loading.value" @click="turnPage(-1)">
          {{ $t('globals.messages.previousPage') }}
        </Button>
        <Button type="button" variant="outline" size="sm" :disabled="page * list.per_page >= list.total || report.loading.value" @click="turnPage(1)">
          {{ $t('globals.messages.nextPage') }}
        </Button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { storeToRefs } from 'pinia'
import { Badge } from '@shared-ui/components/ui/badge'
import { Button } from '@shared-ui/components/ui/button'
import api from '@main/api'
import { useReportFiltersStore } from '@main/stores/reportFilters'
import ReportState from './ReportState.vue'
import { formatMoment, formatNumber, formatSpan } from './format'
import { useReport } from './useReport'

const props = defineProps({
  request: { type: Object, required: true },
  personal: { type: Boolean, default: false },
  pageSize: { type: Number, default: 20 },
  paged: { type: Boolean, default: true },
  // Live lists measure waiting time by the clock.
  live: { type: Boolean, default: false }
})

const { t } = useI18n()
const { timeZone } = storeToRefs(useReportFiltersStore())
const page = ref(1)
const rows = ref(null)

watch(() => JSON.stringify(props.request), () => (page.value = 1), { flush: 'sync' })

const report = useReport(
  (params, options) =>
    props.personal ? api.getMyReportConversations(params, options) : api.getReportConversations(params, options),
  () => ({ ...props.request, page: page.value, page_size: props.pageSize }),
  { delay: 0 }
)
const list = computed(() => report.data.value)

// The buttons sit below the list, so a new page starts from its top.
const turnPage = (step) => {
  page.value += step
  rows.value?.firstElementChild?.scrollIntoView({ block: 'nearest' })
}

const detailOf = (row) => {
  if (list.value.unit === 'rating') return row.detail
  if (!row.detail) return ''
  return row.detail.split(',').map((target) => t(`report.slaTarget.${target}`)).join(', ')
}

defineExpose({ reload: report.reload, list })
</script>
