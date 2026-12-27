<template>
  <Tooltip v-model:open="isOpen" disable-closing-trigger>
    <TooltipTrigger as-child>
      <!-- Touch screens have no hover, so a tap opens it too. -->
      <Button type="button" variant="ghost" size="icon" class="size-7 cursor-help text-muted-foreground/70" :aria-label="label" @click="isOpen = true">
        <CircleHelp aria-hidden="true" />
      </Button>
    </TooltipTrigger>
    <TooltipContent class="leading-relaxed">{{ text }}</TooltipContent>
  </Tooltip>
</template>

<script setup>
import { ref } from 'vue'
import { CircleHelp } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@shared-ui/components/ui/tooltip'

defineProps({
  text: { type: String, required: true },
  label: { type: String, required: true }
})

const isOpen = ref(false)
</script>
