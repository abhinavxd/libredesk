import { computed } from 'vue'
import { useNow } from '@vueuse/core'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Mail } from 'lucide-vue-next'
import { formatMessageTimestamp, getRelativeTime } from '@shared-ui/utils/datetime.js'
import { getFullName } from '@shared-ui/utils/string'
import { CONVERSATION_DEFAULT_STATUSES } from '@main/constants/conversation'
import { useConversationStore } from '@main/stores/conversation'
import { useUsersStore } from '@main/stores/users'
import { useTeamStore } from '@main/stores/team'
import { CHANNEL_ICONS } from '@main/constants/channelIcons.js'
import { unmetOrLateDeadlines } from '@main/utils/sla'

const PREVIEW_LENGTH = 240
// Marketing emails pad their first line with invisible characters, which show as a long blank gap.
const INVISIBLE_PADDING = /\s[\u034F\s\u00AD\u200B-\u200D\uFEFF]+/g

const truncate = (text) => {
  const preview = text.replace(INVISIBLE_PADDING, ' ').trim()
  return preview.length > PREVIEW_LENGTH ? preview.slice(0, PREVIEW_LENGTH) + '...' : preview
}

export function useConversationRow(conversation) {
  const { t } = useI18n()
  const route = useRoute()
  const now = useNow({ interval: 60000 })
  const conversationStore = useConversationStore()
  const usersStore = useUsersStore()
  const teamStore = useTeamStore()

  const contactName = computed(() => getFullName(conversation.value.contact))
  const contactInitials = computed(() =>
    conversation.value.contact.first_name.substring(0, 2).toUpperCase()
  )

  const channelIcon = computed(() => CHANNEL_ICONS[conversation.value.inbox_channel] || Mail)

  const conversationRoute = computed(() => {
    const baseRoute = route.params.teamID
      ? 'team-inbox-conversation'
      : route.params.viewID
        ? 'view-inbox-conversation'
        : 'inbox-conversation'
    return {
      name: baseRoute,
      params: {
        uuid: conversation.value.uuid,
        ...(baseRoute === 'team-inbox-conversation' && { teamID: route.params.teamID }),
        ...(baseRoute === 'view-inbox-conversation' && { viewID: route.params.viewID })
      },
      query: conversation.value.mentioned_message_uuid
        ? { scrollTo: conversation.value.mentioned_message_uuid }
        : {}
    }
  })

  const isOpen = computed(() => route.params.uuid === conversation.value.uuid)

  const relativeTime = (value) => (value ? getRelativeTime(value, now.value) : '')

  const conversationStatus = computed(() =>
    conversationStore.statuses.find((status) => status.name === conversation.value.status)
  )
  const isAwaitingResponse = computed(
    () => !!conversation.value.waiting_since && conversationStatus.value?.category === 'open'
  )

  // A deleted agent is missing here, so the chat shows as assigned to nobody.
  const assignedAgent = computed(() =>
    usersStore.users.find(
      (agent) => String(agent.id) === String(conversation.value.assigned_user_id)
    )
  )
  const agentName = computed(() => getFullName(assignedAgent.value))
  const agentInitials = computed(() =>
    assignedAgent.value
      ? [assignedAgent.value.first_name, assignedAgent.value.last_name]
          .map((name) => name?.charAt(0) || '')
          .join('')
          .toUpperCase()
      : ''
  )
  const assignedTeam = computed(() =>
    teamStore.teams.find((team) => String(team.id) === String(conversation.value.assigned_team_id))
  )
  const teamName = computed(() => {
    if (!conversation.value.assigned_team_id) return ''
    return assignedTeam.value?.name || t('globals.terms.team', 1)
  })

  const slaDeadlines = computed(() => {
    const c = conversation.value
    // Statuses can load after the list, and a resolved conversation would show a running SLA until then.
    if (!conversationStatus.value) return []
    // Resolving stops the clock, so only deadlines missed by then stay on a resolved conversation.
    const stoppedAt = conversationStatus.value.category === 'resolved' ? c.last_resolved_at : null
    return unmetOrLateDeadlines([
      { label: 'FRD', title: 'admin.sla.firstResponseTime', dueAt: c.first_response_deadline_at, actualAt: c.first_reply_at || stoppedAt },
      { label: 'RD', title: 'admin.sla.resolutionTime', dueAt: c.resolution_deadline_at, actualAt: c.resolved_at || stoppedAt },
      { label: 'NRD', title: 'admin.sla.nextResponseTime', dueAt: c.next_response_deadline_at, actualAt: c.next_response_met_at || stoppedAt }
    ])
  })

  const isTyping = computed(() => conversationStore.typingByUUID[conversation.value.uuid] === true)
  const hasDraft = computed(() => conversationStore.conversationHasDraft(conversation.value.uuid))
  const draftPreview = computed(() => {
    const draft = conversationStore.conversationDraftPreview(conversation.value.uuid)
    if (!draft?.content && !draft?.meta?.attachments?.length) return ''
    const text = (draft.content || '').replace(/<[^>]*>/g, '').trim()
    if (text) return truncate(text)
    if (draft.meta?.attachments?.length) {
      return conversationStore.getMediaPreview(draft.meta.attachments)
    }
    if (/<img\b/i.test(draft.content || '')) return t('globals.terms.image', 1)
    return ''
  })
  // `last_message` also changes on notes and activity such as an assignment, which would hide what the contact wrote.
  const lastMessage = computed(() =>
    truncate(conversation.value.last_interaction ?? conversation.value.last_message ?? '')
  )
  const isAgentReply = computed(
    () =>
      (conversation.value.last_interaction_sender ?? conversation.value.last_message_sender) ===
      'agent'
  )

  const isUnread = computed(() => conversation.value.unread_message_count > 0)
  const unreadLabel = computed(() =>
    conversation.value.unread_message_count > 9 ? '9+' : conversation.value.unread_message_count
  )

  const snoozedUntil = computed(() => {
    const { status, snoozed_until: until } = conversation.value
    return until && status === CONVERSATION_DEFAULT_STATUSES.SNOOZED ? formatMessageTimestamp(until) : ''
  })

  // Shows false as No, and an attribute that was never set as an empty string.
  const attributeText = (field) => {
    const { applies_to, key, data_type } = field.attribute
    const owner = applies_to === 'contact' ? conversation.value.contact : conversation.value
    const attributes = owner?.custom_attributes
    if (!attributes || !Object.hasOwn(attributes, key)) return ''
    const value = attributes[key]
    if (value === undefined || value === null || value === '') return ''
    if (data_type === 'checkbox') return value ? t('globals.messages.yes') : t('globals.messages.no')
    return String(value)
  }

  return {
    contactName,
    contactInitials,
    channelIcon,
    conversationRoute,
    isOpen,
    relativeTime,
    isAwaitingResponse,
    assignedAgent,
    agentName,
    agentInitials,
    assignedTeam,
    teamName,
    slaDeadlines,
    isTyping,
    hasDraft,
    draftPreview,
    lastMessage,
    isAgentReply,
    isUnread,
    unreadLabel,
    snoozedUntil,
    attributeText
  }
}
