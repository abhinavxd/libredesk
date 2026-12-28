<template>
  <Tabs :model-value="tab" @update:model-value="setTab">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <SlidingTabsList :value="tab">
        <TabsTrigger
          v-for="item in tabs"
          :key="item.value"
          :value="item.value"
          class="relative gap-1.5 data-[state=active]:bg-transparent data-[state=active]:shadow-none"
        >
          {{ item.label }}
          <span v-if="item.count" class="text-xs tabular-nums text-muted-foreground">{{ item.count }}</span>
        </TabsTrigger>
      </SlidingTabsList>

      <Select v-if="tab === 'conversations' && allCount" v-model="status">
        <SelectTrigger class="w-auto min-w-36 max-w-full" :aria-label="t('globals.terms.status')">
          <SelectValue>
            <span class="text-muted-foreground">{{ t('globals.terms.status') }}:</span>
            {{ selectedStatusName }}
          </SelectValue>
        </SelectTrigger>
        <SelectContent align="end">
          <SelectItem v-for="option in statusOptions" :key="option.value" :value="option.value">
            {{ option.label }}
            <span class="ml-1 text-xs tabular-nums text-muted-foreground">{{ option.count }}</span>
          </SelectItem>
        </SelectContent>
      </Select>
      <Button
        v-else-if="tab === 'notes' && userStore.can('contact_notes:write')"
        type="button"
        variant="outline"
        @click="startNote"
      >
        <Plus aria-hidden="true" />
        {{ t('contact.newNote') }}
      </Button>
    </div>

    <TabsContent v-if="canReadConversations" value="conversations" class="mt-4">
      <ContactConversations
        :conversations="conversations"
        :remaining="remaining"
        :is-loading="isLoading"
        :has-failed="hasFailed"
        @load-more="loadMore"
        @reload="reload"
      />
    </TabsContent>

    <!-- Hidden tabs stay mounted so a half written note or edit survives a tab change. -->
    <TabsContent v-if="canReadNotes" value="notes" force-mount class="mt-4">
      <ContactNotes :contact-id="contactId" :show-add-button="false" @count="notesCount = $event" />
    </TabsContent>

    <TabsContent value="details" force-mount class="mt-6">
      <slot name="details" />
    </TabsContent>
  </Tabs>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { Plus } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@shared-ui/components/ui/select'
import { Tabs, TabsContent, TabsTrigger } from '@shared-ui/components/ui/tabs'
import SlidingTabsList from '@main/components/SlidingTabsList.vue'
import { useEmitter } from '@main/composables/useEmitter'
import { CONTACT_ACTIONS, EMITTER_EVENTS } from '@main/constants/emitterEvents'
import { useUserStore } from '@main/stores/user'
import ContactConversations from './ContactConversations.vue'
import ContactNotes from './ContactNotes.vue'
import { ALL_STATUSES, useContactConversations } from './useContactConversations.js'

const props = defineProps({ contactId: { type: Number, required: true } })

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const emitter = useEmitter()
const userStore = useUserStore()
const { conversations, statuses, status, allCount, remaining, isLoading, hasFailed, reload, loadMore } =
  useContactConversations(props.contactId)
const notesCount = ref(0)

const canReadConversations = computed(() => userStore.can('conversations:read'))
const canReadNotes = computed(() => userStore.can('contact_notes:read'))

const tabs = computed(() =>
  [
    canReadConversations.value && {
      value: 'conversations',
      label: t('globals.terms.conversation', 2),
      count: allCount.value
    },
    canReadNotes.value && { value: 'notes', label: t('globals.terms.note', 2), count: notesCount.value },
    { value: 'details', label: t('copilot.details') }
  ].filter(Boolean)
)
const tab = computed(
  () => (tabs.value.find(({ value }) => value === route.query.tab) || tabs.value[0]).value
)
const setTab = (value) => router.replace({ query: { ...route.query, tab: value } })

const statusOptions = computed(() => [
  { value: ALL_STATUSES, label: t('globals.messages.all'), count: allCount.value },
  ...statuses.value.map(({ id, name, count }) => ({ value: String(id), label: name, count }))
])
const selectedStatusName = computed(
  () => statusOptions.value.find(({ value }) => value === status.value)?.label
)

const startNote = () => emitter.emit(EMITTER_EVENTS.CONTACT_ACTION, CONTACT_ACTIONS.ADD_NOTE)
const onContactAction = (action) => {
  if (action === CONTACT_ACTIONS.ADD_NOTE && canReadNotes.value) setTab('notes')
}

const onRefreshList = ({ model }) => {
  if (model === 'conversations' && canReadConversations.value) reload()
}

onMounted(() => {
  emitter.on(EMITTER_EVENTS.CONTACT_ACTION, onContactAction)
  emitter.on(EMITTER_EVENTS.REFRESH_LIST, onRefreshList)
  if (canReadConversations.value) reload()
})
onUnmounted(() => {
  emitter.off(EMITTER_EVENTS.CONTACT_ACTION, onContactAction)
  emitter.off(EMITTER_EVENTS.REFRESH_LIST, onRefreshList)
})
</script>
