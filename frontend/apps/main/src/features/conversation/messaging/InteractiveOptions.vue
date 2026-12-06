<template>
  <div v-if="options.length" class="mt-2 flex flex-col gap-1">
    <div
      v-if="interactive.type === 'list'"
      class="flex items-center gap-1.5 text-xs font-medium text-muted-foreground"
    >
      <List :size="12" aria-hidden="true" />
      {{ interactive.list_button }}
    </div>
    <ul class="flex flex-wrap gap-1" :aria-label="t('conversation.interactive.optionsLabel')">
      <li
        v-for="option in options"
        :key="option.id || option.title"
        class="rounded-md border border-border bg-background px-2 py-1 text-xs"
      >
        <span class="font-medium">{{ option.title }}</span>
        <span v-if="option.description" class="block text-muted-foreground">{{ option.description }}</span>
      </li>
    </ul>
    <p v-if="interactive.footer" class="text-xs text-muted-foreground">{{ interactive.footer }}</p>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { List } from 'lucide-vue-next'
import { interactiveOptions } from './messaging.js'

const props = defineProps({
  interactive: { type: Object, default: null }
})

const { t } = useI18n()
const options = computed(() => interactiveOptions(props.interactive))
</script>
