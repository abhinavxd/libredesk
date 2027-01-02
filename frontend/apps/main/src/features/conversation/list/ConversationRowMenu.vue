<template>
  <ContextMenuContent>
    <!-- Long press is the only way to reach the first checkbox on touch. -->
    <ContextMenuItem
      v-if="canBulkAct && conversationStore.selectedCount === 0"
      @click="conversationStore.toggleSelect(conversation.uuid, false)"
    >
      <SquareCheck class="w-4 h-4 mr-2" />
      {{ $t('conversation.bulkActions.selectConversation') }}
    </ContextMenuItem>
    <ContextMenuItem v-if="canAssignToSelf" @click="assign(conversation.uuid, 'user', userStore.userID)">
      <UserCheck class="w-4 h-4 mr-2" />
      {{ $t('conversation.assignSelfAction') }}
    </ContextMenuItem>
    <ContextMenuItem v-if="canResolve" @click="setStatus(conversation.uuid, CONVERSATION_DEFAULT_STATUSES.RESOLVED)">
      <CheckCircle2 class="w-4 h-4 mr-2" />
      {{ $t('globals.terms.resolve') }}
    </ContextMenuItem>
    <ContextMenuItem @click="conversationStore.markAsUnread(conversation.uuid)">
      <MailOpen class="w-4 h-4 mr-2" />
      {{ $t('globals.messages.markAsUnread') }}
    </ContextMenuItem>
  </ContextMenuContent>
</template>

<script setup>
import { computed } from 'vue'
import { CheckCircle2, MailOpen, SquareCheck, UserCheck } from 'lucide-vue-next'
import { ContextMenuContent, ContextMenuItem } from '@shared-ui/components/ui/context-menu'
import { CONVERSATION_DEFAULT_STATUSES } from '@main/constants/conversation'
import { useConversationStore } from '@main/stores/conversation'
import { useUserStore } from '@main/stores/user'
import { useBulkActionPermissions } from '@main/composables/useBulkActionPermissions'
import { useConversationRowEdits } from '@main/features/conversation/list/useConversationRowEdits'

const props = defineProps({
  conversation: { type: Object, required: true }
})

const conversationStore = useConversationStore()
const userStore = useUserStore()
const { canBulkAct, canAssignAgent, canUpdateStatus } = useBulkActionPermissions()
const { setStatus, assign } = useConversationRowEdits()

const canAssignToSelf = computed(
  () => canAssignAgent.value && props.conversation.assigned_user_id !== userStore.userID
)
const canResolve = computed(
  () =>
    canUpdateStatus.value && props.conversation.status !== CONVERSATION_DEFAULT_STATUSES.RESOLVED
)
</script>
