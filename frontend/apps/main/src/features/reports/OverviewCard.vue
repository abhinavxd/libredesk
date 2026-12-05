<template>
  <div class="flex flex-1 flex-col gap-4 box p-5">
    <div class="flex items-center justify-between">
      <div class="flex items-center gap-2">
        <h3 class="ui-heading">{{ title }}</h3>
        <LiveBadge v-if="live" />
      </div>
      <slot name="header-right"></slot>
    </div>
    <div :class="gridClass">
      <div
        v-for="(item, key) in filteredCounts"
        :key="key"
        class="flex flex-col items-center gap-1 text-center"
      >
        <span :class="valueClass">{{ item }}</span>
        <span class="text-xs text-muted-foreground">{{ labels[key] }}</span>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import LiveBadge from './LiveBadge.vue'

const props = defineProps({
  counts: { type: Object, required: true },
  labels: { type: Object, required: true },
  title: { type: String, required: true },
  size: { type: String, default: 'default' }, // 'default' | 'large'
  columns: { type: Number, default: 4 },
  // Shows the "Live" badge for counts that reflect the current state, not the date range.
  live: { type: Boolean, default: false }
})

// Filter out counts that don't have a label
const filteredCounts = computed(() => {
  return Object.fromEntries(Object.entries(props.counts).filter(([key]) => props.labels[key]))
})

const gridClass = computed(() => {
  const cols = {
    2: 'grid-cols-1 sm:grid-cols-2',
    3: 'grid-cols-1 sm:grid-cols-3',
    4: 'grid-cols-1 sm:grid-cols-2 md:grid-cols-4',
    5: 'grid-cols-1 sm:grid-cols-2 md:grid-cols-5'
  }
  return `grid gap-6 ${cols[props.columns] || cols[4]}`
})

const valueClass = computed(() => {
  const sizes = {
    default: 'text-2xl font-bold tabular-nums',
    large: 'text-3xl font-bold tracking-tight tabular-nums'
  }
  return sizes[props.size] || sizes.default
})
</script>
