<template>
  <div v-if="extras.scheduledAt || showInteractive" class="flex flex-wrap gap-2">
    <span v-if="extras.scheduledAt" :class="CHIP_CLASS">
      <Clock :size="12" aria-hidden="true" />
      <button type="button" class="hover:underline" @click="extras.scheduleDialogOpen = true">
        {{ t('conversation.schedule.willSend', { time: formatFullTimestamp(extras.scheduledAt) }) }}
      </button>
      <button type="button" :aria-label="t('conversation.schedule.clear')" @click="extras.scheduledAt = null">
        <X :size="12" />
      </button>
    </span>
    <span v-if="showInteractive" :class="CHIP_CLASS">
      <ListChecks :size="12" aria-hidden="true" />
      <button type="button" class="hover:underline" @click="extras.interactiveDialogOpen = true">
        {{ summary }}
      </button>
      <button type="button" :aria-label="t('conversation.interactive.clear')" @click="extras.interactive = null">
        <X :size="12" />
      </button>
    </span>
  </div>
</template>

<script setup>
const CHIP_CLASS = 'inline-flex items-center gap-1.5 rounded-full border bg-muted px-2.5 py-1 text-xs'

import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Clock, ListChecks, X } from 'lucide-vue-next'
import { formatFullTimestamp } from '@shared-ui/utils/datetime.js'
import { useReplyExtras } from './useReplyExtras.js'
import { interactiveOptions } from './messaging.js'

const props = defineProps({
  isWhatsApp: { type: Boolean, default: false }
})

const { t } = useI18n()
const { extras } = useReplyExtras()
const showInteractive = computed(() => props.isWhatsApp && !!extras.interactive)
const summary = computed(() => {
  const titles = interactiveOptions(extras.interactive).map((o) => o.title).join(' · ')
  const key = extras.interactive?.type === 'list' ? 'conversation.interactive.summaryList' : 'conversation.interactive.summaryButtons'
  return t(key, { options: titles })
})
</script>
