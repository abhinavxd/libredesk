<template>
  <div class="flex flex-col relative h-full">
    <div ref="threadEl" class="flex-1 overflow-y-auto overscroll-contain [overflow-anchor:none]" @scroll="handleScroll">
      <div ref="contentEl" class="min-h-full px-4 pb-10 relative">
        <MessagesSkeleton :count="10" v-if="conversationStore.messages.loading" />

        <TransitionGroup
          v-else
          :key="conversationStore.current?.uuid"
          :enter-active-class="loadingOlder || addingRows ? '' : 'animate-slide-in'"
          tag="div"
        >
          <div
            v-for="row in visibleRows"
            :key="row.message.render_key || row.message.uuid"
            :data-message-uuid="row.message.uuid"
            :class="[row.spacingClass, { 'my-2': row.message.type === 'activity' }]"
          >
            <DaySeparator
              v-if="row.showDaySeparator"
              :date="row.message.created_at"
              class="mb-4"
            />
            <div v-if="!row.message.private && row.message.type !== 'activity'">
              <MessageBubble
                :message="row.message"
                :direction="row.message.type"
                :group-with-prev="row.groupWithPrev"
                :group-with-next="row.groupWithNext"
                :dark-mode="colorMode === 'dark'"
              />
            </div>
            <div v-else-if="row.message.type === 'outgoing' && row.message.private">
              <MessageBubble
                :message="row.message"
                direction="outgoing"
                :group-with-prev="row.groupWithPrev"
                :group-with-next="row.groupWithNext"
                :dark-mode="colorMode === 'dark'"
              />
            </div>
            <div v-else-if="row.message.type === 'activity'">
              <ActivityMessageBubble :message="row.message" />
            </div>
          </div>
        </TransitionGroup>
        <div ref="readMarkerEl" class="h-px" />
        <ContactTypingBubble
          :typing="conversationStore.conversation.isTyping"
          :contact="conversationStore.current?.contact"
        />
      </div>
    </div>

    <div
      v-if="olderSpinner"
      class="pointer-events-none absolute left-1/2 top-2 z-10 -translate-x-1/2 rounded-full bg-background p-2 text-muted-foreground shadow-sm"
      role="status"
    >
      <Loader2 class="size-4 animate-spin" aria-hidden="true" />
      <span class="sr-only">{{ $t('globals.terms.loading') }}</span>
    </div>

    <!-- Sticky container for the scroll arrow -->
    <ScrollToBottomButton
      class="!bottom-8"
      :is-at-bottom="!hasUserScrolled"
      :unread-count="unReadMessages"
      @scroll-to-bottom="handleScrollToBottom"
    />

    <!-- Nudge to self-assign after replying to an unassigned conversation -->
    <AssignSelfNudge
      :show="showAssignNudge"
      @assign="assignToSelf"
      @dismiss="showAssignNudge = false"
    />
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, watch, nextTick, provide } from 'vue'
import { useRoute } from 'vue-router'
import { useColorMode, useElementSize } from '@vueuse/core'
import { useConversationRead } from '@main/composables/useConversationRead'
import MessageBubble from './MessageBubble.vue'
import ActivityMessageBubble from './ActivityMessageBubble.vue'
import { useConversationStore } from '@main/stores/conversation'
import { useUserStore } from '@main/stores/user'
import { Loader2 } from 'lucide-vue-next'
import ScrollToBottomButton from '@shared-ui/components/ScrollToBottomButton'
import DaySeparator from '@shared-ui/components/DaySeparator'
import { isSameDay } from 'date-fns'
import AssignSelfNudge from './AssignSelfNudge.vue'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents'
import { useBulkActionPermissions } from '@main/composables/useBulkActionPermissions'
import MessagesSkeleton from './MessagesSkeleton.vue'
import ContactTypingBubble from './ContactTypingBubble.vue'
import { useStickyScroll } from '@shared-ui/composables'
import { delayedLoading } from '@main/utils/delayed-loading'

const MENTION_TOP_OFFSET_RATIO = 0.25
const MENTION_SETTLE_FRAMES = 3
const MENTION_MAX_ANCHOR_FRAMES = 90
const HIGHLIGHT_MS = 2500
const OLDER_MESSAGES_SCROLL_DISTANCE = 48
const EMAILS_BEFORE_FIRST_PAINT = 4
const EMAILS_PER_FRAME = 3

const route = useRoute()
const colorMode = useColorMode()

