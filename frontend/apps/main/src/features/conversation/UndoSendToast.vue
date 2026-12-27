<template>
  <div class="flex w-full items-center justify-between gap-4">
    <!-- One line, only the name gets shorter. -->
    <i18n-t
      keypath="replyBox.sendingIn"
      tag="span"
      class="flex min-w-0 whitespace-pre text-sm tabular-nums"
    >
      <template #name>
        <span class="truncate">{{ contactName }}</span>
      </template>
      <template #seconds>{{ secondsLeft }}</template>
    </i18n-t>
    <Button type="button" size="sm" class="shrink-0" @click="emit('undo')">
      {{ $t('globals.messages.undo') }}
    </Button>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useNow } from '@vueuse/core'
import { Button } from '@shared-ui/components/ui/button'

const props = defineProps({
  contactName: { type: String, required: true },
  sendAt: { type: Number, required: true }
})
const emit = defineEmits(['undo'])

const now = useNow({ interval: 200 })
const secondsLeft = computed(() => Math.max(0, Math.ceil((props.sendAt - now.value) / 1000)))
</script>
