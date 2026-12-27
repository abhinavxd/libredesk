<template>
  <ReportPage :filters="['teams', 'inboxes', 'channels', 'tags', 'priorities']" :params="params" :cards="cards">
    <div class="grid grid-cols-2 gap-3 xl:grid-cols-4">
      <MetricCard v-for="metric in metrics" :key="metric" :metric="metric" :report="report" />
    </div>

    <div class="grid gap-5 xl:grid-cols-2">
      <TrendCard :title="$t('report.metric.ai_conversations')" :report="report" :metrics="['ai_conversations']" />
      <TrendCard :title="$t('report.resolvedAndHandedOff')" :report="report" :metrics="['ai_resolution_rate', 'ai_handoff_rate']" />
    </div>

    <BreakdownTable :title="$t('globals.terms.breakdown')" :report="breakdown" :group="group" :group-label="groupLabel" :metrics="metrics">
      <template #actions><GroupSelect v-model="group" :options="groupOptions" /></template>
    </BreakdownTable>

    <ReportSection :title="$t('report.metric.ai_handoff_rate')">
      <ConversationList :request="{ ...params, metrics: 'ai_handoff_rate' }" :page-size="10" />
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
import MetricCard from '@main/features/reports/MetricCard.vue'
import ReportPage from '@main/features/reports/ReportPage.vue'
import ReportSection from '@main/features/reports/ReportSection.vue'
import TrendCard from '@main/features/reports/TrendCard.vue'
import { PAGE_CARDS, PAGE_METRICS } from '@main/features/reports/cards'
import { useGroupOptions } from '@main/features/reports/groups'
import { useReport } from '@main/features/reports/useReport'
import { useReportFiltersStore } from '@main/stores/reportFilters'

const metrics = PAGE_METRICS.aiAssistant.numbers
const { t } = useI18n()

const store = useReportFiltersStore()
const { group, groupOptions, groupLabel } = useGroupOptions(['tag', 'channel', 'inbox', 'agent'])
const cards = computed(() => PAGE_CARDS.aiAssistant(t, { group: group.value }))

// Agents and words chosen on another report have no control here to clear them, so they do not apply.
const params = computed(() => ({ ...store.params, agent_ids: undefined, words: undefined }))

const load = (getExtra) =>
  useReport(api.getReportMetrics, () => ({ ...params.value, metrics: metrics.join(','), ...getExtra() }))
const report = load(() => ({}))
const breakdown = load(() => ({ group: group.value }))
</script>
