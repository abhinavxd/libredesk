<template>
  <div v-if="shown.length" :class="PLACE_CLASS[place]">
    <template v-for="(field, index) in shown" :key="field.key">
      <Badge v-if="field.key === 'status'" variant="secondary" class="shrink-0 px-1.5 py-0 font-normal">{{ conversation.status }}</Badge>

      <Tooltip v-else-if="field.key === 'channel'">
        <TooltipTrigger as-child>
          <component
            :is="channelIcon"
            class="size-3 shrink-0 text-muted-foreground"
            :size="12"
            :stroke-width="2"
            role="img"
            :aria-label="conversation.inbox_name"
          />
        </TooltipTrigger>
        <TooltipContent>{{ conversation.inbox_name }}</TooltipContent>
      </Tooltip>

      <ConversationSlaDeadline v-else-if="field.key === 'sla'" :deadlines="pendingSlaDeadlines" />

      <PriorityMarker v-else-if="field.key === 'priority'" :priority="conversation.priority" :size="12" />

      <Tooltip v-else-if="field.key === 'waiting_since'">
        <TooltipTrigger as-child>
          <span class="inline-flex shrink-0 items-center gap-0.5 whitespace-nowrap text-xs text-muted-foreground tabular-nums">
            <span class="inline-flex size-3 shrink-0 items-center justify-center" aria-hidden="true">
              <Hourglass class="size-2.5" :size="10" :stroke-width="2.4" />
            </span>
            <span class="sr-only">{{ t('globals.terms.waiting') }}</span>
            <span>{{ relativeTime(conversation.waiting_since) }}</span>
            <!-- Keeps the waiting time apart from the time of the last message, which follows it. -->
            <span v-if="place === 'top' && index === shown.length - 1 && conversation.last_message_at" class="ml-0.5" aria-hidden="true">·</span>
          </span>
        </TooltipTrigger>
        <TooltipContent>
          <p>{{ t('globals.terms.waitingSince') }}</p>
          <p>{{ formatFullTimestamp(conversation.waiting_since) }}</p>
        </TooltipContent>
      </Tooltip>

      <span v-else class="min-w-0 truncate text-xs text-muted-foreground" :title="field.title">{{ field.text }}</span>
    </template>
  </div>
</template>

<script setup>
const PLACE_CLASS = {
  // Icons that do not fit wrap to a second row, which stays hidden.
  top: 'flex max-h-[18px] min-w-0 flex-wrap content-start items-center justify-end gap-1 overflow-hidden',
  // Columns share the width, so a long text shortens before a short one does.
  bottom: 'grid h-[18px] auto-cols-[minmax(0,max-content)] grid-flow-col items-center justify-start gap-2'
}
// The value alone does not say what these are.
const LABELED_TYPES = ['number', 'date', 'checkbox']

import { computed, toRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { Hourglass } from 'lucide-vue-next'
import { formatFullTimestamp } from '@shared-ui/utils/datetime.js'
import { Badge } from '@shared-ui/components/ui/badge'
import { Tooltip, TooltipContent, TooltipTrigger } from '@shared-ui/components/ui/tooltip'
import { CONVERSATION_DEFAULT_STATUSES } from '@main/constants/conversation'
import PriorityMarker from '@main/features/conversation/PriorityMarker.vue'
import ConversationSlaDeadline from '@main/features/conversation/list/ConversationSlaDeadline.vue'
import { MAX_CARD_TEXTS } from '@main/features/conversation/list/listFields'
import { useConversationRow } from '@main/features/conversation/list/useConversationRow'

const props = defineProps({
  conversation: { type: Object, required: true },
  fields: { type: Array, required: true },
  // 'top' is next to the contact name and 'bottom' is under the message.
  place: { type: String, required: true },
  // The status is worth showing only in a list that mixes statuses.
  showsStatus: { type: Boolean, default: false }
})

const { t } = useI18n()
const {
  channelIcon,
  pendingSlaDeadlines,
  isAwaitingResponse,
  relativeTime,
  agentName,
  teamName,
  snoozedUntil,
  attributeText
} = useConversationRow(toRef(props, 'conversation'))

const MARK_HAS_VALUE = {
  status: () =>
    props.showsStatus && props.conversation.status !== CONVERSATION_DEFAULT_STATUSES.OPEN,
  channel: () => true,
  sla: () => pendingSlaDeadlines.value.length > 0,
  priority: () => Boolean(props.conversation.priority),
  waiting_since: () => isAwaitingResponse.value
}

const labeled = (field, value) => (value ? `${field.label}: ${value}` : '')

const textOf = (field) => {
  const { conversation } = props
  if (field.attribute) {
    const value = attributeText(field)
    return LABELED_TYPES.includes(field.attribute.data_type) ? labeled(field, value) : value
  }
  if (field.time) return labeled(field, relativeTime(conversation[field.key]))
  switch (field.key) {
    case 'assignee':
      return agentName.value
    case 'team':
      return teamName.value
    case 'inbox':
      return conversation.inbox_name
    case 'email':
      return conversation.contact.email
    case 'reference_number':
      return `#${conversation.reference_number}`
    case 'snoozed_until':
      return labeled(field, snoozedUntil.value)
    case 'tags': {
      const [first, ...rest] = conversation.tags || []
      if (!first) return ''
      return rest.length ? `${first} +${rest.length}` : first
    }
    default:
      return ''
  }
}

const titleOf = (field, text) => {
  if (field.key === 'tags') return props.conversation.tags.join(', ')
  if (field.time) return `${field.label}: ${formatFullTimestamp(props.conversation[field.key])}`
  return text.startsWith(field.label) ? text : `${field.label}: ${text}`
}

// Fields without a value make room for the next ones. Icons always fit, and texts stop at MAX_CARD_TEXTS.
const shown = computed(() => {
  let texts = 0
  return props.fields.flatMap((field) => {
    if (field.mark) return MARK_HAS_VALUE[field.key]() ? field : []
    if (texts === MAX_CARD_TEXTS) return []
    const text = textOf(field)
    if (!text) return []
    texts++
    return { ...field, text, title: titleOf(field, text) }
  })
})
</script>