const conversationStore = useConversationStore()
const userStore = useUserStore()
const threadEl = ref(null)
const { height: threadHeight } = useElementSize(threadEl)
const contentEl = ref(null)
const readMarkerEl = ref(null)
const readReady = ref(false)
const emitter = useEmitter()
const unReadMessages = ref(0)
const showAssignNudge = ref(false)
const loadingOlder = ref(false)
// How many of the oldest loaded messages are not in the page yet. A thread fills upwards, a few emails at a time.
const hiddenRows = ref(0)
const addingRows = ref(false)
const olderSpinner = ref(false)

watch(
  () => loadingOlder.value && conversationStore.messages.fetching,
  (loading, _, onCleanup) => {
    if (!loading) {
      olderSpinner.value = false
      return
    }
    const guard = delayedLoading(olderSpinner, 'value', 100 /** delayMs **/, 0 /** minVisibleMs **/)
    onCleanup(guard.cancel)
  }
)
const { canAssignAgent } = useBulkActionPermissions()
let currentConversationUUID = ''
let openScrollDone = false
// The scrollTop last seen while the thread fills. Restoring the position shifts it too, so only the agent's own scrolling differs from it.
let settledTop = 0

useConversationRead({
  root: threadEl,
  marker: readMarkerEl,
  conversationUUID: computed(() => conversationStore.current?.uuid),
  message: computed(() => conversationStore.conversationMessages.findLast(message => message.id > 0)),
  loading: computed(() => !readReady.value || conversationStore.conversation.loading || conversationStore.messages.loading || conversationStore.messages.fetching || conversationStore.messages.fetchingLatest || conversationStore.hasPendingMessages),
  acknowledge: (uuid, messageUUID) => conversationStore.updateAssigneeLastSeen(uuid, messageUUID)
})

const assignToSelf = () => {
  conversationStore.updateAssignee('user', { assignee_id: userStore.userID })
}

const { hasUserScrolled, scrollToBottom, scrollToOffset, handleScroll: handleStickyScroll } =
  useStickyScroll(threadEl, contentEl, {
    skipAutoScroll: () => loadingOlder.value,
    onArriveBottom: () => { unReadMessages.value = 0 }
  })

const handleScroll = () => {
  handleStickyScroll()
  if (
    openScrollDone &&
    readReady.value &&
    threadEl.value?.scrollTop <= OLDER_MESSAGES_SCROLL_DISTANCE
  ) {
    loadMore()
  }
}

const handleScrollToBottom = () => {
  hasUserScrolled.value = false
  scrollToBottom()
}

const isIncomingEmail = (message) => message.type === 'incoming' && message.content_type !== 'text'

// Leaves out the messages above the given one, except for the nearest few emails and the messages between them.
const hideRowsAbove = (index, emails) => {
  const messages = conversationStore.conversationMessages
  while (index > 0 && emails > 0) {
    index--
    if (isIncomingEmail(messages[index])) emails--
  }
  hiddenRows.value = index
}

const showOlderRows = async (emails) => {
  hideRowsAbove(hiddenRows.value, emails)
  await nextTick()
}

// Returns a function that puts the first visible message back in place after messages are added above it.
const holdPosition = (thread) => {
  const threadTop = thread.getBoundingClientRect().top
  const anchor = [...thread.querySelectorAll('[data-message-uuid]')].find(
    element => element.getBoundingClientRect().bottom > threadTop
  )
  const anchorTop = anchor?.getBoundingClientRect().top
  const prevHeight = thread.scrollHeight
  const prevTop = thread.scrollTop
  const scrolledBy = prevTop - settledTop
  return () => {
    if (anchor?.isConnected) {
      scrollToOffset(thread.scrollTop + anchor.getBoundingClientRect().top - anchorTop)
    } else {
      scrollToOffset(thread.scrollHeight - prevHeight + prevTop)
    }
    settledTop = thread.scrollTop - scrolledBy
  }
}

// Emails added above the open thread build their frames only near its visible part and keep the agent's place. The others are built at once, because an empty box would show for a moment and then change its height.
provide('emailFrameLazy', {
  root: threadEl,
  holdPosition: () => holdPosition(threadEl.value),
  isLazy: () => (readReady.value ? addingRows.value || loadingOlder.value : !!route.query.scrollTo)
})

