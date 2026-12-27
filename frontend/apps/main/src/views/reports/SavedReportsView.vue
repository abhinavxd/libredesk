<template>
  <div class="h-full overflow-y-auto">
    <div class="mx-auto w-full max-w-[1600px] space-y-5 p-4 md:p-6">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <p class="ui-description max-w-2xl">{{ $t('report.savedDescription') }}</p>
        <Button :as="RouterLink" :to="{ name: 'reports-saved-report', params: { id: 'new' } }">
          <Plus aria-hidden="true" />
          {{ $t('report.new') }}
        </Button>
      </div>
      <DataTable
        v-model:search="search"
        :columns="columns"
        :data="reports"
        :loading="isLoading"
        :searchable="reports.length > 10 || Boolean(search)"
      />
    </div>
  </div>
</template>

<script setup>
import { h, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { Plus } from 'lucide-vue-next'
import { Badge } from '@shared-ui/components/ui/badge'
import { Button } from '@shared-ui/components/ui/button'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import api from '@main/api'
import DataTable from '@main/components/datatable/DataTable.vue'
import TableDate from '@main/components/table/TableDate.vue'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import ReportMenu from '@main/features/reports/ReportMenu.vue'
import { VISIBILITY_LABELS } from '@main/features/reports/cards'

const { t } = useI18n()
const emitter = useEmitter()
const reports = ref([])
const isLoading = ref(true)
const search = ref('')

const load = async () => {
  try {
    const { data } = await api.getSavedReports()
    reports.value = data.data
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(error).message })
  } finally {
    isLoading.value = false
  }
}

const columns = [
  {
    accessorKey: 'name',
    header: t('globals.terms.name'),
    cell: ({ row }) =>
      h(
        RouterLink,
        { to: { name: 'reports-saved-report', params: { id: row.original.id } }, class: 'font-medium can-hover:hover:underline' },
        () => row.original.name
      )
  },
  {
    id: 'shared',
    accessorFn: (report) => t(VISIBILITY_LABELS[report.visibility]),
    header: t('globals.terms.visibility'),
    meta: { compact: true },
    cell: ({ row }) => h(Badge, { variant: 'secondary' }, () => t(VISIBILITY_LABELS[row.original.visibility]))
  },
  {
    accessorKey: 'owner',
    header: t('helpCenter.createdBy'),
    meta: { compact: true }
  },
  {
    id: 'frequency',
    accessorFn: (report) => (report.frequency ? t(`globals.terms.${report.frequency}`) : '-'),
    header: t('globals.terms.email'),
    meta: { compact: true }
  },
  {
    accessorKey: 'updated_at',
    header: t('globals.terms.updatedAt'),
    meta: { compact: true },
    enableGlobalFilter: false,
    cell: ({ row }) => h(TableDate, { value: row.original.updated_at })
  },
  {
    id: 'actions',
    enableSorting: false,
    cell: ({ row }) => h(ReportMenu, { report: row.original, onSaved: load, onDeleted: load })
  }
]

onMounted(load)
</script>
