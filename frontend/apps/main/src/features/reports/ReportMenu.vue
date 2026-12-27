<template>
  <DropdownMenu>
    <DropdownMenuTrigger as-child>
      <Button type="button" variant="outline" size="icon" :aria-label="$t('globals.terms.more')" :title="$t('globals.terms.more')">
        <Ellipsis aria-hidden="true" />
      </Button>
    </DropdownMenuTrigger>
    <DropdownMenuContent align="end">
      <DropdownMenuItem v-if="report.can_edit" @select="toSave = report">
        <Pencil class="mr-2 size-4" aria-hidden="true" />{{ $t('report.renameAndShare') }}
      </DropdownMenuItem>
      <DropdownMenuItem @select="duplicate">
        <CopyPlus class="mr-2 size-4" aria-hidden="true" />{{ $t('globals.terms.duplicate') }}
      </DropdownMenuItem>
      <template v-if="report.can_edit">
        <DropdownMenuSeparator />
        <DropdownMenuItem class="text-destructive focus:text-destructive" @select="isDeleting = true">
          <Trash2 class="mr-2 size-4" aria-hidden="true" />{{ $t('globals.messages.delete') }}
        </DropdownMenuItem>
      </template>
    </DropdownMenuContent>
  </DropdownMenu>

  <SaveReportDialog :report="toSave" :title="toSave?.id ? $t('report.renameAndShare') : $t('globals.terms.duplicate')" @close="toSave = null" @saved="onSaved" />
  <DeleteDialog
    :open="isDeleting"
    :description="$t('report.deleteConfirmation', { name: report.name })"
    :remove="() => api.deleteSavedReport(report.id)"
    @close="isDeleting = false"
    @deleted="emit('deleted')"
  />
</template>

<script setup>
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { CopyPlus, Ellipsis, Pencil, Trash2 } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger
} from '@shared-ui/components/ui/dropdown-menu'
import api from '@main/api'
import DeleteDialog from './DeleteDialog.vue'
import SaveReportDialog from './SaveReportDialog.vue'

const props = defineProps({
  report: { type: Object, required: true }
})
const emit = defineEmits(['saved', 'deleted'])

const { t } = useI18n()
const router = useRouter()
const toSave = ref(null)
const isDeleting = ref(false)

const duplicate = () => {
  const { name, filters, cards } = props.report
  toSave.value = { name: t('report.duplicateName', { name }).slice(0, 140), filters, cards }
}
const onSaved = (saved) => {
  if (saved.id === props.report.id) emit('saved', saved)
  else router.push({ name: 'reports-saved-report', params: { id: saved.id } })
}
</script>
