<template>
  <div class="flex w-full items-center justify-between gap-4 p-3">
    <span class="text-sm tabular-nums">
      {{ $t('replyBox.sendingIn', { number: referenceNumber, seconds: secondsLeft }) }}
    </span>
    <Button type="button" size="sm" @click="emit('undo')">
      {{ $t('globals.messages.undo') }}
    </Button>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useNow } from '@vueuse/core'
import { Button } from '@shared-ui/components/ui/button'

const props = defineProps({
  referenceNumber: { type: String, required: true },
  sendAt: { type: Number, required: true }
})
const emit = defineEmits(['undo'])

const now = useNow({ interval: 200 })
const secondsLeft = computed(() => Math.max(0, Math.ceil((props.sendAt - now.value) / 1000)))
</script>
