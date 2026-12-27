<template>
  <ReportPage :filters="['teams', 'inboxes', 'channels']" :dates="false" :params="params">
    <template #toolbar>
      <p v-if="live.data.value" class="flex items-center gap-2 text-xs tabular-nums text-muted-foreground" role="status">
        {{ $t('report.updatedAt', { time: formatTime(live.data.value.generated_at) }) }}
      </p>
    </template>

    <div class="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
      <MetricCard v-for="metric in TILES" :key="metric" :metric="metric" :report="totals" :sparkline="false" />
    </div>

    <div class="grid gap-5 xl:grid-cols-2">
      <ReportSection :title="$t('report.waitingLongest')">
        <ConversationList ref="waiting" :request="{ ...params, metrics: 'waiting' }" :page-size="6" :paged="false" live />
      </ReportSection>
      <div class="flex flex-col gap-5">
        <BracketBars :title="$t('report.ageOfUnresolved')" :hint="$t('report.metricHint.unresolved')" :report="live" metric="unresolved" :get-groups="(data) => data?.ages" />
        <section class="space-y-3">
          <h2 class="ui-heading">{{ $t('globals.terms.today') }}</h2>
          <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <MetricCard v-for="metric in TODAY" :key="metric" :metric="metric" :report="totals" :sparkline="false" />
          </div>
        </section>
      </div>
    </div>

    <BreakdownTable
      :title="$t('globals.terms.agent', 2)"
      :hint="$t('report.liveAgentsHint')"
      :report="live"
      group="agent"
      :group-label="$t('globals.terms.agent')"
      :metrics="AGENT_METRICS"
      :get-rows="agentRows"
      :row-link="(row) => ({ name: 'reports-agent', params: { id: row.id } })"
    >
      <template #actions>
        <span class="text-sm text-muted-foreground">{{ $t('report.agentsOnline', { count: online }, online) }}</span>
      </template>
    </BreakdownTable>

    <BreakdownTable
      :title="$t('globals.terms.team', 2)"
      :report="live"
      group="team"
      :group-label="$t('globals.terms.team')"
      :metrics="GROUP_METRICS"
      :get-rows="(data) => data?.teams ?? []"
    />
    <BreakdownTable
      :title="$t('globals.terms.inbox', 2)"
      :report="live"
      group="inbox"
      :group-label="$t('globals.terms.inbox')"
      :metrics="GROUP_METRICS"
      :get-rows="(data) => data?.inboxes ?? []"
    />
  </ReportPage>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useDocumentVisibility, useIntervalFn } from '@vueuse/core'
import { format } from 'date-fns'
import api from '@main/api'
import BracketBars from '@main/features/reports/BracketBars.vue'
import BreakdownTable from '@main/features/reports/BreakdownTable.vue'
import ConversationList from '@main/features/reports/ConversationList.vue'
import MetricCard from '@main/features/reports/MetricCard.vue'
import ReportPage from '@main/features/reports/ReportPage.vue'
import ReportSection from '@main/features/reports/ReportSection.vue'
import { useReport } from '@main/features/reports/useReport'
import { useReportFiltersStore } from '@main/stores/reportFilters'

const REFRESH_MS = 30000
const TILES = ['open', 'waiting', 'longest_wait', 'unassigned', 'overdue', 'due_soon']
const TODAY = ['created', 'replies', 'resolved']
const AGENT_METRICS = ['open', 'waiting', 'longest_wait', 'overdue', 'replies', 'resolved']
const GROUP_METRICS = ['open', 'waiting', 'longest_wait', 'unassigned', 'overdue', 'due_soon', 'on_hold']

const store = useReportFiltersStore()
const waiting = ref(null)
const todayParams = () => store.paramsFor({ range: 'today', compare: '0' })
const today = ref(todayParams())

// Today's replies and resolutions open for today, and the rest of the page ignores the dates.
const params = computed(() => {
  const { team_ids, inbox_ids, channels } = store.listParams
  return { ...today.value, team_ids, inbox_ids, channels }
})
const live = useReport(api.getLiveReport, () => params.value)
const totals = {
  ...live,
  data: computed(() => live.data.value && { metrics: live.data.value.totals })
}

const agentRows = (data) =>
  (data?.agents ?? [])
    .map((agent) => ({ ...agent, id: String(agent.id), type: 'agent' }))
    .sort((a, b) => (b.values.open?.value ?? 0) - (a.values.open?.value ?? 0))
// An agent whose tab went idle still counts, as their status dot shows.
const online = computed(
  () => (live.data.value?.agents ?? []).filter((agent) => ['online', 'away'].includes(agent.availability_status)).length
)
const formatTime = (time) => format(new Date(time), 'HH:mm:ss')

const visibility = useDocumentVisibility()
useIntervalFn(() => {
  if (visibility.value !== 'visible') return
  today.value = todayParams()
  live.reload({ background: true })
  waiting.value?.reload({ background: true })
}, REFRESH_MS)
</script>
