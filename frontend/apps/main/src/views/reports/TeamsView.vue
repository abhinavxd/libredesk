<template>
  <ReportPage :cards="cards" statistics business-hours>
    <BreakdownTable
      :title="$t('globals.terms.result', 2)"
      :report="report"
      group="team"
      :group-label="$t('globals.terms.team')"
      :metrics="metrics.results"
      :row-link="(row) => teamLink(store.query, row)"
    />
    <BreakdownTable
      :title="$t('globals.terms.workload')"
      :hint="$t('report.teamWorkloadHint')"
      :report="workload"
      group="team"
      :group-label="$t('globals.terms.team')"
      :metrics="metrics.workload"
      :row-link="(row) => teamLink(store.query, row)"
    />
  </ReportPage>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '@main/api'
import BreakdownTable from '@main/features/reports/BreakdownTable.vue'
import ReportPage from '@main/features/reports/ReportPage.vue'
import { PAGE_CARDS, PAGE_METRICS } from '@main/features/reports/cards'
import { teamLink } from '@main/features/reports/groups'
import { useReport } from '@main/features/reports/useReport'
import { useReportFiltersStore } from '@main/stores/reportFilters'

const metrics = PAGE_METRICS.teams
const { t } = useI18n()
const cards = computed(() => PAGE_CARDS.teams(t))

const store = useReportFiltersStore()
const report = useReport(api.getReportMetrics, () => ({ ...store.params, metrics: metrics.results.join(','), group: 'team' }))
const workload = useReport(api.getReportMetrics, () => ({ ...store.params, metrics: metrics.workload.join(','), group: 'team' }))
</script>
