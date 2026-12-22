<template>
  <div class="relative">
    <Input v-bind="$attrs" :model-value="modelValue" readonly class="pr-10" />
    <CopyButton
      v-if="modelValue"
      :text="modelValue"
      :aria-label="$t('globals.terms.copy')"
      class="absolute right-1 top-1/2 -translate-y-1/2"
    />
  </div>
</template>

<script setup>
import { Input } from '@shared-ui/components/ui/input'
import CopyButton from '@/components/button/CopyButton.vue'

defineOptions({ inheritAttrs: false })

defineProps({
  modelValue: { type: String, default: '' }
})
</script>
