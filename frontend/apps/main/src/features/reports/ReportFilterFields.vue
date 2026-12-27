<template>
  <div v-for="name in visible" :key="name" role="group" :aria-label="labels[name]" class="space-y-1.5">
    <Label>{{ labels[name] }}</Label>
    <SelectTeamCombobox v-if="name === 'teams' && canReadAll" v-model="values.teams" multiple />
    <SelectAgentCombobox v-else-if="name === 'agents'" v-model="values.agents" multiple include-disabled />
    <SelectTagCombobox v-else-if="name === 'tags'" v-model="values.tags" multiple value-field="id" />
    <template v-else-if="name === 'words'">
      <TagsInput
        :model-value="values.words"
        :max="MAX_WORDS"
        add-on-blur
        class="min-h-9 gap-1 px-2 py-0.5"
        @update:model-value="setWords"
      >
        <TagsInputItem v-for="word in values.words" :key="word" :value="word">
          <TagsInputItemText />
          <TagsInputItemDelete type="button" />
        </TagsInputItem>
        <TagsInputInput class="min-w-24 flex-1 px-1" :placeholder="$t('report.wordsPlaceholder')" :aria-label="labels.words" />
      </TagsInput>
      <p class="text-xs text-muted-foreground">{{ $t('report.wordsHint') }}</p>
    </template>
    <SelectTag v-else v-model="values[name]" :items="options[name]" :placeholder="$t('globals.messages.all')" />
  </div>
</template>

<script setup>
import { computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { Label } from '@shared-ui/components/ui/label'
import { SelectTag } from '@shared-ui/components/ui/select'
import {
  TagsInput,
  TagsInputInput,
  TagsInputItem,
  TagsInputItemDelete,
  TagsInputItemText
} from '@shared-ui/components/ui/tags-input'
import SelectAgentCombobox from '@main/components/combobox/SelectAgentCombobox.vue'
import SelectTagCombobox from '@main/components/combobox/SelectTagCombobox.vue'
import SelectTeamCombobox from '@main/components/combobox/SelectTeamCombobox.vue'
import { useConversationStore } from '@main/stores/conversation'
import { useInboxStore } from '@main/stores/inbox'
import { useUserStore } from '@main/stores/user'
import { CHANNEL_LABELS, FILTER_LABELS } from './groups'

const MAX_WORDS = 10
const MIN_WORD_LENGTH = 3

const props = defineProps({
  filters: { type: Array, required: true }
})
// A reactive object with one list for each filter.
const values = defineModel({ type: Object, required: true })

const { t } = useI18n()
const inboxStore = useInboxStore()
const conversationStore = useConversationStore()
const userStore = useUserStore()

// Team leads choose from their own teams.
const canReadAll = computed(() => userStore.can('reports:manage'))

// Searching customer messages needs the permission to read them. Words that are already set stay so they can be removed.
const visible = computed(() =>
  props.filters.filter((name) => name !== 'words' || userStore.can('messages:read') || values.value.words.length)
)

const labels = computed(() =>
  Object.fromEntries(props.filters.map((name) => [name, t(FILTER_LABELS[name], ['channels', 'words'].includes(name) ? 1 : 2)]))
)

const options = computed(() => ({
  teams: userStore.teams.map(({ id, name }) => ({ value: String(id), label: name })),
  inboxes: inboxStore.options,
  channels: Object.keys(CHANNEL_LABELS).map((value) => ({ value, label: t(CHANNEL_LABELS[value]) })),
  priorities: conversationStore.priorityOptions.map(({ value, label }) => ({ value: String(value), label }))
}))

const setWords = (words) => {
  values.value.words = words.flatMap((word) => word.split(',')).map((word) => word.trim()).filter((word) => [...word].length >= MIN_WORD_LENGTH)
}

onMounted(() => {
  if (props.filters.includes('inboxes')) inboxStore.fetchInboxes()
  if (props.filters.includes('priorities')) conversationStore.fetchPriorities()
})
</script>
