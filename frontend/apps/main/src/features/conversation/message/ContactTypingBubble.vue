<template>
  <Transition name="bubble">
    <div v-if="typing" class="typing-bubble mt-4 flex items-start gap-2">
      <Avatar class="size-8" aria-hidden="true">
        <AvatarImage :src="contact?.avatar_url || ''" alt="" />
        <AvatarFallback>{{ initials }}</AvatarFallback>
      </Avatar>
      <TypingIndicator bubble class="!rounded-xl border border-border !bg-card !px-4 shadow-sm" />
    </div>
  </Transition>
</template>

<script setup>
import { computed } from 'vue'
import { Avatar, AvatarFallback, AvatarImage } from '@shared-ui/components/ui/avatar'
import { TypingIndicator } from '@shared-ui/components/TypingIndicator'

const props = defineProps({
  typing: { type: Boolean, default: false },
  contact: { type: Object, default: null }
})

// Same two letters as the contact's message bubbles.
const initials = computed(() => (props.contact?.first_name ?? 'U').toUpperCase().substring(0, 2))
</script>

<style scoped>
.typing-bubble {
  transform-origin: bottom left;
}
.bubble-enter-active {
  transition:
    opacity 220ms cubic-bezier(0.23, 1, 0.32, 1),
    transform 220ms cubic-bezier(0.23, 1, 0.32, 1);
}
.bubble-enter-from {
  opacity: 0;
  transform: scale(0.95);
}

@media (prefers-reduced-motion: reduce) {
  .bubble-enter-from {
    transform: none;
  }
}
</style>
