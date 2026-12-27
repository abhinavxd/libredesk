<template>
  <div v-if="error" class="flex h-full flex-col items-center justify-center gap-3 p-6 text-center" role="alert">
    <p class="ui-description">{{ error }}</p>
    <Button :as="RouterLink" :to="{ name: 'reports-saved' }" variant="outline">{{ $t('globals.terms.savedReport', 2) }}</Button>
  </div>
  <ReportPage v-else-if="report" statistics business-hours :title="report.name || $t('report.new')">
    <template #header>
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center">
        <div class="min-w-0 sm:flex-1">
          <h2 class="ui-heading truncate">{{ report.name || $t('report.new') }}</h2>
          <p class="ui-description">{{ subtitle }}</p>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <template v-if="draft">
            <Button v-if="draft.length < MAX_CARDS" type="button" variant="outline" @click="addCard"><Plus aria-hidden="true" />{{ $t('report.card.add') }}</Button>
            <Button type="button" variant="outline" @click="cancel">{{ $t('globals.messages.cancel') }}</Button>
            <Button type="button" :is-loading="isSaving" :disabled="!draft.length" @click="save">{{ $t('globals.messages.save') }}</Button>
          </template>
          <template v-else>
            <Button v-if="!sameFilters(store.query, report.filters)" type="button" variant="ghost" @click="store.applyQuery(report.filters)">
              {{ $t('globals.messages.reset') }}
            </Button>
            <Button v-if="report.can_edit" type="button" variant="outline" @click="isScheduling = true">
              <Mail aria-hidden="true" />
              {{ report.schedule ? $t(`globals.terms.${report.schedule.frequency}`) : $t('report.schedule.title') }}
            </Button>
            <Button v-if="report.can_edit" type="button" variant="outline" @click="edit"><Pencil aria-hidden="true" />{{ $t('globals.messages.edit') }}</Button>
            <ReportMenu :report="report" @saved="(saved) => (report = saved)" @deleted="router.push({ name: 'reports-saved' })" />
          </template>
        </div>
      </div>
    </template>

    <div v-if="draft && !draft.length" class="box flex flex-col items-center gap-5 bg-card p-8 text-center">
      <p class="ui-description">{{ $t('report.startDescription') }}</p>
      <Button type="button" @click="addCard"><Plus aria-hidden="true" />{{ $t('report.card.add') }}</Button>
      <div class="flex max-w-3xl flex-wrap justify-center gap-2">
        <Button v-for="(label, name) in TEMPLATES" :key="name" type="button" variant="outline" size="sm" @click="draft = withKeys(PAGE_CARDS[name](t))">
          {{ $t(label[0], label[1] ?? 1) }}
        </Button>
      </div>
    </div>

    <draggable
      v-else-if="draft"
      v-model="draft"
      item-key="key"
      class="grid gap-5 xl:grid-cols-2"
      handle=".card-handle"
      :animation="reducedMotion === 'reduce' ? 0 : 200"
      ghost-class="drag-ghost"
    >
      <template #item="{ element, index }">
        <div class="min-w-0" :class="{ 'xl:col-span-2': element.wide }">
          <ReportWidget :card="element">
            <template #actions>
              <div class="flex items-center">
                <span class="card-handle hidden cursor-grab p-1.5 text-muted-foreground can-hover:block" :title="$t('globals.messages.dragToReorder')"><GripVertical class="size-4" aria-hidden="true" /></span>
                <Button type="button" variant="ghost" size="icon" class="size-8" :disabled="!index" :aria-label="$t('globals.messages.moveUp')" @click="move(index, -1)"><ArrowUp aria-hidden="true" /></Button>
                <Button type="button" variant="ghost" size="icon" class="size-8" :disabled="index === draft.length - 1" :aria-label="$t('globals.messages.moveDown')" @click="move(index, 1)"><ArrowDown aria-hidden="true" /></Button>
                <Button type="button" variant="ghost" size="icon" class="size-8" :aria-label="$t('report.card.edit')" @click="editing = { card: element, index }"><Pencil aria-hidden="true" /></Button>
                <Button type="button" variant="ghost" size="icon" class="size-8" :aria-label="$t('report.card.remove')" @click="draft = draft.filter((_, i) => i !== index)"><Trash2 aria-hidden="true" /></Button>
              </div>
            </template>
          </ReportWidget>
        </div>
      </template>
    </draggable>

    <div v-else class="grid gap-5 xl:grid-cols-2">
      <div v-for="(card, i) in report.cards" :key="i" class="min-w-0" :class="{ 'xl:col-span-2': card.wide }">
        <ReportWidget :card="card" />
      </div>
    </div>

    <AlertDialog v-model:open="isLeaving">
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{{ $t('report.unsaved.title') }}</AlertDialogTitle>
          <AlertDialogDescription>{{ $t('globals.messages.unsavedChanges') }}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{{ $t('globals.messages.cancel') }}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" @click="leave">{{ $t('globals.messages.leaveWithoutSaving') }}</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
    <CardDialog :card="editing?.card" :is-new="editing?.index === undefined" @close="editing = null" @save="saveCard" />
    <SaveReportDialog :report="toSave" :title="$t('report.new')" @close="toSave = null" @saved="onCreated" />
    <ScheduleDialog v-if="report.id" v-model:open="isScheduling" :report="report" @saved="(schedule) => (report = { ...report, schedule })" />
  </ReportPage>
  <div v-else class="flex h-full items-center justify-center text-muted-foreground">
    <DotLoader />
    <span class="sr-only">{{ $t('globals.terms.loading') }}</span>
  </div>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, onBeforeRouteLeave, onBeforeRouteUpdate, useRoute, useRouter } from 'vue-router'
