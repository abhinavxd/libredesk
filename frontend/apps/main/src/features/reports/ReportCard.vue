<template>
  <section class="box flex min-w-0 flex-col bg-card p-4 md:p-5">
    <div class="mb-4 flex min-h-8 flex-wrap items-center gap-x-1 gap-y-2">
      <h2 class="ui-heading">{{ title }}</h2>
      <HelpTooltip v-if="hint" :text="hint" :label="title" />
      <div v-if="$slots.actions" class="ml-auto flex flex-wrap items-center gap-2"><slot name="actions" /></div>
    </div>
    <ReportState :report="report" :empty="empty" :height="height">
      <slot />
    </ReportState>
  </section>
</template>

<script setup>
import HelpTooltip from '@main/components/HelpTooltip.vue'
import ReportState from './ReportState.vue'

defineProps({
  title: { type: String, required: true },
  hint: { type: String, default: '' },
  report: { type: Object, required: true },
  empty: { type: Boolean, default: false },
  height: { type: String, default: 'min-h-52' }
})
</script>
