<template>
  <ContextMenu>
    <ContextMenuTrigger as-child>
      <TableRow
        class="group/row cursor-pointer transition-none has-[a:focus-visible]:bg-accent can-hover:hover:bg-accent"
        :class="{ 'bg-accent': isOpen, 'bg-muted': isSelected && !isOpen }"
        :aria-selected="canBulkAct ? isSelected : undefined"
        :data-conversation-uuid="conversation.uuid"
        @click="openConversation"
      >
        <TableCell
          class="sticky left-0 z-10 px-3 group-has-[a:focus-visible]/row:bg-accent can-hover:group-hover/row:bg-accent"
          :class="[heightClass, isOpen ? 'bg-accent' : isSelected ? 'bg-muted' : 'bg-background']"
        >
          <span v-if="isOpen" class="absolute inset-y-1.5 left-0 w-0.5 rounded-r bg-primary" aria-hidden="true" />
          <div class="flex min-w-0 items-center gap-2">
            <div class="relative shrink-0" :class="compact ? 'size-6' : 'size-7'">
              <Avatar
                class="size-full text-[10px]"
                :class="{
                  'opacity-0': showsCheckbox,
                  'can-hover:group-hover/row:opacity-0': canBulkAct
                }"
                aria-hidden="true"
              >
                <AvatarImage :src="conversation.contact.avatar_url || ''" class="object-cover" />
                <AvatarFallback>{{ contactInitials }}</AvatarFallback>
              </Avatar>
              <div
                v-if="canBulkAct"
                class="absolute inset-0 flex items-center justify-center focus-within:opacity-100 can-hover:group-hover/row:opacity-100"
                :class="showsCheckbox ? 'opacity-100' : 'opacity-0'"
                @click.stop="conversationStore.toggleSelect(conversation.uuid, $event.shiftKey)"
              >
                <Checkbox
                  :checked="isSelected"
                  :aria-label="`${t('conversation.bulkActions.selectConversation')}: ${contactName}`"
                />
              </div>
            </div>
            <RouterLink
              :to="conversationRoute"
              :data-conversation-uuid="conversation.uuid"
              class="min-w-0 scroll-mt-12 truncate rounded-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              :class="isUnread ? 'font-semibold' : 'font-medium'"
              :aria-current="isOpen ? 'page' : undefined"
              :title="contactName"
              @click.stop
            >
              {{ contactName }}
            </RouterLink>
            <span
              v-if="isUnread"
              class="flex h-4 min-w-4 shrink-0 items-center justify-center rounded-full bg-primary px-1 text-[10px] font-medium text-primary-foreground"
            >
              {{ unreadLabel }}
            </span>
          </div>
        </TableCell>

        <TableCell v-for="column in columns" :key="column.key" class="px-3" :class="heightClass">
          <p v-if="column.key === 'subject'" class="truncate" :title="conversation.subject || undefined">
            <span v-if="conversation.subject" class="mr-2" :class="{ 'font-medium': isUnread }">{{ conversation.subject }}</span>
            <span v-if="!showsMessageColumn" class="text-muted-foreground">
              <ConversationPreview :conversation="conversation" :is-current="isOpen" />
            </span>
          </p>

          <p v-else-if="column.key === 'last_message'" class="truncate text-muted-foreground">
            <ConversationPreview :conversation="conversation" :is-current="isOpen" />
          </p>

          <div v-else-if="column.key === 'status'" @click="canUpdateStatus && $event.stopPropagation()">
            <DropdownMenu v-if="canUpdateStatus">
              <DropdownMenuTrigger as-child>
                <Button type="button" variant="ghost" size="xs" :class="EDIT_CLASS" :aria-label="`${t('actions.setStatus')}: ${conversation.status}`">
                  <span class="truncate">{{ conversation.status }}</span>
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start">
                <DropdownMenuItem
                  v-for="status in conversationStore.statusOptionsNoSnooze"
                  :key="status.value"
                  @click="setStatus(conversation.uuid, status.label)"
                >
                  {{ status.label }}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
            <span v-else>{{ conversation.status }}</span>
          </div>

          <div v-else-if="column.key === 'priority'" @click="canUpdatePriority && $event.stopPropagation()">
            <DropdownMenu v-if="canUpdatePriority">
              <DropdownMenuTrigger as-child>
                <Button type="button" variant="ghost" size="xs" :class="EDIT_CLASS" :aria-label="`${t('actions.setPriority')}: ${conversation.priority || t('globals.terms.none')}`">
                  <PriorityMarker :priority="conversation.priority || ''" :tooltip="false" />
                  <span class="truncate" :class="{ 'text-muted-foreground': !conversation.priority }">{{ conversation.priority || t('globals.terms.none') }}</span>
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start">
                <DropdownMenuItem
                  v-for="priority in conversationStore.priorityOptions"
                  :key="priority.value"
                  class="gap-2"
                  @click="setPriority(conversation.uuid, priority.label)"
                >
                  <PriorityMarker :priority="priority.label" :tooltip="false" />
                  {{ priority.label }}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
            <span v-else class="flex items-center gap-2">
              <PriorityMarker :priority="conversation.priority || ''" :tooltip="false" />
              {{ conversation.priority }}
            </span>
          </div>

          <div v-else-if="column.key === 'assignee'" @click="canAssignAgent && $event.stopPropagation()">
            <SelectAgentCombobox
              v-if="canAssignAgent"
              :model-value="conversation.assigned_user_id || 'none'"
              include-none
              block-away-reassigning
              align="start"
              @select="(agent) => assign(conversation.uuid, 'user', agent.value)"
            >
              <template #trigger>
                <Button type="button" variant="ghost" size="xs" :class="EDIT_CLASS" :aria-label="`${t('actions.assignAgent')}: ${agentName || t('globals.terms.none')}`">
                  <Avatar v-if="assignedAgent" class="size-5 shrink-0 text-[9px]" aria-hidden="true">
                    <AvatarImage :src="assignedAgent.avatar_url || ''" class="object-cover" />
                    <AvatarFallback>{{ agentInitials }}</AvatarFallback>
                  </Avatar>
                  <span class="truncate" :class="{ 'text-muted-foreground': !agentName }">{{ agentName || t('globals.terms.none') }}</span>
                </Button>
              </template>
            </SelectAgentCombobox>
            <span v-else class="block truncate">{{ agentName }}</span>
          </div>

          <div v-else-if="column.key === 'team'" @click="canAssignTeam && $event.stopPropagation()">
            <SelectTeamCombobox
              v-if="canAssignTeam"
              :model-value="conversation.assigned_team_id || 'none'"
              include-none
              align="start"
              @select="(team) => assign(conversation.uuid, 'team', team.value)"
            >
              <template #trigger>
                <Button type="button" variant="ghost" size="xs" :class="EDIT_CLASS" :aria-label="`${t('actions.assignTeam')}: ${teamName || t('globals.terms.none')}`">
                  <span class="truncate" :class="{ 'text-muted-foreground': !teamName }">{{ teamName || t('globals.terms.none') }}</span>
                </Button>
              </template>
            </SelectTeamCombobox>
            <span v-else class="block truncate">{{ teamName }}</span>
          </div>

          <span v-else-if="column.key === 'inbox'" class="flex min-w-0 items-center gap-1.5" :title="conversation.inbox_name">
            <component :is="channelIcon" class="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
            <span class="truncate">{{ conversation.inbox_name }}</span>
          </span>

          <ConversationSlaDeadline v-else-if="column.key === 'sla'" :deadlines="pendingSlaDeadlines" />

          <div v-else-if="column.key === 'tags'" class="flex min-w-0 items-center gap-1 overflow-hidden" :title="conversation.tags?.join(', ')">
            <Badge v-for="tag in conversation.tags" :key="tag" variant="secondary" class="shrink-0 px-1.5 font-normal">{{ tag }}</Badge>
          </div>

          <span
            v-else-if="column.time"
            class="whitespace-nowrap text-muted-foreground tabular-nums"
            :title="timeOf(column.key) ? formatFullTimestamp(timeOf(column.key)) : undefined"
          >
            {{ relativeTime(timeOf(column.key)) }}
          </span>

          <span v-else class="block truncate" :title="textOf(column)">{{ textOf(column) }}</span>
        </TableCell>
        <TableCell class="p-0" aria-hidden="true" />
      </TableRow>
    </ContextMenuTrigger>
    <ConversationRowMenu :conversation="conversation" />
  </ContextMenu>
