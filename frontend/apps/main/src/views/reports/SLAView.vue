<template>
  <ReportPage :cards="cards">
    <div class="grid gap-5 xl:grid-cols-3">
      <div class="grid gap-3 sm:grid-cols-2 xl:grid-cols-1">
        <MetricCard v-for="metric in metrics" :key="metric" :metric="metric" :report="report" />
      </div>
      <TrendCard class="xl:col-span-2" :title="$t('report.metric.sla_rate')" :hint="$t('report.metricHint.sla_rate')" :report="report" :metrics="['sla_rate']" />
    </div>

    <BreakdownTable
      :title="$t('report.byTarget')"
      :report="targets"
      group="sla_target"
      :group-label="$t('report.target')"
      :metrics="metrics"
    />

    <BreakdownTable :title="$t('globals.terms.breakdown')" :report="breakdown" :group="group" :group-label="groupLabel" :metrics="metrics">
      <template #actions><GroupSelect v-model="group" :options="groupOptions" /></template>
    </BreakdownTable>

    <HourHeatmap :title="$t('report.missedTimes')" :report="hours" metric="sla_missed" />

    <ReportSection :title="$t('report.latestMissed')">
      <ConversationList :request="{ ...store.params, metrics: 'sla_missed' }" :page-size="10" />
    </ReportSection>
  </ReportPage>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '@main/api'
import BreakdownTable from '@main/features/reports/BreakdownTable.vue'
import ConversationList from '@main/features/reports/ConversationList.vue'
import GroupSelect from '@main/features/reports/GroupSelect.vue'
import HourHeatmap from '@main/features/reports/HourHeatmap.vue'
import MetricCard from '@main/features/reports/MetricCard.vue'
import ReportPage from '@main/features/reports/ReportPage.vue'
import ReportSection from '@main/features/reports/ReportSection.vue'
import TrendCard from '@main/features/reports/TrendCard.vue'
import { PAGE_CARDS, PAGE_METRICS } from '@main/features/reports/cards'
import { useGroupOptions } from '@main/features/reports/groups'
import { useReport } from '@main/features/reports/useReport'
import { useReportFiltersStore } from '@main/stores/reportFilters'

const metrics = PAGE_METRICS.sla.numbers
const { t } = useI18n()

const store = useReportFiltersStore()
const { group, groupOptions, groupLabel } = useGroupOptions(['team', 'agent', 'sla_policy', 'inbox', 'channel', 'priority', 'tag'])
const cards = computed(() => PAGE_CARDS.sla(t, { group: group.value }))

const load = (getExtra) =>
  useReport(api.getReportMetrics, () => ({ ...store.params, metrics: metrics.join(','), ...getExtra() }))
const report = load(() => ({}))
const targets = load(() => ({ group: 'sla_target' }))
const breakdown = load(() => ({ group: group.value }))
const hours = load(() => ({ metrics: 'sla_missed', group: 'hour_of_week' }))
</script>
