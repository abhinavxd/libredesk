<script setup>
import { computed } from 'vue'
import { TabsIndicator, TabsList } from 'radix-vue'
import { cn } from '../../../lib/utils'

const props = defineProps({
  loop: { type: Boolean, required: false },
  asChild: { type: Boolean, required: false },
  as: { type: null, required: false },
  highlight: { type: Boolean, required: false, default: true },
  class: { type: null, required: false }
})

const delegatedProps = computed(() => {
  const { class: _, highlight: __, ...delegated } = props

  return delegated
})
</script>

<template>
  <TabsList
    v-bind="delegatedProps"
    :class="
      cn(
        'relative inline-flex h-9 items-center justify-center rounded-lg bg-muted p-1 text-muted-foreground',
        props.class
      )
    "
  >
    <TabsIndicator
      v-if="highlight"
      class="absolute inset-y-1 left-0 w-[--radix-tabs-indicator-size] translate-x-[--radix-tabs-indicator-position] rounded-md bg-background shadow transition-[width,transform] duration-200 ease-out motion-reduce:transition-none"
    />
    <slot />
  </TabsList>
</template>
