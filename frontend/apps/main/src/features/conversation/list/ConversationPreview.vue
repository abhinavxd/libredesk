<template>
  <span v-if="isTyping" class="italic text-foreground">{{ $t('globals.terms.typing') }}</span>
  <template v-else-if="hasDraft && !isCurrent">
    <span class="font-medium text-foreground">{{ $t('globals.terms.draft') }}:</span>
    {{ draftPreview }}
  </template>
  <template v-else>
    <Reply
      v-if="conversation.last_message_sender === 'agent'"
      class="size-3 text-success inline-block align-[-2px] mr-0.5"
      :size="12"
      :stroke-width="2"
      aria-hidden="true"
    />{{ lastMessage }}
  </template>
</template>

<script setup>
import { toRef } from 'vue'
import { Reply } from 'lucide-vue-next'
import { useConversationRow } from '@main/features/conversation/list/useConversationRow'

const props = defineProps({
  conversation: { type: Object, required: true },
  isCurrent: { type: Boolean, default: false }
})

const { isTyping, hasDraft, draftPreview, lastMessage } = useConversationRow(
  toRef(props, 'conversation')
)
</script>
