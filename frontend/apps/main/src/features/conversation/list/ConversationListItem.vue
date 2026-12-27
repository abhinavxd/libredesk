<template>
  <ContextMenu>
    <ContextMenuTrigger asChild>
      <router-link
        :to="conversationRoute"
        :data-conversation-uuid="conversation.uuid"
        :aria-current="isCurrent ? 'page' : undefined"
        class="group relative block cursor-pointer px-3 transition-colors duration-150 focus-visible:z-10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
        :class="{
          'py-3': !card.compact,
          'py-1.5': card.compact,
          'bg-accent before:absolute before:inset-y-3 before:left-0 before:w-0.5 before:rounded-r before:bg-primary': isCurrent,
          'bg-primary/5 can-hover:hover:bg-primary/10': isItemSelected && !isCurrent,
          'can-hover:hover:bg-accent/40': !isCurrent && !isItemSelected
        }"
      >
        <div class="flex items-start gap-2">
          <!-- Without a picture the checkbox shows only while selecting. -->
          <div v-if="hasPicture || showCheckbox" class="relative flex-shrink-0" :class="hasPicture ? 'w-10 h-10' : 'w-5 h-5'">
            <div
              v-if="hasPicture"
              class="transition-opacity"
              :class="avatarOpacityClass"
              :aria-hidden="showCheckbox"
            >
              <Avatar v-if="card.picture === 'channel'" class="w-10 h-10 rounded-full">
                <AvatarFallback>
                  <component :is="channelIcon" class="size-4" role="img" :aria-label="conversation.inbox_name" />
                </AvatarFallback>
              </Avatar>
              <Avatar v-else class="w-10 h-10 rounded-full">
                <AvatarImage
                  :src="conversation.contact.avatar_url || ''"
                  class="object-cover"
                />
                <AvatarFallback>
                  {{ conversation.contact.first_name.substring(0, 2).toUpperCase() }}
                </AvatarFallback>
              </Avatar>
            </div>
            <div
              v-if="canBulkAct"
              class="absolute inset-0 items-center justify-center"
              :class="showCheckbox ? 'flex' : 'hidden can-hover:group-hover:flex'"
              @click.prevent.stop="handleCheckboxClick"
            >
              <Checkbox
                :checked="isItemSelected"
                :aria-label="t('conversation.bulkActions.selectConversation')"
                class="w-5 h-5"
              />
            </div>
          </div>

          <!-- Content container -->
          <div class="flex-1 min-w-0" :class="card.compact ? 'space-y-0.5' : 'space-y-1.5'">
            <!-- Name + Subject group -->
            <div class="space-y-0.5">
              <!-- Contact name + channel + time -->
              <div class="flex items-baseline justify-between gap-2">
                <Tooltip>
                  <TooltipTrigger asChild>
                    <h3
                      class="ui-subheading min-w-24 shrink-[999] truncate"
                      :class="isUnread ? 'font-semibold' : 'font-medium'"
                    >
                      {{ contactFullName }}
                    </h3>
                  </TooltipTrigger>
                  <TooltipContent>{{ contactFullName }}</TooltipContent>
                </Tooltip>
                <div class="flex min-w-0 items-center gap-1">
                  <ConversationCardDetails place="top" :conversation="conversation" :fields="top" :shows-status="showsStatus" />
                  <Tooltip v-if="conversation.last_message_at">
                    <TooltipTrigger as-child>
                      <span class="inline-flex shrink-0 items-center gap-1 text-xs text-muted-foreground whitespace-nowrap tabular-nums">
                        {{ relativeTime(conversation.last_message_at) }}
                      </span>
                    </TooltipTrigger>
                    <TooltipContent>
                      <p>{{ formatFullTimestamp(conversation.last_message_at) }}</p>
                    </TooltipContent>
                  </Tooltip>
                </div>
              </div>

              <!-- Subject -->
              <p
                v-if="conversation.subject && !card.hide_subject"
                class="text-xs text-muted-foreground truncate"
              >
                {{ conversation.subject }}
              </p>
            </div>

            <!-- Message preview + unread count -->
            <div class="flex items-center justify-between gap-2">
              <p
                class="text-sm flex-1 min-w-0 truncate"
                :class="isUnread ? 'text-foreground font-medium' : 'text-muted-foreground'"
              >
                <ConversationPreview :conversation="conversation" :is-current="isCurrent" />
              </p>
              <div
                v-if="ownerShown || isUnread"
                :class="INDICATOR_GROUP_CLASS"
              >
                <Tooltip v-if="ownerShown">
                  <TooltipTrigger as-child>
                    <span class="flex size-5 shrink-0 items-center justify-center text-muted-foreground" role="img" :aria-label="ownerLabel">
                      <Avatar v-if="assignedAgent || assignedTeam" :shape="assignedAgent ? 'circle' : 'square'" class="size-5 text-[9px]">
                        <AvatarImage v-if="assignedAgent" :src="assignedAgent.avatar_url || ''" class="object-cover" />
                        <AvatarFallback>{{ ownerInitials }}</AvatarFallback>
                      </Avatar>
                      <Users v-else class="size-3" :size="12" :stroke-width="2" aria-hidden="true" />
                    </span>
                  </TooltipTrigger>
                  <TooltipContent>{{ ownerLabel }}</TooltipContent>
                </Tooltip>
                <div
                  v-if="isUnread"
                  class="flex items-center justify-center w-5 h-5 bg-primary text-primary-foreground text-xs font-medium rounded-full flex-shrink-0"
                >
                  {{ conversation.unread_message_count > 9 ? '9+' : conversation.unread_message_count }}
                </div>
              </div>
            </div>

            <ConversationCardDetails place="bottom" :conversation="conversation" :fields="bottom" :shows-status="showsStatus" />
          </div>
        </div>
      </router-link>
    </ContextMenuTrigger>
    <ConversationRowMenu :conversation="conversation" />
  </ContextMenu>
