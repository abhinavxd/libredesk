<template>
  <Select v-model="value">
    <SelectTrigger class="w-auto gap-2" :class="large ? 'h-9' : 'h-8 text-xs'" :aria-label="$t('globals.messages.show')">
      <SelectValue />
    </SelectTrigger>
    <SelectContent>
      <SelectItem v-for="option in options" :key="option.value" :value="option.value">{{ option.label }}</SelectItem>
    </SelectContent>
  </Select>
</template>

<script setup>
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@shared-ui/components/ui/select'

const value = defineModel({ type: String, required: true })

defineProps({
  options: { type: Array, required: true },
  // Matches the buttons of the filter bar.
  large: { type: Boolean, default: false }
})
</script>
