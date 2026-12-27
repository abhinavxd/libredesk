<template>
  <ReportPage :cards="cards" statistics business-hours>
    <section class="space-y-3">
      <div class="flex items-center justify-between">
        <h2 class="ui-heading">{{ $t('globals.terms.rightNow') }}</h2>
        <Button :as="RouterLink" :to="{ name: 'reports-live' }" variant="link" size="sm" class="px-0">{{ $t('report.openLive') }}</Button>
      </div>
      <div class="grid grid-cols-2 gap-3 md:grid-cols-4">
        <MetricCard v-for="metric in metrics.now" :key="metric" :metric="metric" :report="now" :sparkline="false" />
      </div>
    </section>

    <div class="grid grid-cols-2 gap-3 xl:grid-cols-4">
      <MetricCard v-for="metric in metrics.numbers" :key="metric" :metric="metric" :report="report" />
    </div>

    <div class="grid gap-5 xl:grid-cols-2">
      <TrendCard :title="$t('report.newAndResolved')" :report="report" :metrics="['created', 'resolved']" />
      <TrendCard :title="$t('report.metric.backlog')" :hint="$t('report.metricHint.backlog')" :report="report" :metrics="['backlog']" />
    </div>

    <HourHeatmap :title="$t('report.busiestTimes')" :report="hours" metric="created" />

    <BreakdownTable
      :title="$t('globals.terms.team', 2)"
      :report="teams"
      group="team"
      :group-label="$t('globals.terms.team')"
      :metrics="metrics.teams"
      :searchable="false"
      :row-link="(row) => teamLink(store.query, row)"
    />
  </ReportPage>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { Button } from '@shared-ui/components/ui/button'
import api from '@main/api'
import BreakdownTable from '@main/features/reports/BreakdownTable.vue'
import HourHeatmap from '@main/features/reports/HourHeatmap.vue'
import MetricCard from '@main/features/reports/MetricCard.vue'
import ReportPage from '@main/features/reports/ReportPage.vue'
import TrendCard from '@main/features/reports/TrendCard.vue'
import { PAGE_CARDS, PAGE_METRICS } from '@main/features/reports/cards'
import { teamLink } from '@main/features/reports/groups'
import { useReport } from '@main/features/reports/useReport'
import { useReportFiltersStore } from '@main/stores/reportFilters'

const metrics = PAGE_METRICS.overview
const { t } = useI18n()
const cards = computed(() => PAGE_CARDS.overview(t))

const store = useReportFiltersStore()
const load = (extra, options) => useReport(api.getReportMetrics, () => ({ ...store.params, ...extra }), options)

const now = load({ metrics: metrics.now.join(',') }, { live: true })
const report = load({ metrics: metrics.numbers.join(',') })
const hours = load({ metrics: 'created', group: 'hour_of_week' })
const teams = load({ metrics: metrics.teams.join(','), group: 'team' })
</script>
