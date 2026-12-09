<template>
  <LoadingOverlay :loading="loading" reserve-height>
    <DataTable
      v-model:search="search"
      :searchable="false"
      :columns="createColumns(t, { onEdit: (form) => emit('edit', form) })"
      :data="forms"
      :loading="loading"
    />
  </LoadingOverlay>
</template>

<script setup>
import DataTable from '@main/components/datatable/DataTable.vue'
import LoadingOverlay from '@main/components/layout/LoadingOverlay.vue'
import { createColumns } from '@main/features/admin/portal/forms/dataTableColumns.js'
import { useI18n } from 'vue-i18n'

const { t } = useI18n()
defineProps({
  forms: { type: Array, default: () => [] },
  loading: { type: Boolean, default: false }
})
const search = defineModel('search', { type: String, default: '' })
const emit = defineEmits(['edit'])
</script>
