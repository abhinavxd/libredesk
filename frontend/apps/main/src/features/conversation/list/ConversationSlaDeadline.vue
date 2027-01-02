<template>
  <Tooltip v-if="shown">
    <TooltipTrigger as-child>
      <div role="img" :aria-label="`${t(shown.title)}: ${formatFullTimestamp(shown.dueAt)}`">
        <SlaBadge :dueAt="shown.dueAt" :actualAt="shown.actualAt" compact :showExtra="false" />
      </div>
    </TooltipTrigger>
    <TooltipContent>
      <div v-for="deadline in deadlines" :key="deadline.label" class="py-1">
        <p>{{ t(deadline.title) }}</p>
        <p>{{ formatFullTimestamp(deadline.dueAt) }}</p>
      </div>
    </TooltipContent>
  </Tooltip>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatFullTimestamp } from '@shared-ui/utils/datetime.js'
import { Tooltip, TooltipContent, TooltipTrigger } from '@shared-ui/components/ui/tooltip'
import SlaBadge from '@main/features/sla/SlaBadge.vue'

const props = defineProps({
  // From unmetOrLateDeadlines. Only the first one gets a badge.
  deadlines: { type: Array, required: true }
})

const { t } = useI18n()
const shown = computed(() => props.deadlines[0])
</script>
