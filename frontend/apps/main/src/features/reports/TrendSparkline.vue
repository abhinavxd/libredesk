<template>
  <svg viewBox="0 0 100 24" preserveAspectRatio="none" class="mt-1 h-6 w-full text-primary" aria-hidden="true">
    <path
      :d="path"
      fill="none"
      stroke="currentColor"
      stroke-width="1.5"
      stroke-linejoin="round"
      stroke-linecap="round"
      vector-effect="non-scaling-stroke"
    />
  </svg>
</template>

<script setup>
import { computed } from 'vue'

const props = defineProps({
  values: { type: Array, required: true }
})

const path = computed(() => {
  const measured = props.values.filter((value) => value !== null)
  if (measured.length < 2) return ''
  const max = Math.max(...measured) || 1
  const step = 100 / (props.values.length - 1)
  let started = false
  return props.values
    .map((value, i) => {
      if (value === null) return ''
      const command = `${started ? 'L' : 'M'}${(i * step).toFixed(2)} ${(23 - (value / max) * 22).toFixed(2)}`
      started = true
      return command
    })
    .join('')
})
</script>
