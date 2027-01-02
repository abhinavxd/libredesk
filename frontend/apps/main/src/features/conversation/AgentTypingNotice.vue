<template>
  <div role="status" class="relative">
    <!-- Reaches 8px behind the composer so the composer's rounded corners sit on the strip. -->
    <div class="absolute inset-x-2 -bottom-4 overflow-hidden">
      <Transition name="strip">
        <div
          v-if="agents.length"
          class="flex h-10 items-center gap-2 rounded-t-lg border border-b-0 border-border bg-muted px-2 pb-2 text-xs text-foreground"
        >
          <span class="flex shrink-0 -space-x-1.5" aria-hidden="true">
            <span v-for="agent in agents.slice(0, MAX_AVATARS)" :key="agent.id" class="relative flex">
              <span class="typing-ring absolute inset-0 rounded-full bg-primary" />
              <Avatar class="relative size-5 text-[9px]">
                <AvatarImage :src="agent.avatar_url || ''" alt="" />
                <AvatarFallback>{{ getInitials(agent.first_name, agent.last_name) }}</AvatarFallback>
              </Avatar>
            </span>
          </span>
          <span class="truncate font-medium">{{ label }}</span>
        </div>
      </Transition>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Avatar, AvatarFallback, AvatarImage } from '@shared-ui/components/ui/avatar'
import { getInitials } from '@shared-ui/utils/string'
import { useCollisionStore } from '@main/stores/collision'
import { joinAgentNames } from './agentNames'

const MAX_AVATARS = 3

const { t, locale } = useI18n()
const collisionStore = useCollisionStore()
const agents = computed(() => collisionStore.replyingViewers)
const label = computed(() =>
  t('conversation.agentTyping', { names: joinAgentNames(agents.value, locale.value) }, agents.value.length)
)
</script>

<style scoped>
.strip-enter-active {
  transition: transform 240ms cubic-bezier(0.23, 1, 0.32, 1);
}
.strip-leave-active {
  transition: transform 160ms cubic-bezier(0.23, 1, 0.32, 1);
}
.strip-enter-from,
.strip-leave-to {
  transform: translateY(100%);
}

.typing-ring {
  animation: typing-ring 1.6s cubic-bezier(0.23, 1, 0.32, 1) infinite;
}

@keyframes typing-ring {
  from {
    transform: scale(0.95);
    opacity: 0.5;
  }
  to {
    transform: scale(1.5);
    opacity: 0;
  }
}

@media (prefers-reduced-motion: reduce) {
  .strip-enter-active,
  .strip-leave-active {
    transition: opacity 150ms ease-out;
  }
  .strip-enter-from,
  .strip-leave-to {
    transform: none;
    opacity: 0;
  }
  .typing-ring {
    animation: none;
    opacity: 0;
  }
}
</style>
