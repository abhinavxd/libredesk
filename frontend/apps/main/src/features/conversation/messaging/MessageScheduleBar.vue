<template>
  <div class="mt-2 flex flex-wrap items-center gap-2 text-xs text-muted-foreground" role="status">
    <Clock :size="12" aria-hidden="true" />
    <span>{{ t('conversation.schedule.scheduledFor', { time: formatFullTimestamp(message.scheduled_at) }) }}</span>
    <span class="flex gap-1">
      <Button variant="ghost" size="sm" class="h-6 px-2 text-xs" :disabled="busy" @click="sendNow">
        {{ t('conversation.schedule.sendNow') }}
      </Button>
      <Button
        variant="ghost"
        size="sm"
        class="h-6 px-2 text-xs text-destructive hover:text-destructive"
        :disabled="busy"
        @click="cancel"
      >
        {{ t('conversation.schedule.cancel') }}
      </Button>
    </span>
  </div>
</template>

<script setup>
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Clock } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { formatFullTimestamp } from '@shared-ui/utils/datetime.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import api from '@main/api'

const props = defineProps({
  message: { type: Object, required: true }
})

const { t } = useI18n()
const emitter = useEmitter()
const busy = ref(false)

const run = async (call, done) => {
  busy.value = true
  try {
    await call(props.message.conversation_uuid, props.message.uuid)
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description: done })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(error).message })
  } finally {
    busy.value = false
  }
}

const sendNow = () => run(api.sendScheduledMessageNow, t('conversation.schedule.sendingNow'))
const cancel = () => run(api.cancelScheduledMessage, t('conversation.schedule.cancelled'))
</script>
