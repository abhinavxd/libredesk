<template>
  <ReportPage :cards="cards">
    <div class="grid grid-cols-2 gap-3 xl:grid-cols-3">
      <MetricCard v-for="metric in metrics.numbers" :key="metric" :metric="metric" :report="metric === 'messages_received' ? messages : report" />
    </div>

    <TrendCard :title="$t('report.newAndResolved')" :report="report" :metrics="['created', 'resolved']" />

    <BreakdownTable
      :title="$t('report.whatCustomersAsk')"
      :hint="$t('report.whatCustomersAskHint')"
      :report="breakdown"
      :group="group"
      :group-label="groupLabel"
      :metrics="metrics.groups"
    >
      <template #actions><GroupSelect v-model="group" :options="options" /></template>
    </BreakdownTable>

    <HourHeatmap :title="$t('report.busiestTimes')" :report="hours" :metric="hourMetric">
      <template #actions><GroupSelect v-model="hourMetric" :options="hourOptions" /></template>
    </HourHeatmap>
  </ReportPage>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '@main/api'
import BreakdownTable from '@main/features/reports/BreakdownTable.vue'
import GroupSelect from '@main/features/reports/GroupSelect.vue'
import HourHeatmap from '@main/features/reports/HourHeatmap.vue'
import MetricCard from '@main/features/reports/MetricCard.vue'
import ReportPage from '@main/features/reports/ReportPage.vue'
import TrendCard from '@main/features/reports/TrendCard.vue'
import { PAGE_CARDS, PAGE_METRICS } from '@main/features/reports/cards'
import { useBreakdowns } from '@main/features/reports/groups'
import { useReport } from '@main/features/reports/useReport'
import { useReportFiltersStore } from '@main/stores/reportFilters'

const metrics = PAGE_METRICS.conversations

const { t } = useI18n()
const store = useReportFiltersStore()
const { breakdownLabel, breakdownOptions } = useBreakdowns()

const group = ref('tag')
const hourMetric = ref('created')

const options = computed(() => breakdownOptions(['tag', 'inbox', 'channel', 'priority', 'started_by', 'contact']))
const groupLabel = computed(() => breakdownLabel(group.value))
const hourOptions = computed(() =>
  ['created', 'messages_received'].map((value) => ({ value, label: t(`report.metric.${value}`) }))
)
const cards = computed(() => PAGE_CARDS.conversations(t, { group: group.value, hourMetric: hourMetric.value }))

const load = (getExtra) => useReport(api.getReportMetrics, () => ({ ...store.params, ...getExtra() }))
const report = load(() => ({ metrics: metrics.numbers.filter((metric) => metric !== 'messages_received').join(',') }))
// Messages outnumber everything else on the page, so they load on their own.
const messages = load(() => ({ metrics: 'messages_received' }))
const breakdown = load(() => ({ metrics: metrics.groups.join(','), group: group.value }))
const hours = load(() => ({ metrics: hourMetric.value, group: 'hour_of_week' }))
</script>
