<template>
  <div class="relative flex h-full min-h-0 flex-col">
    <!-- Header -->
    <div class="flex h-14 shrink-0 items-center gap-3 border-b border-border px-3">
      <SidebarTrigger class="cursor-pointer" />
      <h1 class="ui-heading min-w-0 truncate" :title="title">{{ title }}</h1>
    </div>

    <!-- Bulk Action Toolbar (when items selected) -->
    <ConversationBulkActionToolbar v-if="hasSelection && canBulkAct" />

    <!-- Filters (hidden when bulk selecting) -->
    <div v-else class="flex shrink-0 items-center justify-between gap-2 border-b border-border p-2">
      <DropdownMenu v-if="canPickStatus">
        <DropdownMenuTrigger asChild>
          <Button type="button" variant="ghost" size="sm" :class="FILTER_TRIGGER_CLASS">
            <div class="min-w-0 truncate">
              <span class="mr-1 tabular-nums">{{ conversationStore.conversations.total }}</span>
              <span>{{ statusLabel }}</span>
            </div>
            <ChevronDown class="size-3.5 shrink-0 opacity-50" aria-hidden="true" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuItem
            v-for="status in statusOptions"
            :key="status.value"
            @click="pickStatus(status)"
          >
            {{ status.label }}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <div v-else>
        <Button type="button" variant="ghost" size="sm" class="text-xs">
          <span class="tabular-nums">{{ conversationStore.conversations.total }}</span>
        </Button>
      </div>

      <!-- Sort dropdown-menu -->
      <DropdownMenu v-if="!headerShowsSort">
        <DropdownMenuTrigger asChild>
          <Button type="button" variant="ghost" size="sm" :class="FILTER_TRIGGER_CLASS">
            <span class="truncate" :title="conversationStore.getListSortField">{{
              conversationStore.getListSortField
            }}</span>
            <ChevronDown class="size-3.5 shrink-0 opacity-50" aria-hidden="true" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuItem @click="handleSortChange('oldest')">
            {{ $t('conversation.sort.oldestActivity') }}
          </DropdownMenuItem>
          <DropdownMenuItem @click="handleSortChange('newest')">
            {{ $t('conversation.sort.newestActivity') }}
          </DropdownMenuItem>
          <DropdownMenuItem @click="handleSortChange('started_first')">
            {{ $t('conversation.sort.startedFirst') }}
          </DropdownMenuItem>
          <DropdownMenuItem @click="handleSortChange('started_last')">
            {{ $t('conversation.sort.startedLast') }}
          </DropdownMenuItem>
          <DropdownMenuItem @click="handleSortChange('waiting_longest')">
            {{ $t('conversation.sort.waitingLongest') }}
          </DropdownMenuItem>
          <DropdownMenuItem @click="handleSortChange('next_sla_target')">
            {{ $t('conversation.sort.nextSLATarget') }}
          </DropdownMenuItem>
          <DropdownMenuItem @click="handleSortChange('priority_first')">
            {{ $t('conversation.sort.priorityFirst') }}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>

    <!-- Content -->
    <div class="min-h-0 flex-1 scroll-pb-16 overscroll-contain" :class="isTable ? 'overflow-auto' : 'overflow-y-auto'" @keydown.down.exact="moveFocus($event, 1)" @keydown.up.exact="moveFocus($event, -1)">
      <EmptyList
        v-if="showEmpty"
        key="empty"
        class="px-4 py-8"
        :title="t('conversation.noConversationsFound')"
        :message="t('conversation.tryAdjustingFilters')"
        :icon="Inbox"
      />

      <EmptyList
        v-if="hasErrored"
        key="error"
        class="px-4 py-8"
        :title="t('conversation.couldNotFetch')"
        :message="conversationStore.conversations.errorMessage"
        :icon="MessageCircleWarning"
      />

      <ConversationTable
        v-if="isTable && !hasErrored && !showEmpty"
        :conversations="conversationStore.conversationsList"
        :columns="display.columns.value"
        :compact="display.compact.value"
        :loading="conversationStore.conversations.loading"
        @move="display.moveColumn"
        @reorder="display.setColumnOrder"
        @hide="display.toggleColumn"
        @resize="display.resizeColumn"
      />

      <div
        v-else-if="!isTable && !hasErrored && !conversationStore.conversations.loading"
        class="divide-y divide-border"
        :class="{ 'border-b border-border': hasConversations }"
      >
        <ConversationListItem
          v-for="conversation in conversationStore.conversationsList"
          :key="conversation.uuid"
          :conversation="conversation"
          :card="display.card.value"
          :shows-status="mixesStatuses"
          class="transition-colors duration-200"
        />
      </div>

      <div v-if="!isTable && conversationStore.conversations.loading">
        <ConversationListItemSkeleton v-for="i in 12" :key="i" :index="i - 1" :card="display.card.value" />
      </div>

      <!-- Load More -->
      <div
        v-if="!hasErrored && (conversationStore.conversations.hasMore || hasConversations)"
        class="sticky left-0 flex justify-center items-center px-5 pb-16 pt-5"
      >
        <Button
          v-if="conversationStore.conversations.hasMore"
          type="button"
          variant="ghost"
          size="sm"
          @click="conversationStore.fetchNextConversations"
          :disabled="conversationStore.conversations.fetching"
          :aria-busy="conversationStore.conversations.fetching || undefined"
          class="text-muted-foreground max-md:h-11 [&_svg]:size-3.5"
        >
          <Loader2
            v-if="conversationStore.conversations.fetching"
            class="animate-spin"
            aria-hidden="true"
          />
          {{
            conversationStore.conversations.fetching
              ? t('globals.terms.loading')
              : t('globals.terms.loadMore')
          }}
        </Button>
        <p
          class="text-sm text-muted-foreground"
          v-else-if="conversationStore.conversationsList.length > 10"
        >
          {{ $t('conversation.allLoaded') }}
        </p>
      </div>
    </div>

    <ConversationListDisplayMenu :display="display" />
  </div>
