<template>
  <div class="contents">
    <Tooltip v-if="card.channel">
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
    <ConversationSlaDeadline :deadlines="pendingSlaDeadlines" />
    <PriorityMarker :priority="conversation.priority" :size="12" />
  </div>
</template>

<script setup>
import { toRef } from 'vue'
import { Tooltip, TooltipContent, TooltipTrigger } from '@shared-ui/components/ui/tooltip'
import PriorityMarker from '@main/features/conversation/PriorityMarker.vue'
import ConversationSlaDeadline from '@main/features/conversation/list/ConversationSlaDeadline.vue'
import { useConversationRow } from '@main/features/conversation/list/useConversationRow'

const props = defineProps({
  conversation: { type: Object, required: true },
  // From useConversationListDisplay.
  card: { type: Object, required: true }
})

const { channelIcon, pendingSlaDeadlines } = useConversationRow(toRef(props, 'conversation'))
</script>