// Adds the messages still left out, a few emails per animation frame, so a long thread does not block the page.
const fillThread = () => {
  addingRows.value = hiddenRows.value > 0
  if (!addingRows.value) return
  const conversationUUID = currentConversationUUID
  settledTop = threadEl.value.scrollTop
  let scrolledUp = false
  const addRows = async () => {
    const thread = threadEl.value
    if (!thread || conversationUUID !== currentConversationUUID) return
    if (!hiddenRows.value) {
      addingRows.value = false
      // Scrolling to the top loads nothing while the thread fills, so an agent waiting there is served now.
      if (readReady.value && thread.clientHeight > 0 && thread.scrollTop <= OLDER_MESSAGES_SCROLL_DISTANCE) loadMore()
      return
    }
    const isMoving = thread.scrollTop !== settledTop
    // useStickyScroll ignores scroll events right after it scrolls and small moves near the bottom, so an agent scrolling up is noticed here.
    if (thread.scrollHeight - thread.clientHeight - thread.scrollTop <= 1) scrolledUp = false
    else if (thread.scrollTop < settledTop) scrolledUp = true
    if (scrolledUp) hasUserScrolled.value = true
    settledTop = thread.scrollTop
    // Restoring the position would stop a smooth scroll, so adding waits for it, unless the agent is close to the first message.
    if (isMoving && thread.scrollTop > thread.clientHeight) {
      requestAnimationFrame(addRows)
      return
    }
    const restorePosition = holdPosition(thread)
    await showOlderRows(EMAILS_PER_FRAME)
    restorePosition()
    requestAnimationFrame(addRows)
  }
  requestAnimationFrame(addRows)
}

const applyOpenScroll = async () => {
  const thread = threadEl.value
  if (!thread) return
  const targetUUID = route.query.scrollTo
  const targetEl = targetUUID ? thread.querySelector(`[data-message-uuid="${targetUUID}"]`) : null
  if (targetEl) {
    hasUserScrolled.value = true
    // Messages above the target collapse to max-h after mount, so re-pin until offsetTop stops moving.
    const anchorConversation = currentConversationUUID
    let lastOffset = -1
    let stableFrames = 0
    let frames = 0
    const anchorToTarget = () => {
      if (!threadEl.value || !targetEl.isConnected || anchorConversation !== currentConversationUUID) return
      const offset = targetEl.offsetTop
      scrollToOffset(Math.max(0, offset - threadEl.value.clientHeight * MENTION_TOP_OFFSET_RATIO))
      stableFrames = offset === lastOffset ? stableFrames + 1 : 0
      lastOffset = offset
      if (stableFrames < MENTION_SETTLE_FRAMES && ++frames < MENTION_MAX_ANCHOR_FRAMES) requestAnimationFrame(anchorToTarget)
      else readReady.value = true
    }
    anchorToTarget()
    fillThread()
    targetEl.classList.add('highlight-mention')
    setTimeout(() => targetEl.classList.remove('highlight-mention'), HIGHLIGHT_MS)
  } else {
    hasUserScrolled.value = false
    const conversationUUID = currentConversationUUID
    // The first row's top margin counts towards the thread's scrollHeight, so the content's own height is compared.
    while (hiddenRows.value && contentEl.value.offsetHeight <= thread.clientHeight) {
      await showOlderRows(EMAILS_BEFORE_FIRST_PAINT)
      if (conversationUUID !== currentConversationUUID) return
    }
    scrollToBottom()
    readReady.value = true
    fillThread()
  }
}

const newMessageHandler = (data) => {
  if (data.conversation_uuid !== conversationStore.current.uuid) return
  const message = data.message
  if (message?.sender_id === userStore.userID) {
    hasUserScrolled.value = false
    if (
      message.type === 'outgoing' &&
      !message.private &&
      !conversationStore.current.assigned_user_id &&
      canAssignAgent.value
    ) {
      showAssignNudge.value = true
    }
    return
  }
  if (hasUserScrolled.value) unReadMessages.value++
}

onMounted(() => {
  emitter.on(EMITTER_EVENTS.NEW_MESSAGE, newMessageHandler)
})

onUnmounted(() => {
  emitter.off(EMITTER_EVENTS.NEW_MESSAGE, newMessageHandler)
})

watch(
  () => conversationStore.current?.uuid,
  (newUUID) => {
    if (!newUUID || newUUID === currentConversationUUID) return
    currentConversationUUID = newUUID
    unReadMessages.value = 0
    openScrollDone = false
    readReady.value = false
    showAssignNudge.value = false
    hiddenRows.value = 0
    addingRows.value = false
  }
)

watch(
  () => conversationStore.current?.assigned_user_id,
  (assignedUserId) => {
    if (assignedUserId) showAssignNudge.value = false
  }
)