</template>

<script setup>
const FILTER_TRIGGER_CLASS = 'min-w-0 justify-start gap-1.5 px-2 text-xs'

import { computed, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Inbox, MessageCircleWarning, ChevronDown, Loader2 } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger
} from '@shared-ui/components/ui/dropdown-menu'
import { SidebarTrigger } from '@shared-ui/components/ui/sidebar'
import { useConversationStore } from '@/stores/conversation'
import { useTeamStore } from '@/stores/team'
import { useBulkActionPermissions } from '@/composables/useBulkActionPermissions'
import EmptyList from '@/features/conversation/list/ConversationEmptyList.vue'
import ConversationBulkActionToolbar from '@/features/conversation/list/ConversationBulkActionToolbar.vue'
import ConversationListDisplayMenu from '@/features/conversation/list/ConversationListDisplayMenu.vue'
import ConversationListItem from '@/features/conversation/list/ConversationListItem.vue'
import ConversationListItemSkeleton from '@/features/conversation/list/ConversationListItemSkeleton.vue'
import ConversationTable from '@/features/conversation/list/ConversationTable.vue'
import { focusConversation } from '@/features/conversation/list/conversationFocus'
import { useConversationListDisplay } from '@/features/conversation/list/useConversationListDisplay'
import { useListStatus } from '@/features/conversation/list/useListStatus'
import { useCustomAttributeStore } from '@/stores/customAttributes'

const conversationStore = useConversationStore()
const teamStore = useTeamStore()
const { canBulkAct } = useBulkActionPermissions()
const route = useRoute()
const { t } = useI18n()
const display = useConversationListDisplay()
const { isTable } = display
// The table header shows the current sort, unless its column is hidden or there is no table.
const headerShowsSort = computed(
  () =>
    isTable.value &&
    !hasErrored.value &&
    !showEmpty.value &&
    display.columns.value.some((column) =>
      [column.asc, column.desc].includes(conversationStore.conversations.sortField)
    )
)
const { canPickStatus, statusOptions, statusLabel, mixesStatuses, pickStatus } = useListStatus()

useCustomAttributeStore().fetchCustomAttributes()

watch(
  () => conversationStore.conversationsList.map((conversation) => conversation.assigned_team_id),
  teamStore.ensureTeamIDs,
  { immediate: true }
)

const moveFocus = (event, step) => {
  if (event.target.closest('a') && focusConversation(step)) event.preventDefault()
}

const hasSelection = computed(() => conversationStore.selectedCount > 0)

const title = computed(() => {
  const typeKey = route.meta?.typeKey?.(route)
  if (typeKey) {
    return t(typeKey)
  }
  const key = route.meta?.titleKey
  if (!key) return ''
  return t(key, route.meta?.titleCount || 1)
})

const handleSortChange = (order) => {
  conversationStore.setListSortField(order)
}

const hasConversations = computed(() => conversationStore.conversationsList.length !== 0)
const hasErrored = computed(() => !!conversationStore.conversations.errorMessage)
const showEmpty = computed(
  () =>
    !hasConversations.value &&
    !hasErrored.value &&
    !conversationStore.conversations.loading &&
    conversationStore.conversations.initialized
)
</script>
