<template>
  <ReportPage :cards="cards">
    <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
      <MetricCard v-for="metric in metrics" :key="metric" :metric="metric" :report="report" />
    </div>

    <div class="grid gap-5 xl:grid-cols-2">
      <TrendCard :title="$t('report.metric.csat_score')" :hint="$t('report.metricHint.csat_score')" :report="report" :metrics="['csat_score']" />
      <BracketBars :title="$t('globals.terms.rating', 2)" :report="ratings" metric="csat_ratings" group="rating" />
    </div>

    <BreakdownTable
      :title="$t('globals.terms.breakdown')"
      :hint="$t('report.csatCreditHint')"
      :report="breakdown"
      :group="group"
      :group-label="groupLabel"
      :metrics="metrics"
    >
      <template #actions><GroupSelect v-model="group" :options="groupOptions" /></template>
    </BreakdownTable>

    <ReportSection :title="$t('report.lowestRatings')">
      <ConversationList :request="{ ...store.params, metrics: 'csat_score' }" :page-size="10" />
    </ReportSection>
  </ReportPage>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '@main/api'
import BracketBars from '@main/features/reports/BracketBars.vue'
import BreakdownTable from '@main/features/reports/BreakdownTable.vue'
import ConversationList from '@main/features/reports/ConversationList.vue'
import GroupSelect from '@main/features/reports/GroupSelect.vue'
import MetricCard from '@main/features/reports/MetricCard.vue'
import ReportPage from '@main/features/reports/ReportPage.vue'
import ReportSection from '@main/features/reports/ReportSection.vue'
import TrendCard from '@main/features/reports/TrendCard.vue'
import { PAGE_CARDS, PAGE_METRICS } from '@main/features/reports/cards'
import { useGroupOptions } from '@main/features/reports/groups'
import { useReport } from '@main/features/reports/useReport'
import { useReportFiltersStore } from '@main/stores/reportFilters'

const metrics = PAGE_METRICS.csat.numbers
const { t } = useI18n()

const store = useReportFiltersStore()
const { group, groupOptions, groupLabel } = useGroupOptions(['agent', 'team', 'inbox', 'channel', 'tag'])
const cards = computed(() => PAGE_CARDS.csat(t, { group: group.value }))

const load = (getExtra) =>
  useReport(api.getReportMetrics, () => ({ ...store.params, metrics: metrics.join(','), ...getExtra() }))
const report = load(() => ({}))
const ratings = load(() => ({ metrics: 'csat_ratings', group: 'rating' }))
const breakdown = load(() => ({ group: group.value }))
</script>
