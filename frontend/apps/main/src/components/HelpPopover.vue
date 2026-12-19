<template>
  <Popover>
    <PopoverTrigger as-child>
      <Button
        type="button"
        variant="ghost"
        size="icon"
        class="size-7 text-muted-foreground"
        :title="label"
        :aria-label="label || $t('globals.terms.help')"
      >
        <slot name="icon">
          <CircleHelp aria-hidden="true" />
        </slot>
      </Button>
    </PopoverTrigger>
    <PopoverContent align="start" class="w-[28rem] max-w-[calc(100vw-2rem)]">
      <slot>
        <p class="text-xs leading-relaxed">{{ text }}</p>
      </slot>
    </PopoverContent>
  </Popover>
</template>

<script setup>
import { Button } from '@shared-ui/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger } from '@shared-ui/components/ui/popover'
import { CircleHelp } from 'lucide-vue-next'

defineProps({
  text: String,
  label: String
})
</script>
