<template>
  <Dialog :open="Boolean(card) && !newReport" @update:open="(value) => !value && emit('close')">
    <DialogContent class="sm:max-w-md">
      <DialogHeader>
        <DialogTitle>{{ $t('report.addToReport') }}</DialogTitle>
        <DialogDescription>{{ $t('report.addToReportHint') }}</DialogDescription>
      </DialogHeader>
      <div class="max-h-72 space-y-1 overflow-y-auto">
        <Button type="button" variant="outline" class="w-full justify-start" @click="startReport">
          <Plus aria-hidden="true" />
          {{ $t('report.new') }}
        </Button>
        <Button
          v-for="report in reports"
          :key="report.id"
          type="button"
          variant="ghost"
          class="w-full justify-start font-normal"
          :disabled="isSaving || report.cards.length >= MAX_CARDS"
          @click="addTo(report)"
        >
          <span class="truncate">{{ report.name }}</span>
        </Button>
      </div>
    </DialogContent>
  </Dialog>
  <SaveReportDialog :report="newReport" :title="$t('report.new')" @close="closeNew" @saved="onAdded" />
</template>

<script setup>
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Plus } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@shared-ui/components/ui/dialog'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import api from '@main/api'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import SaveReportDialog from './SaveReportDialog.vue'
import { MAX_CARDS } from './cards'

const props = defineProps({
  // The dialog is open while a card is set.
  card: { type: Object, default: null }
})
const emit = defineEmits(['close'])

const { t } = useI18n()
const emitter = useEmitter()
const reports = ref([])
const newReport = ref(null)
const isSaving = ref(false)

const showError = (error) =>
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(error).message })

// The card follows the dates of the report it joins and keeps its other filters.
const cardToSave = () => {
  const filters = { ...props.card.filters }
  delete filters.from
  delete filters.to
  return { ...props.card, filters }
}

const onAdded = (report) => {
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description: t('report.addedToReport', { name: report.name }) })
  emit('close')
}

const addTo = async (report) => {
  isSaving.value = true
  try {
    const { data } = await api.updateSavedReport(report.id, { ...report, cards: [...report.cards, cardToSave()] })
    // The report can be open behind this dialog.
    emitter.emit(EMITTER_EVENTS.REFRESH_LIST, { model: 'saved_report', data: data.data })
    onAdded(data.data)
  } catch (error) {
    showError(error)
  } finally {
    isSaving.value = false
  }
}

const startReport = () => (newReport.value = { name: props.card.title, filters: {}, cards: [cardToSave()] })
const closeNew = () => {
  newReport.value = null
  emit('close')
}

watch(
  () => props.card,
  async (card, _, onCleanup) => {
    let isCurrent = true
    onCleanup(() => (isCurrent = false))
    if (!card) return
    // Saving replaces all cards of a report, so a list from an earlier opening would undo the last addition.
    reports.value = []
    try {
      const { data } = await api.getSavedReports()
      if (isCurrent) reports.value = data.data.filter((report) => report.can_edit)
    } catch (error) {
      showError(error)
    }
  }
)
</script>
