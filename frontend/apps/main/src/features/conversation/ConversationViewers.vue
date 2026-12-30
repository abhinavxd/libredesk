<template>
  <Tooltip v-if="viewers.length">
    <TooltipTrigger as-child>
      <div class="flex -space-x-1.5" role="img" :aria-label="label">
        <Avatar
          v-for="viewer in viewers.slice(0, MAX_AVATARS)"
          :key="viewer.id"
          class="size-6 text-[10px] ring-2 ring-card"
        >
          <AvatarImage :src="viewer.avatar_url || ''" alt="" />
          <AvatarFallback>{{ initials(viewer) }}</AvatarFallback>
        </Avatar>
        <span
          v-if="viewers.length > MAX_AVATARS"
          class="flex size-6 items-center justify-center rounded-full bg-muted text-[10px] font-medium tabular-nums text-muted-foreground ring-2 ring-card"
        >
          +{{ viewers.length - MAX_AVATARS }}
        </span>
      </div>
    </TooltipTrigger>
    <TooltipContent>{{ label }}</TooltipContent>
  </Tooltip>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Avatar, AvatarFallback, AvatarImage } from '@shared-ui/components/ui/avatar'
import { Tooltip, TooltipContent, TooltipTrigger } from '@shared-ui/components/ui/tooltip'
import { useCollisionStore } from '@main/stores/collision'
import { joinAgentNames } from './agentNames'

const MAX_AVATARS = 3

const { t, locale } = useI18n()
const collisionStore = useCollisionStore()
const viewers = computed(() => collisionStore.otherViewers)
const label = computed(() =>
  t('conversation.agentViewing', { names: joinAgentNames(viewers.value, locale.value) }, viewers.value.length)
)
const initials = ({ first_name = '', last_name = '' }) =>
  `${first_name.charAt(0)}${last_name.charAt(0)}`.toUpperCase()
</script>
