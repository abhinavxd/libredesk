<template>
  <div
    v-if="groups.length || reactable"
    class="flex items-center gap-1 -mt-1"
    :class="isOutgoing ? 'flex-row-reverse lg:pr-10' : 'lg:pl-10'"
  >
    <Tooltip v-for="g in groups" :key="g.emoji">
      <TooltipTrigger as-child>
        <span
          class="inline-flex items-center gap-0.5 rounded-full border bg-background px-1.5 py-0.5 text-xs shadow-sm"
          :aria-label="t('conversation.reaction.label', { emoji: g.emoji, names: g.names.join(', ') })"
        >
          <span>{{ g.emoji }}</span>
          <span v-if="g.count > 1" class="text-muted-foreground">{{ g.count }}</span>
        </span>
      </TooltipTrigger>
      <TooltipContent>
        <p>{{ g.names.join(', ') }}</p>
      </TooltipContent>
    </Tooltip>

    <Popover v-if="reactable" v-model:open="open">
      <PopoverTrigger as-child>
        <Button
          variant="ghost"
          size="sm"
          class="h-6 w-6 p-0 text-muted-foreground transition-opacity can-hover:opacity-0 can-hover:group-hover/message:opacity-100 focus-visible:opacity-100"
          :class="{ '!opacity-100': open }"
          :aria-label="t('conversation.reaction.add')"
        >
          <SmilePlus :size="14" />
        </Button>
      </PopoverTrigger>
      <PopoverContent class="w-auto p-1" :align="isOutgoing ? 'end' : 'start'">
        <div class="flex items-center gap-0.5">
          <button
            v-for="emoji in QUICK_REACTIONS"
            :key="emoji"
            type="button"
            class="rounded-md px-1.5 py-1 text-lg hover:bg-accent disabled:opacity-50"
            :class="{ 'bg-accent': emoji === current }"
            :disabled="busy"
            :aria-label="emoji"
            :aria-pressed="emoji === current"
            @click="react(emoji === current ? '' : emoji)"
          >
            {{ emoji }}
          </button>
          <Button
            v-if="current"
            variant="ghost"
            size="sm"
            class="ml-1 h-8 px-2 text-xs"
            :disabled="busy"
            @click="react('')"
          >
            {{ t('conversation.reaction.remove') }}
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  </div>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { SmilePlus } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger } from '@shared-ui/components/ui/popover'
import { Tooltip, TooltipContent, TooltipTrigger } from '@shared-ui/components/ui/tooltip'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import api from '@main/api'
import { QUICK_REACTIONS, businessReaction, canReact, groupReactions } from './messaging.js'

const props = defineProps({
  message: { type: Object, required: true },
  channel: { type: String, default: '' },
  isOutgoing: { type: Boolean, default: false }
})

const { t } = useI18n()
const emitter = useEmitter()
const open = ref(false)
const busy = ref(false)

const groups = computed(() => groupReactions(props.message.reactions))
const current = computed(() => businessReaction(props.message.reactions))
const reactable = computed(() => canReact(props.message, props.channel))

const react = async (emoji) => {
  busy.value = true
  try {
    await api.setMessageReaction(props.message.conversation_uuid, props.message.uuid, emoji)
    open.value = false
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(error).message })
  } finally {
    busy.value = false
  }
}
</script>
