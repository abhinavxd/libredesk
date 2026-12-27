<template>
  <div class="h-full overflow-y-auto">
    <DrilldownProvider :params="params ?? store.params" :personal="personal">
      <div class="mx-auto w-full max-w-[1600px] space-y-5 p-4 md:p-6">
        <slot name="header" />
        <ReportFilterBar :filters="filters" :dates="dates" :statistics="statistics" :business-hours="businessHours">
          <slot name="toolbar" />
          <Button v-if="cards" type="button" variant="outline" @click="toSave = { filters: ownFilters, cards }">
            <BookmarkPlus aria-hidden="true" />
            {{ $t('report.saveAs') }}
          </Button>
          <Button v-if="canAsk" type="button" variant="outline" @click="isAskOpen = true">
            <JunoIcon class="text-primary" />
            {{ $t('globals.messages.askJuno') }}
          </Button>
        </ReportFilterBar>
        <slot />
      </div>
    </DrilldownProvider>
    <AskSheet v-if="canAsk" v-model:open="isAskOpen" :page="title || pageTitle" :filters="ownFilters" />
    <SaveReportDialog :report="toSave" :title="$t('report.saveAs')" @close="toSave = null" @saved="openSaved" />
  </div>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { BookmarkPlus } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { REPORT_READERS } from '@main/constants/navigation'
import JunoIcon from '@main/features/conversation/sidebar/JunoIcon.vue'
import { useReportChatStore } from '@main/stores/reportChats'
import { LISTS, sameFilters, useReportFiltersStore } from '@main/stores/reportFilters'
import { useUserStore } from '@main/stores/user'
import AskSheet from './AskSheet.vue'
import DrilldownProvider from './DrilldownProvider.vue'
import ReportFilterBar from './ReportFilterBar.vue'
import SaveReportDialog from './SaveReportDialog.vue'

const props = defineProps({
  filters: { type: Array, default: () => ['teams', 'agents', 'inboxes', 'channels', 'tags', 'priorities', 'words'] },
  dates: { type: Boolean, default: true },
  statistics: { type: Boolean, default: false },
  businessHours: { type: Boolean, default: false },
  // Lists the signed-in agent's own conversations.
  personal: { type: Boolean, default: false },
  // Replaces the chosen filters on pages that show only part of them.
  params: { type: Object, default: null },
  // Filters the page always has, such as the agent it is about.
  fixedFilters: { type: Object, default: () => ({}) },
  // What the page shows as cards, for pages that can be saved as a report.
  cards: { type: Array, default: null },
  // Names the page when its route does not.
  title: { type: String, default: '' }
})

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const store = useReportFiltersStore()
const chats = useReportChatStore()
const { can } = useUserStore()
const page = route.name
const pageTitle = t(route.meta.titleKey, route.meta.titleCount || 1)

const isAskOpen = ref(false)
const toSave = ref(null)
const canAsk = computed(() => can(REPORT_READERS) && chats.enabled)

// A filter chosen on another report has no control here, so it does not apply.
const ownFilters = computed(() => ({
  ...Object.fromEntries(Object.entries(store.query).filter(([name]) => !LISTS.includes(name) || props.filters.includes(name))),
  ...props.fixedFilters
}))

const openSaved = ({ id }) => router.push({ name: 'reports-saved-report', params: { id } })

// A link's own filters win. A plain link to another report keeps the filters already chosen.
watch(
  () => route.query,
  (query) => {
    if (route.name === page && Object.keys(query).length && !sameFilters(query, store.query)) store.applyQuery(query)
  },
  { immediate: true }
)

// The dates are always in the URL, so going back to a page also brings back its default filters.
watch(
  [() => store.query, () => route.query],
  ([query, current]) => {
    if (route.name !== page || (Object.keys(current).length && sameFilters(query, current))) return
    router.replace({ query: query.from ? query : { range: store.state.range, ...query } })
  },
  { immediate: true }
)
</script>
