<template>
  <ReportPage :filters="[]" :fixed-filters="{ agents: agentId || String(userStore.userID) }" statistics business-hours :personal="personal" :params="request">
    <template #toolbar><slot name="toolbar" /></template>

    <section class="space-y-3">
      <h2 class="ui-heading">{{ $t('globals.terms.rightNow') }}</h2>
      <div class="grid grid-cols-2 gap-3 md:grid-cols-4">
        <MetricCard v-for="metric in NOW" :key="metric" :metric="metric" :report="report" :sparkline="false" />
      </div>
    </section>

    <section class="space-y-3">
      <div>
        <h2 class="ui-heading">{{ $t('globals.terms.thisPeriod') }}</h2>
        <p v-if="report.data.value?.team_members" class="ui-description">
          {{ $t('report.teamAverageHint', { count: report.data.value.team_members }) }}
        </p>
      </div>
      <div class="grid grid-cols-2 gap-3 xl:grid-cols-4">
        <MetricCard
          v-for="metric in CARDS"
          :key="metric"
          :metric="metric"
          :report="report"
          :team="report.data.value?.team?.[metric]"
        />
      </div>
    </section>

    <div class="grid gap-5 xl:grid-cols-2">
      <TrendCard :title="$t('report.repliesAndResolved')" :report="report" :metrics="['replies', 'resolved']" />
      <TrendCard :title="$t('report.metric.first_response_time')" :hint="$t('report.metricHint.first_response_time')" :report="report" :metrics="['first_response_time']" />
    </div>

    <div class="grid gap-5 xl:grid-cols-2">
      <ReportSection :title="$t('report.waitingLongest')">
        <ConversationList :request="{ ...request, metrics: 'waiting' }" :personal="personal" :page-size="5" live />
      </ReportSection>
      <ReportSection :title="$t('globals.terms.rating', 2)">
        <ConversationList :request="{ ...request, metrics: 'csat_score' }" :personal="personal" :page-size="5" />
      </ReportSection>
    </div>
  </ReportPage>
</template>

<script setup>
import { computed } from 'vue'
import api from '@main/api'
import { useReportFiltersStore } from '@main/stores/reportFilters'
import { useUserStore } from '@main/stores/user'
import ConversationList from './ConversationList.vue'
import MetricCard from './MetricCard.vue'
import ReportPage from './ReportPage.vue'
import ReportSection from './ReportSection.vue'
import TrendCard from './TrendCard.vue'
import { useReport } from './useReport'

const NOW = ['open', 'waiting', 'overdue', 'due_soon']
const CARDS = ['resolved', 'replies', 'assigned', 'transfers', 'first_response_time', 'response_time', 'agent_response_time', 'resolution_time', 'agent_resolution_time', 'online_time', 'replies_per_hour', 'resolved_per_hour', 'one_reply_rate', 'reopen_rate', 'sla_rate', 'csat_score']

const props = defineProps({
  // Leave empty for the signed-in agent.
  agentId: { type: String, default: '' }
})

const store = useReportFiltersStore()
const userStore = useUserStore()
const personal = computed(() => !props.agentId)

// Filters chosen on other reports have no control here, so they do not apply.
const params = computed(() =>
  Object.fromEntries(Object.entries(store.params).filter(([name]) => !(name in store.listParams)))
)
const request = computed(() => (personal.value ? params.value : { ...params.value, agent_ids: props.agentId }))

const report = useReport(
  (query, options) => (personal.value ? api.getMyReport(query, options) : api.getAgentReport(props.agentId, query, options)),
  () => params.value
)
</script>
