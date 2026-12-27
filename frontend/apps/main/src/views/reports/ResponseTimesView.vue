<template>
  <ReportPage :cards="cards" statistics business-hours>
    <div class="grid grid-cols-2 gap-3 xl:grid-cols-3">
      <MetricCard v-for="name in metrics.numbers" :key="name" :metric="name" :report="report" />
    </div>

    <TrendCard :title="$t('report.overTime')" :report="report" :metrics="[metric]">
      <template #actions><GroupSelect v-model="metric" :options="metricOptions" /></template>
    </TrendCard>

    <div class="grid gap-5 xl:grid-cols-2">
      <BracketBars :title="$t('report.firstResponseSpread')" :report="firstResponse" metric="first_response_time" />
      <BracketBars :title="$t('report.resolutionSpread')" :report="resolution" metric="resolution_time" />
    </div>

    <HourHeatmap :title="$t('report.slowestTimes')" :hint="$t('report.slowestTimesHint')" :report="hours" metric="first_response_time" group="hour_asked" />

    <BreakdownTable
      :title="$t('globals.terms.breakdown')"
      :report="breakdown"
      :group="group"
      :group-label="groupLabel"
      :metrics="metrics.groups"
    >
      <template #actions><GroupSelect v-model="group" :options="groupOptions" /></template>
    </BreakdownTable>
  </ReportPage>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '@main/api'
import BracketBars from '@main/features/reports/BracketBars.vue'
import BreakdownTable from '@main/features/reports/BreakdownTable.vue'
import GroupSelect from '@main/features/reports/GroupSelect.vue'
import HourHeatmap from '@main/features/reports/HourHeatmap.vue'
import MetricCard from '@main/features/reports/MetricCard.vue'
import ReportPage from '@main/features/reports/ReportPage.vue'
import TrendCard from '@main/features/reports/TrendCard.vue'
import { PAGE_CARDS, PAGE_METRICS } from '@main/features/reports/cards'
import { useGroupOptions } from '@main/features/reports/groups'
import { useReport } from '@main/features/reports/useReport'
import { useReportFiltersStore } from '@main/stores/reportFilters'

const metrics = PAGE_METRICS.responseTimes

const { t } = useI18n()
const store = useReportFiltersStore()
const { group, groupOptions, groupLabel } = useGroupOptions(['team', 'agent', 'inbox', 'channel', 'priority', 'tag'])

const metric = ref('first_response_time')
const metricOptions = computed(() => metrics.times.map((value) => ({ value, label: t(`report.metric.${value}`) })))
const cards = computed(() => PAGE_CARDS.responseTimes(t, { group: group.value, metric: metric.value }))

const load = (getExtra) => useReport(api.getReportMetrics, () => ({ ...store.params, ...getExtra() }))
const report = load(() => ({ metrics: metrics.numbers.join(',') }))
const firstResponse = load(() => ({ metrics: 'first_response_time', group: 'duration' }))
const resolution = load(() => ({ metrics: 'resolution_time', group: 'duration' }))
const hours = load(() => ({ metrics: 'first_response_time', group: 'hour_asked' }))
const breakdown = load(() => ({ metrics: metrics.groups.join(','), group: group.value }))
</script>
