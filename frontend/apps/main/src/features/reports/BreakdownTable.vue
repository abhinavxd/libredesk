<template>
  <section class="min-w-0 space-y-3">
    <div class="flex min-h-8 flex-wrap items-center gap-x-1 gap-y-2">
      <h2 class="ui-heading">{{ title }}</h2>
      <HelpTooltip v-if="hint" :text="hint" :label="title" />
      <div class="ml-auto flex flex-wrap items-center gap-2">
        <slot name="actions" />
        <Button v-if="rows.length" type="button" variant="outline" size="sm" :disabled="report.loading.value || Boolean(report.error.value)" @click="exportRows">
          <Download aria-hidden="true" />
          {{ $t('globals.messages.exportCSV') }}
        </Button>
      </div>
    </div>
    <ReportState :report="report" height="min-h-80">
      <DataTable
        v-model:search="search"
        class="[&_td]:px-3 [&_th]:px-3"
        :columns="columns"
        :data="rows"
        :searchable="searchable && (rows.length > 10 || Boolean(search))"
        max-height="70vh"
      />
      <p v-if="report.data.value?.has_more_groups" class="ui-description mt-2">{{ $t('report.largestGroups', { count: rows.length }) }}</p>
    </ReportState>
  </section>
</template>

<script setup>
import { computed, h, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { format } from 'date-fns'
import { Bot, Download } from 'lucide-vue-next'
import { Avatar, AvatarFallback, AvatarImage } from '@shared-ui/components/ui/avatar'
import { Button } from '@shared-ui/components/ui/button'
import StatusDot from '@shared-ui/components/StatusDot.vue'
import DataTable from '@main/components/datatable/DataTable.vue'
import HelpTooltip from '@main/components/HelpTooltip.vue'
import { useReportFiltersStore } from '@main/stores/reportFilters'
import ChangeBadge from './ChangeBadge.vue'
import ReportState from './ReportState.vue'
import { useDrilldown } from './drilldown'
import { downloadCSV, formatMetric, statValue } from './format'
import { groupName, metricColumns } from './groups'
import { hasList, metricLabel } from './metrics'
import { useReportOptions } from './options'

const props = defineProps({
  title: { type: String, required: true },
  hint: { type: String, default: '' },
  report: { type: Object, required: true },
  group: { type: String, required: true },
  groupLabel: { type: String, required: true },
  metrics: { type: Array, required: true },
  // Returns the route a row's name links to, or nothing.
  rowLink: { type: Function, default: () => null },
  searchable: { type: Boolean, default: true },
  // Reads rows from a report that is not shaped like the metrics endpoint.
  getRows: { type: Function, default: (data) => data?.groups ?? [] }
})

const { t } = useI18n()
const { today } = useReportFiltersStore()
const state = useReportOptions()
const open = useDrilldown()

// A search for an agent means nothing once the rows are teams.
const search = ref('')
watch(() => props.group, () => (search.value = ''))

const rows = computed(() =>
  props.getRows(props.report.data.value).map((row) => ({ ...row, label: groupName(t, props.group, row) }))
)
const valueColumns = computed(() => metricColumns(props.metrics, t))

const nameCell = (row) => {
  const showAvatar = props.group === 'agent' && row.id !== '0'
  const content = [
    row.availability_status && h(StatusDot, { status: row.availability_status }),
    showAvatar &&
      h(Avatar, { class: 'size-7 shrink-0' }, () => [
        h(AvatarImage, { src: row.avatar_url || '', alt: '' }),
        h(AvatarFallback, () => row.label.slice(0, 2).toUpperCase())
      ]),
    h('span', { class: 'min-w-0' }, row.label),
    row.type === 'ai_assistant' &&
      h(Bot, { class: 'size-4 shrink-0 text-muted-foreground', 'aria-label': t('globals.terms.aiAssistant') })
  ]
  const link = props.rowLink(row)
  const classes = 'inline-flex items-center gap-2 font-medium'
  return link
    ? h(RouterLink, { to: link, class: `${classes} can-hover:hover:underline` }, () => content)
    : h('span', { class: classes }, content)
}

const valueCell = (row, { metric, kind }) => {
  const stat = row.values[metric]
  const value = statValue(kind, stat, state.statistic)
  const text = formatMetric(kind, value, { businessHours: state.businessHours })
  return h('div', { class: 'flex flex-col items-start gap-0.5 tabular-nums' }, [
    hasList(metric, stat)
      ? h(
          Button,
          {
            type: 'button',
            variant: 'link',
            class: 'h-auto p-0 font-normal text-foreground no-underline can-hover:hover:underline',
            'aria-label': t('report.viewConversations', { metric: `${row.label}, ${t(metricLabel(metric))}`, value: text }),
            onClick: () => open({ metrics: metric, group: props.group, group_id: row.id })
          },
          () => text
        )
      : h('span', { class: 'text-muted-foreground' }, text),
    row.previous && h(ChangeBadge, { metric, current: stat, previous: row.previous[metric], statistic: state.statistic })
  ])
}

const columns = computed(() => [
  {
    accessorKey: 'label',
    header: props.groupLabel,
    cell: ({ row }) => nameCell(row.original)
  },
  ...valueColumns.value.map((column) => ({
    id: column.metric,
    accessorFn: (row) => statValue(column.kind, row.values[column.metric], state.statistic) ?? undefined,
    header: column.label,
    sortUndefined: 'last',
    sortDescFirst: true,
    enableGlobalFilter: false,
    meta: { compact: true, keepOnPhone: true },
    cell: ({ row }) => valueCell(row.original, column)
  }))
])

const exportRows = () => {
  const header = [props.groupLabel]
  for (const { metric, label, kind } of valueColumns.value) {
    if (metric === LONGEST_WAIT) header.push(`${label} (s)`)
    else if (kind === 'duration') header.push(...STATISTIC_COLUMNS.map((name) => `${label} (${t(`report.statistic.${name}`)}, s)`))
    else header.push(kind === 'hours' ? `${label} (h)` : label)
  }
  const body = rows.value.map((row) => {
    const cells = [row.label]
    for (const { metric, kind } of valueColumns.value) {
      const stat = row.values[metric]
      const values = kind === 'duration' && metric !== LONGEST_WAIT ? STATISTIC_COLUMNS.map((name) => statValue(kind, stat, name)) : [kind === 'hours' && stat?.value ? stat.value / 3600 : stat?.value]
      cells.push(...values.map((value) => (typeof value === 'number' ? Number(value.toFixed(1)) : value)))
    }
    return cells
  })
  // The live report has no dates of its own.
  const { from, to } = props.report.data.value
  const period = from ? `${from}-to-${to}` : format(today(), 'yyyy-MM-dd')
  downloadCSV(`${props.group.replace(/\W+/g, '-')}-${period}.csv`, [header, ...body])
}
</script>

<script>
const STATISTIC_COLUMNS = ['median', 'average', 'p90']
// The only time that is one value instead of a median, an average and a 90th percentile.
const LONGEST_WAIT = 'longest_wait'
</script>