</template>

<script setup>
const INDICATOR_GROUP_CLASS = 'flex shrink-0 items-center gap-1'

import { computed, toRef } from 'vue'
import { formatFullTimestamp } from '@shared-ui/utils/datetime.js'
import { Users } from 'lucide-vue-next'
import { Avatar, AvatarFallback, AvatarImage } from '@shared-ui/components/ui/avatar'
import { ContextMenu, ContextMenuTrigger } from '@shared-ui/components/ui/context-menu'
import ConversationCardDetails from '@main/features/conversation/list/ConversationCardDetails.vue'
import ConversationPreview from '@main/features/conversation/list/ConversationPreview.vue'
import ConversationRowMenu from '@main/features/conversation/list/ConversationRowMenu.vue'
import { Tooltip, TooltipContent, TooltipTrigger } from '@shared-ui/components/ui/tooltip'
import { Checkbox } from '@shared-ui/components/ui/checkbox'
import { useConversationStore } from '@main/stores/conversation'
import { useBulkActionPermissions } from '@/composables/useBulkActionPermissions'
import { useConversationRow } from '@main/features/conversation/list/useConversationRow'
import { useI18n } from 'vue-i18n'

const conversationStore = useConversationStore()
const { canBulkAct } = useBulkActionPermissions()
const { t } = useI18n()

const props = defineProps({
  conversation: { type: Object, required: true },
  // One of the CARD_TEMPLATES, or the agent's own card in the same shape.
  card: { type: Object, required: true },
  // The field objects for the keys in card.top and card.bottom.
  top: { type: Array, required: true },
  bottom: { type: Array, required: true },
  showsStatus: { type: Boolean, default: false }
})

const {
  contactName: contactFullName,
  channelIcon,
  conversationRoute,
  isOpen: isCurrent,
  relativeTime,
  assignedAgent,
  assignedTeam,
  teamName,
  agentName,
  agentInitials,
  isUnread
} = useConversationRow(toRef(props, 'conversation'))

const hasPicture = computed(() => props.card.picture !== 'none')

const ownerLabel = computed(() => agentName.value || teamName.value)
const ownerInitials = computed(() => {
  if (assignedAgent.value) return agentInitials.value
  const words = (assignedTeam.value?.name || '').trim().split(/\s+/)
  return (words.length > 1
    ? words.slice(0, 2).map((word) => word.charAt(0)).join('')
    : words[0].slice(0, 2)).toUpperCase()
})

const ownerShown = computed(
  () =>
    !props.card.hide_assignee &&
    Boolean(assignedAgent.value || props.conversation.assigned_team_id)
)

const isItemSelected = computed(() => {
  return conversationStore.isSelected(props.conversation.uuid)
})

const showCheckbox = computed(() => {
  if (!canBulkAct.value) return false
  return isItemSelected.value || conversationStore.selectedCount > 0
})

const avatarOpacityClass = computed(() => {
  if (showCheckbox.value) return 'opacity-0'
  if (canBulkAct.value) return 'opacity-100 can-hover:group-hover:opacity-0'
  return 'opacity-100'
})

const handleCheckboxClick = (event) => {
  conversationStore.toggleSelect(props.conversation.uuid, event.shiftKey)
}
</script>
