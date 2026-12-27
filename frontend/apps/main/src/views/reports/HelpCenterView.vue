<template>
  <ReportPage :filters="[]" :fixed-filters="helpCenter === '0' ? {} : { help_center: helpCenter }">
    <template #toolbar>
      <GroupSelect v-if="centers.length > 1" v-model="helpCenter" :options="centerOptions" large />
    </template>

    <div class="grid grid-cols-2 gap-3 xl:grid-cols-4">
      <div v-for="card in cards" :key="card.key" class="box flex flex-col gap-1 bg-card p-4">
        <div class="-mr-1.5 flex items-center justify-between">
          <h2 class="text-sm text-muted-foreground">{{ $t(`report.helpCenter.${card.key}`) }}</h2>
          <HelpTooltip :text="$t(`report.helpCenterHint.${card.key}`)" :label="$t(`report.helpCenter.${card.key}`)" />
        </div>
        <Skeleton v-if="!report.data.value && !report.error.value" class="h-8 w-24" />
        <span v-else class="text-2xl font-semibold tabular-nums">{{ card.text ?? '-' }}</span>
        <span class="min-h-4 text-xs tabular-nums text-muted-foreground">{{ card.note }}</span>
      </div>
    </div>

    <div class="grid gap-5 xl:grid-cols-2">
      <section class="space-y-3">
        <div class="flex min-h-8 items-center">
          <h2 class="ui-heading">{{ $t('helpCenter.noResultSearches') }}</h2>
        </div>
        <ReportState :report="report">
          <DataTable :columns="searchColumns('without_results')" :data="failedSearches" :searchable="false" max-height="24rem" />
        </ReportState>
      </section>
      <section class="space-y-3">
        <div class="flex min-h-8 items-center">
          <h2 class="ui-heading">{{ $t('helpCenter.topSearches') }}</h2>
        </div>
        <ReportState :report="report">
          <DataTable :columns="searchColumns('searches')" :data="searches" :searchable="false" max-height="24rem" />
        </ReportState>
      </section>
    </div>

    <section class="space-y-3">
      <h2 class="ui-heading">{{ $t('globals.terms.article', 2) }}</h2>
      <ReportState :report="report">
        <DataTable :columns="articleColumns" :data="report.data.value?.articles ?? []" max-height="70vh" />
      </ReportState>
    </section>
  </ReportPage>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { Skeleton } from '@shared-ui/components/ui/skeleton'
import api from '@main/api'
import HelpTooltip from '@main/components/HelpTooltip.vue'
import DataTable from '@main/components/datatable/DataTable.vue'
import GroupSelect from '@main/features/reports/GroupSelect.vue'
import ReportPage from '@main/features/reports/ReportPage.vue'
import ReportState from '@main/features/reports/ReportState.vue'
import { formatNumber, formatPercent } from '@main/features/reports/format'
import { useReport } from '@main/features/reports/useReport'
import { useReportFiltersStore } from '@main/stores/reportFilters'

const { t } = useI18n()
const store = useReportFiltersStore()

// A lookup of Ask Juno links here with the help center it read.
const helpCenter = ref(String(useRoute().query.help_center || '0'))
const centers = ref([])
const centerOptions = computed(() => [
  { value: '0', label: t('globals.messages.all') },
  ...centers.value.map(({ id, name }) => ({ value: String(id), label: name }))
])

const report = useReport(api.getHelpCenterReport, () => ({
  ...store.dates,
  compare: store.state.compare || undefined,
  help_center_id: helpCenter.value
}))

const share = (part, whole) => (whole ? (part / whole) * 100 : null)

const cards = computed(() => {
  const { totals, previous } = report.data.value ?? {}
  if (!totals) return [{ key: 'views' }, { key: 'helpful' }, { key: 'searches' }, { key: 'noResults' }]
  const before = (value) => (previous ? t('report.previousValue', { value }) : '')
  const searchesBefore = (value) => (report.data.value.has_previous_searches ? before(value) : '')
  return [
    { key: 'views', text: formatNumber(totals.views), note: t('report.helpCenter.publishedArticles', { count: formatNumber(totals.published_articles) }, totals.published_articles) },
    {
      key: 'helpful',
      text: formatPercent(share(totals.helpful, totals.votes)),
      note: before(formatPercent(share(previous?.helpful, previous?.votes)))
    },
    { key: 'searches', text: formatNumber(totals.searches), note: searchesBefore(formatNumber(previous?.searches)) },
    {
      key: 'noResults',
      text: formatPercent(share(totals.searches_without_results, totals.searches)),
      note: searchesBefore(formatPercent(share(previous?.searches_without_results, previous?.searches)))
    }
  ]
})

const searches = computed(() => (report.data.value?.searches ?? []).map((row) => ({ ...row, id: row.query })))
const failedSearches = computed(() =>
  searches.value.filter((row) => row.without_results).sort((a, b) => b.without_results - a.without_results)
)

const numberColumn = (key, header, write = formatNumber) => ({
  accessorKey: key,
  header,
  sortDescFirst: true,
  sortUndefined: 'last',
  enableGlobalFilter: false,
  meta: { compact: true, keepOnPhone: true },
  cell: ({ getValue }) => write(getValue() ?? null)
})
const searchColumns = (key) => [
  { accessorKey: 'query', header: t('helpCenter.searchTerm') },
  numberColumn(key, t('report.helpCenter.searches'))
]
const articleColumns = computed(() => [
  { accessorKey: 'title', header: t('globals.terms.title') },
  { accessorKey: 'collection', header: t('globals.terms.collection') },
  numberColumn('view_count', t('report.helpCenter.views')),
  {
    ...numberColumn('helpful_rate', t('report.helpCenter.helpful'), formatPercent),
    accessorFn: (row) => share(row.helpful, row.helpful + row.not_helpful) ?? undefined
  },
  { ...numberColumn('votes', t('globals.terms.vote', 2)), accessorFn: (row) => row.helpful + row.not_helpful }
])

onMounted(async () => {
  try {
    centers.value = (await api.getHelpCenters()).data.data ?? []
  } catch {
    // Without the list the report still covers every help center.
  }
})
</script>
