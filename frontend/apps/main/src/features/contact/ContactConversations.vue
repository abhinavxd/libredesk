<template>
  <div class="space-y-3">
    <div v-if="hasFailed" class="box flex justify-center border-dashed bg-muted/50 p-10">
      <Button type="button" variant="outline" @click="emit('reload')">
        {{ t('globals.terms.tryAgain') }}
      </Button>
    </div>

    <div v-else-if="isLoading && !conversations.length" class="flex h-52 items-center justify-center">
      <Spinner :absolute="false" />
    </div>

    <p
      v-else-if="!conversations.length"
      class="box border-dashed bg-muted/50 p-10 text-center text-sm text-muted-foreground"
    >
      {{ t('conversation.noConversationsFound') }}
    </p>

    <template v-else>
      <div class="overflow-hidden rounded-lg border border-border bg-card shadow-sm">
        <!-- Fixed columns stay in place when the filter changes the rows. -->
        <Table class="table-fixed">
          <TableHeader>
            <TableRow class="bg-muted/40 hover:bg-muted/40">
              <TableHead class="px-4">{{ t('globals.terms.conversation') }}</TableHead>
              <TableHead class="w-28 px-4">{{ t('globals.terms.status') }}</TableHead>
              <TableHead class="w-40 px-4 max-sm:hidden">{{ t('globals.terms.assignee') }}</TableHead>
              <TableHead class="w-32 whitespace-nowrap px-4 text-right max-sm:hidden">
                {{ t('globals.terms.lastUpdated') }}
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow
              v-for="conversation in conversations"
              :key="conversation.uuid"
              class="relative transition-none hover:bg-transparent can-hover:hover:bg-accent/40 has-[a:active]:!bg-accent"
            >
              <TableCell class="px-4 py-2.5">
                <div class="flex items-start gap-3">
                  <component
                    :is="CHANNEL_ICONS[conversation.inbox_channel] || Mail"
                    class="mt-0.5 size-4 shrink-0 text-muted-foreground"
                    role="img"
                    :aria-label="conversation.inbox_name"
                  />
                  <div class="min-w-0 flex-1">
                    <div class="flex items-center gap-2">
                      <router-link
                        :to="{ name: 'inbox-conversation', params: { uuid: conversation.uuid, type: 'assigned' } }"
                        class="min-w-0 truncate after:absolute after:inset-0 focus-visible:outline-none focus-visible:after:ring-2 focus-visible:after:ring-inset focus-visible:after:ring-ring"
                        :class="isDone(conversation) ? 'text-muted-foreground' : 'font-medium text-foreground'"
                      >
                        {{ title(conversation) }}
                      </router-link>
                      <span class="shrink-0 text-xs tabular-nums text-muted-foreground max-sm:hidden">
                        #{{ conversation.reference_number }}
                      </span>
                      <span v-if="conversation.priority && !isDone(conversation)" class="relative z-10">
                        <PriorityMarker :priority="conversation.priority" />
                      </span>
                    </div>
                    <p class="truncate text-xs leading-5 text-muted-foreground">
                      <template v-if="conversation.subject && conversation.last_message">
                        <Reply
                          v-if="conversation.last_message_sender === 'agent'"
                          class="mr-0.5 inline-block size-3 align-[-2px] text-success"
                          aria-hidden="true"
                        />{{ conversation.last_message }}
                      </template>
                      <template v-else>{{ conversation.inbox_name }}</template>
                    </p>
                  </div>
                </div>
              </TableCell>
              <TableCell class="px-4 py-2.5">
                <Badge
                  variant="outline"
                  class="font-normal [overflow-wrap:anywhere]"
                  :class="isDone(conversation) && 'border-transparent bg-muted text-muted-foreground'"
                >
                  {{ conversation.status }}
                </Badge>
                <div class="mt-1 leading-4 sm:hidden">
                  <ContactConversationTime :conversation="conversation" />
                </div>
              </TableCell>
              <TableCell class="px-4 py-2.5 max-sm:hidden">
                <span
                  class="block truncate"
                  :class="{ 'text-muted-foreground': !assignee(conversation) || isDone(conversation) }"
                >
                  {{ assignee(conversation) || t('globals.terms.unassigned') }}
                </span>
              </TableCell>
              <TableCell class="px-4 py-2.5 text-right max-sm:hidden">
                <span class="relative z-10"><ContactConversationTime :conversation="conversation" /></span>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
      <div v-if="remaining" class="flex justify-center">
        <Button type="button" variant="ghost" size="sm" :disabled="isLoading" @click="emit('loadMore')">
          {{ t('globals.terms.loadMore') }} ({{ remaining }})
        </Button>
      </div>
    </template>
  </div>
</template>

<script setup>
import { watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Mail, Reply } from 'lucide-vue-next'
import { Badge } from '@shared-ui/components/ui/badge'
import { Button } from '@shared-ui/components/ui/button'
import { Spinner } from '@shared-ui/components/ui/spinner'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@shared-ui/components/ui/table'
import { CHANNEL_ICONS } from '@main/constants/channelIcons.js'
import PriorityMarker from '@main/features/conversation/PriorityMarker.vue'
import { useConversationStore } from '@main/stores/conversation'
import { useTeamStore } from '@main/stores/team'
import ContactConversationTime from './ContactConversationTime.vue'

const props = defineProps({
  conversations: { type: Array, required: true },
  remaining: { type: Number, required: true },
  isLoading: { type: Boolean, required: true },
  hasFailed: { type: Boolean, required: true }
})
const emit = defineEmits(['loadMore', 'reload'])

const { t } = useI18n()
const conversationStore = useConversationStore()
const teamStore = useTeamStore()

watch(
  () => props.conversations
    .filter((conversation) => !conversation.assignee)
    .map((conversation) => conversation.assigned_team_id),
  teamStore.ensureTeamIDs,
  { immediate: true }
)

const isDone = (conversation) =>
  conversationStore.statuses.find(({ name }) => name === conversation.status)?.category === 'resolved'
const title = (conversation) =>
  conversation.subject || conversation.last_message || `#${conversation.reference_number}`
const assignee = ({ assignee: agent, assigned_team_id: teamID }) =>
  agent
    ? [agent.first_name, agent.last_name].filter(Boolean).join(' ')
    : teamStore.teams.find(({ id }) => String(id) === String(teamID))?.name
</script>