import { useEventListener, usePreferredReducedMotion } from '@vueuse/core'
import draggable from 'vuedraggable'
import { ArrowDown, ArrowUp, GripVertical, Mail, Pencil, Plus, Trash2 } from 'lucide-vue-next'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle
} from '@shared-ui/components/ui/alert-dialog'
import { Button } from '@shared-ui/components/ui/button'
import { DotLoader } from '@shared-ui/components/ui/loader'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import api from '@main/api'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import CardDialog from '@main/features/reports/CardDialog.vue'
import ReportMenu from '@main/features/reports/ReportMenu.vue'
import ReportPage from '@main/features/reports/ReportPage.vue'
import ReportWidget from '@main/features/reports/ReportWidget.vue'
import SaveReportDialog from '@main/features/reports/SaveReportDialog.vue'
import ScheduleDialog from '@main/features/reports/ScheduleDialog.vue'
import { MAX_CARDS, PAGE_CARDS, VISIBILITY_LABELS, newCard } from '@main/features/reports/cards'
import { sameFilters, useReportFiltersStore } from '@main/stores/reportFilters'

// Each template is a report page, with its label and the label's plural form.
const TEMPLATES = {
  overview: ['globals.terms.overview'],
  conversations: ['globals.terms.conversation', 2],
  responseTimes: ['report.metric.response_time', 2],
  sla: ['globals.terms.sla'],
  csat: ['report.metric.csat_score'],
  agents: ['globals.terms.agent', 2],
  teams: ['globals.terms.team', 2],
  aiAssistant: ['globals.terms.aiAssistant']
}

const props = defineProps({
  // A report's ID, or "new".
  id: { type: String, required: true }
})

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const emitter = useEmitter()
const store = useReportFiltersStore()
const reducedMotion = usePreferredReducedMotion()

const report = ref(null)
// The cards being edited, each with a key that stays with it while it moves.
const draft = ref(null)
const editing = ref(null)
const toSave = ref(null)
const isScheduling = ref(false)
const isLeaving = ref(false)
const isSaving = ref(false)
const error = ref('')
let nextKey = 0
// The page someone tried to open while their changes were not saved.
let destination

const withKeys = (cards) => cards.map((card) => ({ ...card, key: nextKey++ }))
const withoutKeys = (cards) => cards.map((card) => ({ ...card, key: undefined }))

