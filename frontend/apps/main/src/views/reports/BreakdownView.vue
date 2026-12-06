<template>
  <div class="overflow-y-auto">
    <div class="p-4 md:p-6 w-full md:w-[calc(100%-3rem)] space-y-4">
      <div class="flex flex-col gap-3 md:flex-row md:items-center md:justify-between">
        <Tabs :model-value="groupBy" @update:model-value="selectGroup">
          <TabsList>
            <TabsTrigger v-for="g in groups" :key="g.value" :value="g.value" :data-group="g.value">
              {{ $t(g.labelKey, 2) }}
            </TabsTrigger>
          </TabsList>
        </Tabs>
        <div class="flex flex-wrap items-center gap-1">
          <Button
            v-for="option in rangeOptions"
            :key="option"
            size="sm"
            :variant="range === option ? 'default' : 'outline'"
            :disabled="isLoading"
            @click="selectRange(option)"
          >
            {{ option === 0 ? $t('globals.terms.today') : $t('globals.messages.nDays', { days: option }) }}
          </Button>
          <Separator orientation="vertical" class="hidden sm:block h-6 mx-1" />
          <Button size="sm" variant="outline" as="a" :href="csvURL" data-testid="breakdown-csv">
            <Download class="h-4 w-4 mr-1" />
            {{ $t('report.heatmap.download') }}
          </Button>
        </div>
      </div>

      <div class="flex items-center gap-3">
        <Input
          v-model="search"
          :placeholder="$t('globals.terms.search')"
          :aria-label="$t('globals.terms.search')"
          class="max-w-xs h-8"
        />
        <label class="flex items-center gap-2 text-sm text-muted-foreground">
          <Checkbox :checked="hideInactive" data-testid="breakdown-hide-inactive" @update:checked="(v) => (hideInactive = !!v)" />
          {{ $t('report.breakdown.hideInactive') }}
        </label>
      </div>

      <div class="rounded-md border" :class="{ 'opacity-50 transition-opacity duration-300': isLoading }">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead
                v-for="col in columns"
                :key="col.key"
                :class="col.numeric ? 'text-right' : ''"
                :aria-sort="sortKey === col.key ? (sortDesc ? 'descending' : 'ascending') : 'none'"
              >
                <button
                  type="button"
                  class="inline-flex items-center gap-1 hover:text-foreground"
                  @click="sortBy(col.key)"
                >
                  {{ col.label }}
                  <ArrowDown v-if="sortKey === col.key && sortDesc" class="h-3 w-3" />
                  <ArrowUp v-else-if="sortKey === col.key" class="h-3 w-3" />
                </button>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-for="row in visibleRows" :key="row.id" :data-row-id="row.id">
              <TableCell class="font-medium">{{ rowName(row) }}</TableCell>
              <TableCell class="text-right tabular-nums">{{ row.conversations }}</TableCell>
              <TableCell class="text-right tabular-nums">{{ row.resolved }}</TableCell>
              <TableCell class="text-right tabular-nums">{{ row.open }}</TableCell>
              <TableCell class="text-right tabular-nums">{{ row.replies }}</TableCell>
              <TableCell class="text-right tabular-nums">{{ duration(row.avg_first_response_seconds) }}</TableCell>
              <TableCell class="text-right tabular-nums">{{ duration(row.avg_resolution_seconds) }}</TableCell>
              <TableCell class="text-right tabular-nums">
                {{ row.csat_responses ? `${row.csat_average.toFixed(1)} (${row.csat_responses})` : '–' }}
              </TableCell>
            </TableRow>
            <TableEmpty v-if="!isLoading && visibleRows.length === 0" :colspan="columns.length">
              {{ $t('report.breakdown.empty') }}
            </TableEmpty>
          </TableBody>
        </Table>
      </div>
      <p class="text-xs text-muted-foreground">{{ $t('report.breakdown.hint') }}</p>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowDown, ArrowUp, Download } from 'lucide-vue-next'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { formatDuration } from '@shared-ui/utils/datetime.js'
import { Button } from '@shared-ui/components/ui/button/index.js'
import { Input } from '@shared-ui/components/ui/input'
import { Checkbox } from '@shared-ui/components/ui/checkbox'
import { Separator } from '@shared-ui/components/ui/separator'
import { Tabs, TabsList, TabsTrigger } from '@shared-ui/components/ui/tabs'
import {
  Table,
  TableBody,
  TableCell,
  TableEmpty,
  TableHead,
  TableHeader,
  TableRow
} from '@shared-ui/components/ui/table'
import api from '@main/api'
import { filterBreakdownRows, sortBreakdownRows } from '@/features/reports/breakdown.js'

const { t } = useI18n()
const emitter = useEmitter()

const groups = [
  { value: 'agent', labelKey: 'globals.terms.agent' },
  { value: 'team', labelKey: 'globals.terms.team' },
  { value: 'inbox', labelKey: 'globals.terms.inbox' },
  { value: 'tag', labelKey: 'globals.terms.tag' }
]
const rangeOptions = [0, 7, 30, 90]

const groupBy = ref('agent')
const range = ref(30)
const rows = ref([])
const isLoading = ref(false)
const search = ref('')
const hideInactive = ref(true)
const sortKey = ref('conversations')
const sortDesc = ref(true)

const columns = computed(() => [
  { key: 'name', label: t(groups.find((g) => g.value === groupBy.value).labelKey, 1) },
  { key: 'conversations', label: t('report.breakdown.conversations'), numeric: true },
  { key: 'resolved', label: t('globals.terms.resolved'), numeric: true },
  { key: 'open', label: t('report.open'), numeric: true },
  { key: 'replies', label: t('report.breakdown.replies'), numeric: true },
  { key: 'avg_first_response_seconds', label: t('report.sla.avgFirstResp'), numeric: true },
  { key: 'avg_resolution_seconds', label: t('report.sla.avgResolution'), numeric: true },
  { key: 'csat_average', label: t('report.csat.avgRating'), numeric: true }
])

const rowName = (row) => (row.id === 0 ? t('globals.terms.unassigned') : row.name)
const duration = (seconds) => (seconds > 0 ? formatDuration(seconds, false) : '–')

const visibleRows = computed(() =>
  sortBreakdownRows(
    filterBreakdownRows(rows.value, { search: search.value, hideInactive: hideInactive.value, nameOf: rowName }),
    sortKey.value,
    sortDesc.value,
    rowName
  )
)

const csvURL = computed(
  () => `/api/v1/reports/breakdown?group_by=${groupBy.value}&days=${range.value}&format=csv`
)

const load = async () => {
  isLoading.value = true
  try {
    const { data } = await api.getReportBreakdown({ group_by: groupBy.value, days: range.value })
    rows.value = data.data || []
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isLoading.value = false
  }
}

const selectGroup = (value) => {
  if (value === groupBy.value) return
  groupBy.value = value
  load()
}

const selectRange = (days) => {
  if (days === range.value) return
  range.value = days
  load()
}

const sortBy = (key) => {
  if (sortKey.value === key) {
    sortDesc.value = !sortDesc.value
    return
  }
  sortKey.value = key
  sortDesc.value = key !== 'name'
}

onMounted(load)
</script>