</template>

<script setup>
const EDIT_CLASS = '-ml-2 max-w-full justify-start gap-1.5 text-sm font-normal can-hover:hover:bg-background'

import { computed, toRef } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { formatFullTimestamp } from '@shared-ui/utils/datetime.js'
import { Avatar, AvatarFallback, AvatarImage } from '@shared-ui/components/ui/avatar'
import { Badge } from '@shared-ui/components/ui/badge'
import { Button } from '@shared-ui/components/ui/button'
import { Checkbox } from '@shared-ui/components/ui/checkbox'
import { ContextMenu, ContextMenuTrigger } from '@shared-ui/components/ui/context-menu'
import { TableCell, TableRow } from '@shared-ui/components/ui/table'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger
} from '@shared-ui/components/ui/dropdown-menu'
import SelectAgentCombobox from '@main/components/combobox/SelectAgentCombobox.vue'
import SelectTeamCombobox from '@main/components/combobox/SelectTeamCombobox.vue'
import PriorityMarker from '@main/features/conversation/PriorityMarker.vue'
import ConversationPreview from '@main/features/conversation/list/ConversationPreview.vue'
import ConversationRowMenu from '@main/features/conversation/list/ConversationRowMenu.vue'
import ConversationSlaDeadline from '@main/features/conversation/list/ConversationSlaDeadline.vue'
import { useConversationStore } from '@main/stores/conversation'
import { useBulkActionPermissions } from '@main/composables/useBulkActionPermissions'
import { useConversationRow } from '@main/features/conversation/list/useConversationRow'
import { useConversationRowEdits } from '@main/features/conversation/list/useConversationRowEdits'