const subtitle = computed(() => {
  if (draft.value) return t('report.editHint')
  const { visibility, owner } = report.value
  return `${t('globals.terms.visibility')}: ${t(VISIBILITY_LABELS[visibility])} · ${owner}`
})

const edit = () => (draft.value = withKeys(report.value.cards))
const addCard = () => (editing.value = { card: newCard() })
const saveCard = (card) => {
  const { index } = editing.value
  if (index === undefined) draft.value = [...draft.value, ...withKeys([card])]
  else draft.value = draft.value.map((current, i) => (i === index ? { ...card, key: current.key } : current))
}
const move = (index, step) => {
  const cards = [...draft.value]
  cards.splice(index + step, 0, ...cards.splice(index, 1))
  draft.value = cards
}

const isChanged = computed(() => {
  if (!draft.value) return false
  if (JSON.stringify(withoutKeys(draft.value)) !== JSON.stringify(report.value.cards)) return true
  // A new report has no saved filters to compare with.
  return Boolean(report.value.id) && !sameFilters(store.query, report.value.filters)
})
const confirmLeaving = (to) => {
  if (!isChanged.value) return true
  destination = to
  isLeaving.value = true
  return false
}
onBeforeRouteLeave(confirmLeaving)
// Changing a filter also changes the route, and stays on this report.
onBeforeRouteUpdate((to) => to.params.id === props.id || confirmLeaving(to))
useEventListener('beforeunload', (event) => isChanged.value && event.preventDefault())
// Clears the cards being edited, so that opening the next page asks nothing.
const closeDraft = (open) => {
  draft.value = null
  report.value = null
  open()
}
const leave = () => closeDraft(() => router.push(destination))

const cancel = () => {
  if (!report.value.id) return closeDraft(() => router.push({ name: 'reports-saved' }))
  draft.value = null
  store.applyQuery(report.value.filters)
}

const save = async () => {
  const saving = draft.value
  const changed = { ...report.value, filters: store.query, cards: withoutKeys(saving) }
  if (!changed.id) {
    toSave.value = changed
    return
  }
  isSaving.value = true
  try {
    const { data } = await api.updateSavedReport(changed.id, changed)
    // Another report can be open by now.
    if (props.id === String(changed.id)) {
      report.value = data.data
      // Changes made while this was being saved stay open for the next save.
      if (draft.value === saving && !editing.value && sameFilters(store.query, changed.filters)) draft.value = null
    }
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description: t('globals.messages.savedSuccessfully') })
  } catch (err) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(err).message })
  } finally {
    isSaving.value = false
  }
}
// Ask Juno can add a card to this report while it is open. Cards being edited keep their changes and get the new one at the end.
const showAddedCard = ({ model, data }) => {
  if (model !== 'saved_report' || data.id !== report.value?.id) return
  report.value = data
  if (draft.value) draft.value = [...draft.value, ...withKeys(data.cards.slice(-1))]
}
onMounted(() => emitter.on(EMITTER_EVENTS.REFRESH_LIST, showAddedCard))
onUnmounted(() => emitter.off(EMITTER_EVENTS.REFRESH_LIST, showAddedCard))

const onCreated = ({ id }) => closeDraft(() => router.replace({ name: 'reports-saved-report', params: { id } }))

watch(
  () => props.id,
  async (id) => {
    // A shared link can carry its own filters, which win over the saved ones.
    const linked = Object.keys(route.query).length > 0
    report.value = null
    draft.value = null
    editing.value = null
    toSave.value = null
    isScheduling.value = false
    error.value = ''
    if (id === 'new') {
      report.value = { filters: {}, cards: [] }
      draft.value = []
      return
    }
    try {
      const { data } = await api.getSavedReport(id)
      if (props.id !== id) return
      if (!linked) store.applyQuery(data.data.filters)
      report.value = data.data
    } catch (err) {
      if (props.id === id) error.value = handleHTTPError(err).message
    }
  },
  { immediate: true }
)
</script>