watch(
  () => [conversationStore.conversationMessages.length, conversationStore.messages.loading],
  ([len, loading], previous) => {
    if (loadingOlder.value && len > previous[0]) hideRowsAbove(len - previous[0], EMAILS_PER_FRAME)
    // A reconnect replaces the messages with a shorter list, which may end before the first shown row.
    if (hiddenRows.value > len) hiddenRows.value = len
    if (openScrollDone || loading || !len) return
    openScrollDone = true
    hasUserScrolled.value = !!route.query.scrollTo
    const target = conversationStore.conversationMessages.findIndex(message => message.uuid === route.query.scrollTo)
    hideRowsAbove(target === -1 ? len : target, EMAILS_BEFORE_FIRST_PAINT)
    addingRows.value = hiddenRows.value > 0
    nextTick(applyOpenScroll)
  },
  { immediate: true }
)

// Watch for typing indicator and auto-scroll if user is at bottom
watch(
  () => conversationStore.conversation.isTyping,
  (isTyping) => {
    if (isTyping && !hasUserScrolled.value) nextTick(scrollToBottom)
  }
)

const GROUP_WINDOW_MS = 60_000

const canGroup = (a, b) => {
  if (!a || !b) return false
  if (a.type === 'activity' || b.type === 'activity') return false
  if (a.type !== b.type) return false
  if (Boolean(a.private) !== Boolean(b.private)) return false
  if (a.status === 'failed' || b.status === 'failed') return false

  const aSenderId = a.author?.id ?? a.sender_id
  const bSenderId = b.author?.id ?? b.sender_id
  if (!aSenderId || aSenderId !== bSenderId) return false

  const aBucket = Math.floor(new Date(a.created_at).getTime() / GROUP_WINDOW_MS)
  const bBucket = Math.floor(new Date(b.created_at).getTime() / GROUP_WINDOW_MS)
  return aBucket === bBucket
}

const getSpacingClass = (index, groupWithPrev) => {
  if (index === 0) return 'pt-4'
  return groupWithPrev ? 'mt-1' : 'mt-4'
}

const loadMore = async () => {
  if (
    addingRows.value ||
    loadingOlder.value ||
    conversationStore.messages.loading ||
    conversationStore.messages.fetching ||
    !conversationStore.currentConversationHasMoreMessages
  ) return
  const thread = threadEl.value
  if (!thread) return
  const conversationUUID = conversationStore.current?.uuid
  const previousPage = conversationStore.messages.data.getLastFetchedPage(conversationUUID)
  const restorePosition = holdPosition(thread)
  hasUserScrolled.value = true
  loadingOlder.value = true
  try {
    await conversationStore.fetchNextMessages()
    await nextTick()
    if (conversationUUID !== conversationStore.current?.uuid || thread !== threadEl.value) return
    restorePosition()
    if (thread.scrollHeight <= thread.clientHeight) hasUserScrolled.value = false
    fillThread()
  } finally {
    loadingOlder.value = false
    if (
      conversationUUID !== conversationStore.current?.uuid ||
      conversationStore.messages.data.getLastFetchedPage(conversationUUID) > previousPage
    ) fillShortThread()
  }
}

const fillShortThread = () => {
  const thread = threadEl.value
  if (
    readReady.value &&
    thread?.clientHeight > 0 &&
    thread.scrollHeight <= thread.clientHeight
  ) loadMore()
}

watch([threadHeight, readReady], fillShortThread, { flush: 'post' })

const messageRows = computed(() => {
  const messages = conversationStore.conversationMessages
  return messages.map((message, index) => {
    const groupWithPrev = canGroup(messages[index - 1], message)
    const groupWithNext = canGroup(message, messages[index + 1])
    return {
      message,
      groupWithPrev,
      groupWithNext,
      spacingClass: getSpacingClass(index, groupWithPrev),
      showDaySeparator:
        index === 0 ||
        !isSameDay(new Date(messages[index - 1].created_at), new Date(message.created_at))
    }
  })
})
const visibleRows = computed(() => messageRows.value.slice(hiddenRows.value))
</script>

<style scoped>
/* Highlight via an opacity-faded overlay, not the element's own background, to avoid a text repaint flicker when it ends. */
.highlight-mention {
  position: relative;
}

.highlight-mention::after {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: 0.5rem;
  background-color: rgb(251 191 36 / 0.35);
  pointer-events: none;
  animation: highlightFade 2.5s ease-out forwards;
}

:global(.dark .highlight-mention::after) {
  background-color: rgb(250 204 21 / 0.2);
}

@keyframes highlightFade {
  from {
    opacity: 1;
  }
  to {
    opacity: 0;
  }
}
</style>