const props = defineProps({
  conversation: { type: Object, required: true },
  columns: { type: Array, required: true },
  compact: { type: Boolean, default: false }
})

const { t } = useI18n()
const router = useRouter()
const conversationStore = useConversationStore()
const { canBulkAct, canAssignAgent, canAssignTeam, canUpdateStatus, canUpdatePriority } = useBulkActionPermissions()
const { setStatus, setPriority, assign } = useConversationRowEdits()

const {
  contactName,
  contactInitials,
  conversationRoute,
  isOpen,
  relativeTime,
  isAwaitingResponse,
  channelIcon,
  assignedAgent,
  agentName,
  agentInitials,
  teamName,
  pendingSlaDeadlines,
  isUnread,
  unreadLabel,
  snoozedUntil,
  attributeText
} = useConversationRow(toRef(props, 'conversation'))

const heightClass = computed(() => (props.compact ? 'h-9 py-1' : 'h-12 py-2'))
const isSelected = computed(() => conversationStore.isSelected(props.conversation.uuid))
const showsCheckbox = computed(() => canBulkAct.value && conversationStore.selectedCount > 0)
const showsMessageColumn = computed(() =>
  props.columns.some((column) => column.key === 'last_message')
)

const openConversation = (event) => {
  if (event.ctrlKey || event.metaKey) window.open(router.resolve(conversationRoute.value).href, '_blank')
  else router.push(conversationRoute.value)
}

// A closed conversation keeps its waiting time in the database, so it is hidden here.
const timeOf = (key) =>
  key === 'waiting_since' && !isAwaitingResponse.value ? null : props.conversation[key]

const textOf = (column) => {
  if (column.attribute) return attributeText(column)
  if (column.key === 'snoozed_until') return snoozedUntil.value
  if (column.key === 'email') return props.conversation.contact.email || ''
  return props.conversation[column.key] || ''
}
</script>
