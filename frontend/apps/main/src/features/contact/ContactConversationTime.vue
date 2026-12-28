<template>
  <Tooltip>
    <TooltipTrigger asChild>
      <time :datetime="updatedAt" class="whitespace-nowrap text-xs tabular-nums text-muted-foreground">
        {{ getRelativeTime(new Date(updatedAt)) }}
      </time>
    </TooltipTrigger>
    <TooltipContent>
      <p>{{ t('globals.terms.createdAt') }}: {{ formatFullTimestamp(new Date(conversation.created_at)) }}</p>
      <p v-if="conversation.last_message_at">
        {{ t('globals.terms.lastMessageAt') }}: {{ formatFullTimestamp(new Date(conversation.last_message_at)) }}
      </p>
    </TooltipContent>
  </Tooltip>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Tooltip, TooltipContent, TooltipTrigger } from '@shared-ui/components/ui/tooltip'
import { formatFullTimestamp, getRelativeTime } from '@shared-ui/utils/datetime.js'

const props = defineProps({ conversation: { type: Object, required: true } })
const { t } = useI18n()
const updatedAt = computed(() => props.conversation.last_message_at || props.conversation.created_at)
</script>
