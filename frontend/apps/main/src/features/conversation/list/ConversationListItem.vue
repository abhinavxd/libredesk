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
          <div v-if="card.picture || showCheckbox" class="relative flex-shrink-0" :class="card.picture ? 'w-10 h-10' : 'w-5 h-5'">
            <div
              v-if="card.picture"
              class="transition-opacity"
              :class="avatarOpacityClass"
              :aria-hidden="showCheckbox"
            >
              <Avatar class="w-10 h-10 rounded-full">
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
              <div class="flex items-center justify-between gap-2 [container-type:inline-size]">
                <!-- A subject with no room beside the name wraps to a second line, which stays hidden. -->
                <div class="flex h-5 min-w-12 flex-1 flex-wrap items-center gap-x-2 overflow-hidden">
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <h3
                        class="ui-subheading max-w-full truncate"
                        :class="isUnread ? 'font-semibold' : 'font-medium'"
                      >
                        {{ contactFullName }}
                      </h3>
                    </TooltipTrigger>
                    <TooltipContent>{{ contactFullName }}</TooltipContent>
                  </Tooltip>
                  <p v-if="card.compact && conversation.subject" class="min-w-16 flex-1 truncate text-xs leading-5 text-foreground">
                    {{ conversation.subject }}
                  </p>
                </div>
                <!-- A narrow list hides the status and cuts the name, so the SLA and priority always show. -->
                <div class="flex min-w-0 items-center gap-1">
                  <Badge v-if="showsStatus && conversation.status !== CONVERSATION_DEFAULT_STATUSES.OPEN" variant="secondary" class="min-w-0 px-1.5 py-0 font-normal [@container(max-width:12rem)]:hidden">
                    <span class="truncate">{{ conversation.status }}</span>
                  </Badge>
                  <ConversationCardDetails :conversation="conversation" :card="card" />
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
                v-if="conversation.subject && card.subject"
                class="text-xs text-foreground truncate"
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
                    <span class="-my-0.5 flex size-6 shrink-0 items-center justify-center text-muted-foreground" role="img" :aria-label="ownerLabel">
                      <Avatar v-if="assignedAgent || assignedTeam" :shape="assignedAgent ? 'circle' : 'square'" class="size-6 text-xs">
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

            <div v-if="card.tags && conversation.tags?.length" class="flex min-w-0 items-center gap-1 text-xs text-muted-foreground" :title="conversation.tags.join(', ')">
              <Badge v-for="tag in conversation.tags.slice(0, MAX_TAGS)" :key="tag" variant="outline" class="min-w-0 bg-background px-1.5 py-0 font-normal">
                <span class="truncate">{{ tag }}</span>
              </Badge>
              <span v-if="conversation.tags.length > MAX_TAGS" class="shrink-0 tabular-nums">+{{ conversation.tags.length - MAX_TAGS }}</span>
            </div>
          </div>
        </div>
      </router-link>
    </ContextMenuTrigger>
    <ConversationRowMenu :conversation="conversation" />
  </ContextMenu>
</template>

<script setup>
const MAX_TAGS = 3
const INDICATOR_GROUP_CLASS = 'flex shrink-0 items-center gap-1'

import { computed, toRef } from 'vue'
import { formatFullTimestamp } from '@shared-ui/utils/datetime.js'
import { Users } from 'lucide-vue-next'
import { Avatar, AvatarFallback, AvatarImage } from '@shared-ui/components/ui/avatar'
import { ContextMenu, ContextMenuTrigger } from '@shared-ui/components/ui/context-menu'
import ConversationCardDetails from '@main/features/conversation/list/ConversationCardDetails.vue'
import ConversationPreview from '@main/features/conversation/list/ConversationPreview.vue'
import ConversationRowMenu from '@main/features/conversation/list/ConversationRowMenu.vue'
import { CONVERSATION_DEFAULT_STATUSES } from '@main/constants/conversation'
import { Badge } from '@shared-ui/components/ui/badge'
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
  // From useConversationListDisplay.
  card: { type: Object, required: true },
  showsStatus: { type: Boolean, default: false }
})

const {
  contactName: contactFullName,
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
    props.card.assignee &&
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
