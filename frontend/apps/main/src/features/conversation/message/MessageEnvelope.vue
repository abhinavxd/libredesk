<template>
  <div class="mb-1 min-w-0 space-y-1 text-xs [overflow-wrap:anywhere]">
    <p v-if="message.meta?.subject" class="text-foreground">
      {{ message.meta.subject }}
    </p>
    <div class="space-y-0.5">
      <p v-if="senderHeader && senderAddress" class="flex flex-wrap items-center gap-x-1">
        <span class="text-muted-foreground">From:</span>
        <span>{{ senderAddress }}</span>
        <span class="text-muted-foreground" aria-hidden="true">·</span>
        <Tooltip>
          <TooltipTrigger as-child>
            <button
              type="button"
              class="inline-flex items-center gap-1 rounded text-left text-warning-600 underline decoration-warning/40 underline-offset-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <TriangleAlert class="size-3.5 shrink-0" aria-hidden="true" />
              {{ $t('globals.messages.sentBy', { address: message.meta?.from?.join(', ') }) }}
            </button>
          </TooltipTrigger>
          <TooltipContent side="top" align="start" class="max-w-72 text-xs leading-relaxed">
            {{ $t('conversation.originalSenderWarning', { header: senderHeader }) }}
          </TooltipContent>
        </Tooltip>
      </p>
      <p v-else-if="message.meta?.from?.length">
        <span class="text-muted-foreground">From:</span> {{ message.meta.from.join(', ') }}
      </p>
      <p v-if="message.meta?.to?.length">
        <span class="text-muted-foreground">To:</span> {{ message.meta.to.join(', ') }}
      </p>
      <p v-if="message.meta?.cc?.length">
        <span class="text-muted-foreground">Cc:</span> {{ message.meta.cc.join(', ') }}
      </p>
      <p v-if="message.meta?.bcc?.length">
        <span class="text-muted-foreground">Bcc:</span> {{ message.meta.bcc.join(', ') }}
      </p>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { TriangleAlert } from 'lucide-vue-next'
import { Tooltip, TooltipContent, TooltipTrigger } from '@shared-ui/components/ui/tooltip'

const props = defineProps({
  message: {
    type: Object,
    required: true
  }
})
const senderAddress = computed(() => props.message.meta?.contact_address)
const senderHeader = computed(() => props.message.meta?.contact_header)
</script>
