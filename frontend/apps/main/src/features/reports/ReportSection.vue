<template>
  <section class="box min-w-0 bg-card p-4 md:p-5">
    <div class="mb-4 flex min-h-8 flex-wrap items-center gap-x-1 gap-y-2">
      <h2 class="ui-heading">{{ title }}</h2>
      <HelpTooltip v-if="hint" :text="hint" :label="title" />
      <div v-if="$slots.actions" class="ml-auto"><slot name="actions" /></div>
    </div>
    <slot />
  </section>
</template>

<script setup>
import HelpTooltip from '@main/components/HelpTooltip.vue'

defineProps({
  title: { type: String, required: true },
  hint: { type: String, default: '' }
})
</script>
