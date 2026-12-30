<template>
  <div role="status">
    <p
      v-if="agents.length"
      class="flex items-center gap-1.5 px-4 pt-1 text-xs text-muted-foreground"
    >
      <PencilLine class="size-3.5 shrink-0" aria-hidden="true" />
      <span class="truncate">{{ label }}</span>
    </p>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { PencilLine } from 'lucide-vue-next'
import { useCollisionStore } from '@main/stores/collision'
import { joinAgentNames } from './agentNames'

const { t, locale } = useI18n()
const collisionStore = useCollisionStore()
const agents = computed(() => collisionStore.replyingViewers)
const label = computed(() =>
  t('conversation.agentReplying', { names: joinAgentNames(agents.value, locale.value) }, agents.value.length)
)
</script>
