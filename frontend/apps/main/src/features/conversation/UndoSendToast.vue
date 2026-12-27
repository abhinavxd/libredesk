<template>
  <div class="flex w-full items-center justify-between gap-4">
    <span class="text-sm">{{ $t('replyBox.replySent') }}</span>
    <Button type="button" size="sm" class="h-7 px-2.5" @click="emit('undo')">
      {{ $t('globals.messages.undo') }}
    </Button>
  </div>
</template>

<script setup>
import { Button } from '@shared-ui/components/ui/button'

const emit = defineEmits(['undo'])
</script>
