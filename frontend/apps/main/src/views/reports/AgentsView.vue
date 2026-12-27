<template>
  <ReportPage :cards="cards" statistics business-hours>
    <BreakdownTable
      :title="$t('globals.terms.result', 2)"
      :hint="$t('report.agentsHint')"
      :report="report"
      group="agent"
      :group-label="$t('globals.terms.agent')"
      :metrics="metrics.results"
      :row-link="agentLink"
    />
    <BreakdownTable
      :title="$t('globals.terms.workload')"
      :hint="$t('report.agentWorkloadHint')"
      :report="workload"
      group="agent"
      :group-label="$t('globals.terms.agent')"
      :metrics="metrics.workload"
      :row-link="agentLink"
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
import { useReport } from '@main/features/reports/useReport'
import { useReportFiltersStore } from '@main/stores/reportFilters'

const metrics = PAGE_METRICS.agents
const { t } = useI18n()
const cards = computed(() => PAGE_CARDS.agents(t))

const store = useReportFiltersStore()
const report = useReport(api.getReportMetrics, () => ({ ...store.params, metrics: metrics.results.join(','), group: 'agent' }))
const workload = useReport(api.getReportMetrics, () => ({ ...store.params, metrics: metrics.workload.join(','), group: 'agent' }))

const agentLink = (row) => (row.type === 'agent' ? { name: 'reports-agent', params: { id: row.id } } : null)
</script>
