<template>
  <TooltipProvider :delay-duration="150">
    <Toaster
      class="pointer-events-auto"
      position="top-center"
      close-button
      :expand="heldReplyStore.hasHeld"
      :visible-toasts="heldReplyStore.hasHeld ? 10 : 3"
      :theme="mode === 'auto' ? 'system' : mode"
    />
    <RouterView />
  </TooltipProvider>
</template>

<script setup>
import { useColorMode } from '@vueuse/core'
import { RouterView } from 'vue-router'
import { Toaster } from '@shared-ui/components/ui/sonner'
import { TooltipProvider } from '@shared-ui/components/ui/tooltip'
import { useHeldReplyStore } from '@main/stores/heldReply'

const mode = useColorMode()
// Other toasts must not cover or push out the Undo button of a waiting reply.
const heldReplyStore = useHeldReplyStore()
</script>
