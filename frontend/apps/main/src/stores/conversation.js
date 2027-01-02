import { defineStore } from 'pinia'
import { computed, reactive, ref, watch, watchEffect } from 'vue'
import { useRouter } from 'vue-router'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { TYPING_RECEIVE_TIMEOUT } from '@shared-ui/composables/useTypingIndicator.js'
import { deepMerge } from '@shared-ui/utils/object.js'
import { computeRecipientsFromMessage } from '@main/utils/email-recipients'
import { extractEmailAddress, resolveEmailSender, sendableAddresses } from '@main/utils/email-sender'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents'
import { subscribeToConversation, sendTypingIndicator, subscribeListReplace } from '@main/websocket'
import { playNotificationSound } from '@shared-ui/composables/useNotificationSound'
import MessageCache from '@main/utils/conversation-message-cache'
import { getI18n } from '@main/i18n'
import { CONVERSATION_LIST_TYPE, CONVERSATION_DEFAULT_STATUSES, TAG_ACTION } from '@/constants/conversation'
import { useThrottleFn, useStorage } from '@vueuse/core'
import { useUserStore } from '@/stores/user'
import { useUsersStore } from '@/stores/users'
import { useNotificationStore } from '@/stores/notification'
import { failsFilters } from '@/components/filter/filterTree'
import { delayedLoading } from '@/utils/delayed-loading'
import api, { abortConversationLists } from '@main/api'

export const useConversationStore = defineStore('conversation', () => {
  const CONV_LIST_PAGE_SIZE = 25
  const MESSAGE_LIST_PAGE_SIZE = 30
  const priorities = ref([])
  const statuses = ref([])
  const currentTo = ref([])
  const currentBCC = ref([])
  const currentCC = ref([])
  const currentFrom = ref('')
  const currentFromOptions = ref([])
  // Recipients and sender the agent has changed, kept until the next send.
  const unsentRecipients = new Map()
  let recipientsSource = ''
  const macros = ref({})
  const drafts = ref(new Map())
  const draftSessions = reactive(new Map())
  // In-memory, resets on reload.
  const selectedDraftType = ref(new Map())
  let resolveDraftsReady
  const draftsReady = new Promise((resolve) => { resolveDraftsReady = resolve })
  const areDraftsLoaded = ref(false)
  const userStore = useUserStore()
  const usersStore = useUsersStore()
  const notificationStore = useNotificationStore()
  const router = useRouter()
  const isViewingConversation = (uuid) => router.currentRoute.value.params.uuid === uuid

  const selectedUUIDs = ref(new Set())
  const readStates = new Map()

  const sidebarCounts = reactive({
    assigned: 0,
    mentioned: 0,
    unassigned: 0,
    all: 0,
    views: {}
  })

  // Navigation reuses recent counts. Mutations force a refresh.
  const SIDEBAR_COUNTS_TTL = 120_000
  const SIDEBAR_COUNTS_NOTIFICATION_THROTTLE = 10_000
  let sidebarCountsRequest = null
  let sidebarCountsFetchedAt = 0
  let sidebarCountsForceQueued = false

  async function fetchSidebarCounts ({ force = false } = {}) {
    if (sidebarCountsRequest) {
      // A request already in flight may have read the DB before this caller's mutation committed.
      if (force) sidebarCountsForceQueued = true
      return sidebarCountsRequest
    }
    if (!force && Date.now() - sidebarCountsFetchedAt < SIDEBAR_COUNTS_TTL) return

    sidebarCountsRequest = (async () => {
      try {
        const resp = await api.getSidebarCounts()
        const data = resp?.data?.data
        if (!data) return
        sidebarCounts.assigned = data.assigned || 0
        sidebarCounts.mentioned = data.mentioned || 0
        sidebarCounts.unassigned = data.unassigned || 0
        sidebarCounts.all = data.all || 0
        sidebarCounts.views = data.views || {}
        sidebarCountsFetchedAt = Date.now()
      } catch {
        // The sidebar works without counts.
      } finally {
        sidebarCountsRequest = null
        if (sidebarCountsForceQueued) {
          sidebarCountsForceQueued = false
          fetchSidebarCounts({ force: true })
        }
      }
    })()

    return sidebarCountsRequest
  }

  const refreshSidebarCounts = useThrottleFn(
    () => fetchSidebarCounts({ force: true }),
    SIDEBAR_COUNTS_NOTIFICATION_THROTTLE,
    true /** trailing **/
  )

  async function fetchViewCount (viewID) {
    try {
      const resp = await api.getViewCount(viewID)
      sidebarCounts.views[viewID] = resp?.data?.data?.count || 0
    } catch {
      // The sidebar works without counts.
    }
  }

  const priorityOptions = computed(() => {
    return priorities.value.map(p => ({ label: p.name, value: p.id }))
  })
  const statusOptions = computed(() => {
    return statuses.value.map(s => ({ label: s.name, value: s.id }))
  })
  const statusOptionsNoSnooze = computed(() =>
    statuses.value.filter(s => s.name !== CONVERSATION_DEFAULT_STATUSES.SNOOZED).map(s => ({
      label: s.name,
      value: s.id
    }))
  )

  let lastClickedUUID = null

  const selectedCount = computed(() => selectedUUIDs.value.size)
  const allSelected = computed(() => {
    const list = conversationsList.value
    return list.length > 0 && selectedUUIDs.value.size === list.length
  })

  function toggleSelect (uuid, shiftKey = false) {
    const list = conversationsList.value
    // The last clicked row can leave the list, and then there is no range to select.
    const lastIdx = list.findIndex(c => c.uuid === lastClickedUUID)
    const curIdx = list.findIndex(c => c.uuid === uuid)
    // An open conversation can be missing from the list, and bulk actions would change it unseen.
    if (curIdx === -1) return
    const next = new Set(selectedUUIDs.value)
    if (shiftKey && lastClickedUUID !== uuid && lastIdx !== -1) {
      const start = Math.min(lastIdx, curIdx)
      const end = Math.max(lastIdx, curIdx)
      for (let i = start; i <= end; i++) {
        next.add(list[i].uuid)
      }
    } else {
      if (next.has(uuid)) next.delete(uuid)
      else next.add(uuid)
    }

    lastClickedUUID = uuid
    selectedUUIDs.value = next
  }

  function selectAll () {
    selectedUUIDs.value = new Set(conversationsList.value.map(c => c.uuid))
  }

  function clearSelection () {
    selectedUUIDs.value = new Set()
    lastClickedUUID = null
  }

  function isSelected (uuid) {
    return selectedUUIDs.value.has(uuid)
  }

  // TODO: Move to constants.
  const sortFieldMap = {
    oldest: {
      model: 'conversations',
      field: 'last_message_at',
      order: 'asc'
    },
    newest: {
      model: 'conversations',
      field: 'last_message_at',
      order: 'desc'
    },
    started_first: {
      model: 'conversations',
      field: 'created_at',
      order: 'asc'
    },
    started_last: {
      model: 'conversations',
      field: 'created_at',
      order: 'desc'
    },
    waiting_longest: {
      model: 'conversations',
      field: 'waiting_since',
      order: 'asc'
    },
    next_sla_target: {
      model: 'conversations',
      field: 'next_sla_deadline_at',
      order: 'asc'
    },
    priority_first: {
      model: 'conversations',
      field: 'priority_id',
      order: 'desc'
    }
  }

  const sortFieldI18nKeys = {
    oldest: 'conversation.sort.oldestActivity',
    newest: 'conversation.sort.newestActivity',
    started_first: 'conversation.sort.startedFirst',
    started_last: 'conversation.sort.startedLast',
    waiting_longest: 'conversation.sort.waitingLongest',
    next_sla_target: 'conversation.sort.nextSLATarget',
    priority_first: 'conversation.sort.priorityFirst'
  }

  const persistedListStatus = useStorage('conversationListStatus', CONVERSATION_DEFAULT_STATUSES.OPEN)
  const persistedListSortField = useStorage('conversationListSortField', 'newest')
  if (!sortFieldMap[persistedListSortField.value]) {
    persistedListSortField.value = 'newest'
  }

  let typingTimeout = null
  const typingByUUID = reactive({})
  const typingTimeoutsByUUID = new Map()

  const conversations = reactive({
    data: [],
    listType: null,
    status: persistedListStatus.value,
    sortField: persistedListSortField.value,
    listFilters: [],
    viewID: 0,
    viewFilters: null,
    teamID: 0,
    loading: false,
    fetching: false,
    initialized: false,
    page: 1,
    hasMore: false,
    total: 0,
    errorMessage: ''
  })

  const conversation = reactive({
    data: null,
    loading: false,
    errorMessage: '',
    isTyping: false
  })

  const messages = reactive({
    data: new MessageCache(),
    pending: new Map(),
    fetchingLatest: false,
    loading: false,
    fetching: false,
    page: 1,
    // To trigger reactivity on the messages cache, simpler than making MessageCache reactive.
    version: 0,
  })

  // Convos whose message cache is stale; drained lazily by fetchMessages on next open.
  let staleConversationUUIDs = new Set()
  let messageCacheGeneration = 0
  const messageLoadingGuards = new Set()
  const CONVERSATION_CACHE_MAX = 50
  const conversationDataCache = new Map()

  function cacheConversationData (uuid, data) {
    if (!uuid || !data) return
    if (conversationDataCache.has(uuid)) conversationDataCache.delete(uuid)
    conversationDataCache.set(uuid, data)
    while (conversationDataCache.size > CONVERSATION_CACHE_MAX) {
      const oldest = conversationDataCache.keys().next().value
      if (oldest === conversation.data?.uuid) break
      conversationDataCache.delete(oldest)
    }
  }
  // A refresh can replace a request for the same page while another page is still loading.
  const listRequests = new Map()
  const emitter = useEmitter()

  const incrementMessageVersion = () => setTimeout(() => messages.version++, 0)

  function setListStatus (status, fetch = true) {
    conversations.status = status
    // Only a single status picked outside views is remembered. All, and a pick in a view, end when the agent leaves the list.
    if (status && !router.currentRoute.value.params.viewID) {
      persistedListStatus.value = status
    }
    if (fetch) {
      resetListRows()
      reFetchConversationsList()
    }
  }

  const getListStatus = computed(() => {
    return conversations.status
  })

  function setListSortField (field) {
    if (conversations.sortField === field) return
    conversations.sortField = field
    persistedListSortField.value = field
    resetListRows()
    reFetchConversationsList()
  }

  const getListSortField = computed(() => {
    const i18n = getI18n()
    const t = i18n?.global?.t || ((key) => key.split('.').pop())
    return t(sortFieldI18nKeys[conversations.sortField])
  })


  async function fetchStatuses () {
    if (statuses.value.length > 0) return
    try {
      const response = await api.getStatuses()
      statuses.value = response.data.data.map(status => ({
        ...status,
        id: status.id.toString()
      }))
      // A remembered status can point at one that has since been deleted.
      if (!statuses.value.some(s => s.name === persistedListStatus.value)) {
        persistedListStatus.value = CONVERSATION_DEFAULT_STATUSES.OPEN
        // A view shows its own status, so only a list needs to load again.
        if (conversations.status) setListStatus(CONVERSATION_DEFAULT_STATUSES.OPEN)
      }
    } catch (error) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
    }
  }

  async function fetchPriorities () {
    if (priorities.value.length > 0) return
    try {
      const response = await api.getPriorities()
      priorities.value = response.data.data.map(priority => ({
        ...priority,
        id: priority.id.toString()
      }))
    } catch (error) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
    }
  }

  function matchesAssignmentScope (conv) {
    switch (conversations.listType) {
      case CONVERSATION_LIST_TYPE.ASSIGNED:
        return conv.assigned_user_id === userStore.userID
      case CONVERSATION_LIST_TYPE.UNASSIGNED:
        return !conv.assigned_user_id && !conv.assigned_team_id
      case CONVERSATION_LIST_TYPE.TEAM_UNASSIGNED:
        return Number(conv.assigned_team_id) === Number(conversations.teamID) && !conv.assigned_user_id
      default:
        return null
    }
  }

  function belongsToList (conv) {
    const matched = matchesAssignmentScope(conv)
    return matched === null ? !conv.left_view : matched
  }

  const statusID = (name) => statuses.value.find(s => s.name === name)?.id

  // Checks only the fields that agents change directly. A status, priority or view that is not loaded here never fails.
  function failsView (conv) {
    return failsFilters(conversations.viewFilters, {
      // A picked status takes the place of the view's own, and the list checks it separately.
      status_id: conversations.status ? undefined : statusID(conv.status),
      // Live updates change the priority name and leave the row's priority_id as it was.
      priority_id: conv.priority ? priorities.value.find(p => p.name === conv.priority)?.id : conv.priority,
      assigned_user_id: conv.assigned_user_id,
      assigned_team_id: conv.assigned_team_id
    })
  }

  const conversationsList = computed(() => {
    if (!conversations.data) return []
    return conversations.data.filter(isInCurrentList).sort((a, b) => {
      const field = sortFieldMap[conversations.sortField]?.field
      if (!a[field] && !b[field]) return 0
      if (!a[field]) return 1       // null goes last
      if (!b[field]) return -1
      const order = sortFieldMap[conversations.sortField]?.order
      return order === 'asc'
        ? new Date(a[field]) - new Date(b[field])
        : new Date(b[field]) - new Date(a[field])
    })
  })

  const currentConversationHasMoreMessages = computed(() => {
    return messages.data.hasMore(conversation.data?.uuid)
  })

  const conversationMessages = computed(() => {
    return messages.data.getAllPagesMessages(conversation.data?.uuid)
  })

  // Private notes can be deleted and pending replies have no server UUID yet.
  const latestPublicMessageUUID = computed(() =>
    conversationMessages.value.findLast(m => !m.private && m.id > 0)?.uuid || ''
  )

  function applyConversationRead (state) {
    const { conversation_uuid: uuid, last_seen_at: lastSeenAt, read_version: readVersion, is_unread: isUnread } = state
    const previous = readStates.get(uuid)
    if (previous && readVersion <= previous.read_version) return
    readStates.set(uuid, state)
    notificationStore.refreshConversationRead(uuid)
    const row = conversations.data.find(conv => conv.uuid === uuid)
    if (row && isUnread) {
      row.unread_message_count = Math.max(1, row.unread_message_count || 0)
    } else if (row && Date.parse(row.last_message_at) <= Date.parse(lastSeenAt)) {
      row.unread_message_count = 0
    }
  }

  async function markAsUnread (uuid) {
    try {
      const response = await api.markConversationAsUnread(uuid)
      applyConversationRead(response.data.data)
    } catch (err) {
      handleHTTPError(err)
    }
  }

  function incrementUnread (uuid, createdAt) {
    const row = conversations.data.find(c => c.uuid === uuid)
    if (!row || Date.parse(createdAt) <= Date.parse(readStates.get(uuid)?.last_seen_at)) return
    row.unread_message_count = Math.min((row.unread_message_count || 0) + 1, 10)
  }

  const currentContactName = computed(() => {
    if (!conversation.data?.contact) return ''
    return conversation.data?.contact.first_name + ' ' + conversation.data?.contact.last_name
  })

  const current = computed(() => {
    return conversation.data || {}
  })

  // The last conversation stays loaded after it is closed, so the route decides.
  const isConversationOpen = computed(() => {
    return Boolean(conversation.data?.uuid) && isViewingConversation(conversation.data.uuid)
  })

  // The conversation that the current recipients belong to.
  const recipientsUUID = ref('')
  const setRecipients = (uuid, lastMessageUUID, { to = [], cc = [], bcc = [] } = {}) => {
    const source = JSON.stringify([uuid, lastMessageUUID, to, cc, bcc])
    if (source === recipientsSource) return
    recipientsSource = source
    recipientsUUID.value = uuid
    currentTo.value = to
    currentCC.value = cc
    currentBCC.value = bcc
  }

  watchEffect(async () => {
    const _ = messages.version // eslint-disable-line no-unused-vars
    const conv = conversation.data
    const msgData = messages.data
    const inboxEmail = extractEmailAddress(conv?.inbox_mail)

    // Recipients only exist for email conversations.
    if (conv && conv.inbox_channel !== 'email') {
      setRecipients(conv.uuid)
      currentFrom.value = ''
      currentFromOptions.value = []
      return
    }

    if (!conv || !msgData || !inboxEmail) {
      if (conv) setRecipients(conv.uuid)
      currentFrom.value = ''
      currentFromOptions.value = []
      return
    }

    const aliases = Array.isArray(conv.inbox_aliases) ? conv.inbox_aliases : []
    const receivingAddresses = [inboxEmail, ...aliases.map(alias => alias.email)].filter(Boolean)
    const senders = sendableAddresses(conv.inbox_mail, aliases)
    currentFromOptions.value = senders

    // Skip automated messages (auto-replies, CSAT) so the prefill reflects the last human-driven recipients.
    const latestMessage = msgData.getLatestMessage(conv.uuid, ['incoming', 'outgoing'], true, true)
    if (!latestMessage) {
      setRecipients(conv.uuid)
      currentFrom.value = senders[0] || ''
      return
    }

    const lastSent = msgData.getLatestMessage(conv.uuid, ['outgoing'], true, false)
    currentFrom.value = resolveEmailSender(lastSent || latestMessage, senders)
    const recipients = computeRecipientsFromMessage(
      latestMessage,
      conv.contact?.email || '',
      [...receivingAddresses, conv?.inbox_reply_to].filter(Boolean)
    )
    setRecipients(conv.uuid, latestMessage.uuid, recipients)
  })

  const keepUnsentRecipients = (uuid, recipients) => unsentRecipients.set(uuid, recipients)
  const getUnsentRecipients = (uuid) => unsentRecipients.get(uuid)
  // Brings back the edits of a reply that was not sent. Edits made after Send win over them.
  const restoreUnsentRecipients = (uuid, edited) => {
    if (!edited) return
    unsentRecipients.set(uuid, { ...edited, ...unsentRecipients.get(uuid) })
    // A new array makes the open composer fill its fields again.
    if (recipientsUUID.value === uuid) currentTo.value = [...currentTo.value]
  }

  function resetTypingState () {
    conversation.isTyping = false
    if (typingTimeout) {
      clearTimeout(typingTimeout)
      typingTimeout = null
    }
  }

  function rememberAssignee (conv) {
    if (conv.assignee?.id > 0) usersStore.upsertUsers([conv.assignee])
  }

  async function fetchConversation (uuid) {
    const cached = conversationDataCache.get(uuid)
    if (cached) {
      conversation.data = cached
      resetTypingState()
      subscribeToConversation(uuid)
      silentRefetchConversation(uuid)
      return
    }
    const guard = delayedLoading(conversation, 'loading')
    try {
      const resp = await api.getConversation(uuid)
      if (!isViewingConversation(uuid)) return
      rememberAssignee(resp.data.data)
      conversation.data = resp.data.data
      resetTypingState()
      subscribeToConversation(uuid)
      cacheConversationData(uuid, conversation.data)
    } catch (error) {
      if (!isViewingConversation(uuid)) return
      const { message, canceled } = handleHTTPError(error)
      // Opening another conversation cancels this request before the route changes.
      if (canceled) return
      // The previous conversation would stay on screen as if it were this one.
      conversation.data = null
      conversation.errorMessage = message
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: conversation.errorMessage
      })
    } finally {
      guard.release()
    }
  }

  async function silentRefetchConversation (uuid) {
    try {
      const resp = await api.getConversation(uuid)
      if (conversation.data?.uuid === uuid) {
        rememberAssignee(resp.data.data)
        deepMerge(conversation.data, resp.data.data)
        cacheConversationData(uuid, conversation.data)
      }
    } catch (error) {
      console.warn('silent conversation refetch failed', error)
    }
  }

  const hasPendingMessages = computed(() =>
    [...messages.pending.values()].some(pending => pending.conversationUUID === conversation.data?.uuid)
  )

  // A history page can load the reply before its own request finishes.
  function clearPendingMessages (uuid) {
    for (const [messageUUID, pending] of messages.pending) {
      if (pending.conversationUUID !== uuid || !messages.data.hasMessage(uuid, messageUUID)) continue
      if (pending.updates) messages.data.updateMessage(uuid, messageUUID, pending.updates)
      messages.pending.delete(messageUUID)
    }
  }

  async function fetchMessages (uuid, fetchNextPage = false) {
    const generation = messageCacheGeneration
    if (staleConversationUUIDs.has(uuid) && messages.data.getLastFetchedPage(uuid) > 0) {
      messages.fetchingLatest = true
      try {
        const response = await api.getConversationMessages(uuid, { page: 1, page_size: MESSAGE_LIST_PAGE_SIZE })
        if (generation !== messageCacheGeneration) return
        const newMessages = response.data?.data?.results || []
        let lastAdded = null
        for (const m of newMessages) {
          if (!messages.data.hasMessage(uuid, m.uuid)) {
            messages.data.addMessage(uuid, m)
            lastAdded = m
          }
        }
        staleConversationUUIDs.delete(uuid)
        clearPendingMessages(uuid)
        if (lastAdded) {
          incrementMessageVersion()
          setTimeout(() => {
            emitter.emit(EMITTER_EVENTS.NEW_MESSAGE, { conversation_uuid: uuid, message: lastAdded })
          }, 100)
        }
      } catch (error) {
        if (generation !== messageCacheGeneration) return
        emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
          variant: 'destructive',
          description: handleHTTPError(error).message
        })
      } finally {
        if (generation === messageCacheGeneration) messages.fetchingLatest = false
      }
    }

    if (!fetchNextPage && messages.data.getLastFetchedPage(uuid) > 0) {
      return
    }

    const guard = fetchNextPage || messages.data.hasConversation(uuid) ? null : delayedLoading(messages, 'loading')
    if (guard) messageLoadingGuards.add(guard)
    messages.fetching = true
    const page = messages.data.getLastFetchedPage(uuid) + 1
    try {
      const response = await api.getConversationMessages(uuid, { page, page_size: MESSAGE_LIST_PAGE_SIZE })
      if (generation !== messageCacheGeneration) return
      const result = response.data?.data || {}
      messages.data.addMessages(uuid, result.results || [], result.page, result.total_pages)
      clearPendingMessages(uuid)
      incrementMessageVersion()
    } catch (error) {
      if (generation !== messageCacheGeneration) return
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
    } finally {
      if (guard) messageLoadingGuards.delete(guard)
      if (generation === messageCacheGeneration) {
        if (guard) guard.release()
        messages.fetching = false
      }
    }
  }

  // Keeps abandoned reply requests blocking reads until history recovery or replacement requests resolve them.
  async function refreshMessagesAfterReconnect () {
    const generation = ++messageCacheGeneration
    const abandoned = [...messages.pending]
    for (const [, pending] of abandoned) pending.updates = null
    for (const guard of messageLoadingGuards) guard.cancel()
    messageLoadingGuards.clear()
    messages.loading = false
    messages.fetching = false
    messages.fetchingLatest = false
    messages.data.invalidate()
    staleConversationUUIDs.clear()
    incrementMessageVersion()
    const uuid = router.currentRoute.value.params.uuid || conversation.data?.uuid
    if (uuid) await fetchMessages(uuid)
    if (generation !== messageCacheGeneration) return
    const failed = uuid && messages.data.getLastFetchedPage(uuid) === 0
    const retries = []
    for (const [messageUUID, pending] of abandoned) {
      if (messages.pending.get(messageUUID) !== pending) continue
      if (failed && pending.conversationUUID === uuid && !messages.data.hasMessage(uuid, messageUUID)) {
        retries.push(fetchMessage(uuid, messageUUID))
      } else {
        messages.pending.delete(messageUUID)
      }
    }
    await Promise.all(retries)
  }

  async function fetchNextMessages () {
    return fetchMessages(conversation.data.uuid, true)
  }

  // Keep live changes with the request so they take precedence over its older response.
  async function fetchMessage (conversationUUID, messageUUID) {
    const generation = messageCacheGeneration
    const pending = { conversationUUID, updates: null }
    messages.pending.set(messageUUID, pending)
    try {
      const response = await api.getConversationMessage(conversationUUID, messageUUID)
      if (generation !== messageCacheGeneration) return
      if (response?.data?.data) {
        const newMsg = { ...response.data.data, ...pending.updates }
        messages.data.addMessage(conversationUUID, newMsg)
        messages.pending.delete(messageUUID)
        incrementMessageVersion()
        return newMsg
      }
    } catch (error) {
      if (generation !== messageCacheGeneration) return
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
    }
    pending.updates = null
    staleConversationUUIDs.add(conversationUUID)
    const isCurrent = conversation.data?.uuid === conversationUUID
    if (isCurrent) await fetchMessages(conversationUUID)
    if (generation !== messageCacheGeneration) return
    if (!isCurrent || !staleConversationUUIDs.has(conversationUUID)) messages.pending.delete(messageUUID)
    return messages.data.getAllPagesMessages(conversationUUID).find(message => message.uuid === messageUUID)
  }

  async function deleteMessage (conversationUUID, messageUUID) {
    try {
      const resp = await api.deleteMessage(conversationUUID, messageUUID)
      const deletedText = resp.data.data.content
      const existing = messages.data.getAllPagesMessages(conversationUUID).find(m => m.uuid === messageUUID)
      messages.data.updateMessage(conversationUUID, messageUUID, {
        content: deletedText,
        text_content: deletedText,
        meta: { ...(existing?.meta || {}), deleted_at: new Date().toISOString() }
      })
      incrementMessageVersion()
    } catch (error) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
    }
  }

  function fetchNextConversations () {
    if (conversations.fetching || !conversations.hasMore) return
    fetchConversationsList(false, conversations.listType, conversations.teamID, conversations.listFilters, conversations.viewID, conversations.page + 1)
  }

  function reFetchConversationsList (showLoader = true) {
    fetchConversationsList(showLoader, conversations.listType, conversations.teamID, conversations.listFilters, conversations.viewID, conversations.page)
  }

  async function fetchFirstPageConversations () {
    await fetchConversationsList(false, conversations.listType, conversations.teamID, conversations.listFilters, conversations.viewID, 1)
  }

  async function fetchConversationsList (showLoader = true, listType = null, teamID = 0, filters = [], viewID = 0, page = 0) {
    if (!listType) return
    if (conversations.listType !== listType || conversations.teamID !== teamID || conversations.viewID !== viewID) {
      resetConversations()
    }
    conversations.listType = listType
    if (teamID) conversations.teamID = teamID
    if (viewID) conversations.viewID = viewID
    // An empty status lists every status, so the filter of the last one goes too.
    filters = filters.filter(f => f.model !== 'conversation_statuses')
    if (conversations.status) {
      filters.push({
        model: 'conversation_statuses',
        field: 'name',
        operator: 'equals',
        value: conversations.status
      })
    }
    conversations.listFilters = filters
    if (page === 0) page = conversations.page
    const guard = listRequests.get(page)?.guard ?? (showLoader ? delayedLoading(conversations, 'loading') : null)
    const request = { guard }
    listRequests.set(page, request)
    conversations.fetching = true
    const isStale = () => listRequests.get(page) !== request
    try {
      conversations.errorMessage = ''
      const response = await makeConversationListRequest(listType, teamID, viewID, filters, page)
      if (isStale()) return
      if (listType === CONVERSATION_LIST_TYPE.VIEW) {
        // A view edited elsewhere starts over with its new filters, just like a local edit.
        const saved = response.data.data.filters
        if (conversations.viewFilters && JSON.stringify(saved) !== JSON.stringify(conversations.viewFilters)) {
          resetConversations()
          conversations.status = ''
          return fetchFirstPageConversations()
        }
        conversations.viewFilters = saved
      }
      processConversationListResponse(response)
    } catch (error) {
      if (isStale()) return
      if (conversations.data.length === 0) {
        conversations.errorMessage = handleHTTPError(error).message
        conversations.total = 0
      }
    } finally {
      if (!isStale()) {
        guard?.release()
        listRequests.delete(page)
        conversations.initialized = true
        conversations.fetching = listRequests.size > 0
      }
    }
  }

  async function makeConversationListRequest (listType, teamID, viewID, filters, page) {
    filters = filters.length > 0 ? JSON.stringify(filters) : []
    switch (listType) {
      case CONVERSATION_LIST_TYPE.ASSIGNED:
        return await api.getAssignedConversations({
          page: page,
          page_size: CONV_LIST_PAGE_SIZE,
          order_by: sortFieldMap[conversations.sortField].model + "." + sortFieldMap[conversations.sortField].field,
          order: sortFieldMap[conversations.sortField].order,
          filters
        })
      case CONVERSATION_LIST_TYPE.UNASSIGNED:
        return await api.getUnassignedConversations({
          page: page,
          page_size: CONV_LIST_PAGE_SIZE,
          order_by: sortFieldMap[conversations.sortField].model + "." + sortFieldMap[conversations.sortField].field,
          order: sortFieldMap[conversations.sortField].order,
          filters
        })
      case CONVERSATION_LIST_TYPE.ALL:
        return await api.getAllConversations({
          page: page,
          page_size: CONV_LIST_PAGE_SIZE,
          order_by: sortFieldMap[conversations.sortField].model + "." + sortFieldMap[conversations.sortField].field,
          order: sortFieldMap[conversations.sortField].order,
          filters
        })
      case CONVERSATION_LIST_TYPE.TEAM_UNASSIGNED:
        return await api.getTeamUnassignedConversations(teamID, {
          page: page,
          page_size: CONV_LIST_PAGE_SIZE,
          order_by: sortFieldMap[conversations.sortField].model + "." + sortFieldMap[conversations.sortField].field,
          order: sortFieldMap[conversations.sortField].order,
          filters
        })
      case CONVERSATION_LIST_TYPE.VIEW:
        return await api.getViewConversations(viewID, {
          page: page,
          page_size: CONV_LIST_PAGE_SIZE,
          order_by: sortFieldMap[conversations.sortField].model + "." + sortFieldMap[conversations.sortField].field,
          order: sortFieldMap[conversations.sortField].order,
          status_id: statusID(conversations.status)
        })
      case CONVERSATION_LIST_TYPE.MENTIONED:
        return await api.getMentionedConversations({
          page: page,
          page_size: CONV_LIST_PAGE_SIZE,
          order_by: sortFieldMap[conversations.sortField].model + "." + sortFieldMap[conversations.sortField].field,
          order: sortFieldMap[conversations.sortField].order,
          filters
        })
      default:
        throw new Error('Invalid conversation list type: ' + listType)
    }
  }

  function trimListToCurrentPage () {
    const maxLen = conversations.page * CONV_LIST_PAGE_SIZE
    if (conversations.data.length > maxLen) {
      conversations.data.splice(maxLen).forEach(c => selectedUUIDs.value.delete(c.uuid))
    }
  }

  function mergeIntoList (uuid, payload) {
    const existing = conversations.data?.find(c => c.uuid === uuid)
    if (existing) deepMerge(existing, payload)
    return existing
  }

  // With one page loaded the response is the whole list. With more, a missing row may only rank lower, so just the hidden rows go.
  function dropStaleViewRows (results) {
    const returned = new Set(results.map(c => c.uuid))
    conversations.data = conversations.data.filter(c => {
      const keep = conversations.page > 1 ? isInCurrentList(c) : returned.has(c.uuid)
      if (!keep) selectedUUIDs.value.delete(c.uuid)
      return keep
    })
  }

  function processConversationListResponse (response) {
    const apiResponse = response.data.data
    const newConversations = []
    for (const conv of apiResponse.results) {
      rememberAssignee(conv)
      // The server applied the view's filters, so every returned row belongs in the list.
      conv.left_view = false
      if (!mergeIntoList(conv.uuid, conv)) newConversations.push(conv)
    }
    conversations.page = Math.max(conversations.page, apiResponse.page)
    conversations.hasMore = apiResponse.total_pages > conversations.page
    if (!conversations.data) conversations.data = []
    if (apiResponse.page === 1) {
      conversations.data.unshift(...newConversations)
    } else {
      conversations.data.push(...newConversations)
    }
    if (conversations.listType === CONVERSATION_LIST_TYPE.VIEW && apiResponse.page === 1) dropStaleViewRows(apiResponse.results)
    conversations.total = apiResponse.total

    trimListToCurrentPage()

    // Re-check document.hidden in case the user returned while the refresh was in flight.
    if (pendingNotificationUUIDs.size > 0) {
      let shouldPlay = false
      for (const uuid of pendingNotificationUUIDs) {
        if (isConversationInList(uuid)) {
          shouldPlay = true
        }
      }
      pendingNotificationUUIDs.clear()
      if (shouldPlay && document.hidden) {
        playNotificationSound()
      }
    }
  }

  async function updatePriority (v) {
    try {
      await api.updateConversationPriority(conversation.data.uuid, { priority: v })
    } catch (error) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
    }
  }

  async function updateStatus (uuid, v) {
    if (!uuid) return
    const isCurrent = () => conversation.data?.uuid === uuid
    const previous = isCurrent() ? conversation.data.status : null
    if (isCurrent()) conversation.data.status = v
    try {
      await api.updateConversationStatus(uuid, { status: v })
      notificationStore.markAssignmentAsReadForConversation(uuid)
      fetchSidebarCounts({ force: true })
    } catch (error) {
      if (previous !== null && isCurrent()) conversation.data.status = previous
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
    }
  }

  async function snoozeConversation (snoozeDuration) {
    try {
      await api.updateConversationStatus(conversation.data.uuid, { status: CONVERSATION_DEFAULT_STATUSES.SNOOZED, snoozed_until: snoozeDuration })
      fetchSidebarCounts({ force: true })
    } catch (error) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
    }
  }

  function applyTagsLocally (uuid, action, tags) {
    const targets = []
    const listConv = conversations.data?.find(c => c.uuid === uuid)
    if (listConv) targets.push(listConv)
    if (conversation.data?.uuid === uuid) targets.push(conversation.data)

    for (const conv of targets) {
      if (!Array.isArray(conv.tags)) conv.tags = []
      if (action === TAG_ACTION.ADD) {
        for (const t of tags) {
          if (!conv.tags.includes(t)) conv.tags.push(t)
        }
      } else if (action === TAG_ACTION.SET) {
        conv.tags = [...tags]
      } else if (action === TAG_ACTION.REMOVE) {
        conv.tags = conv.tags.filter(t => !tags.includes(t))
      }
    }
  }

  async function updateConversationTags (uuid, action, tags) {
    const source = conversation.data?.uuid === uuid
      ? conversation.data
      : conversations.data?.find(c => c.uuid === uuid)
    const previous = source ? [...(source.tags || [])] : null
    applyTagsLocally(uuid, action, tags)
    try {
      await api.upsertTags(uuid, { action, tags })
    } catch (error) {
      if (previous) applyTagsLocally(uuid, TAG_ACTION.SET, previous)
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
      throw error
    }
  }

  async function updateAssignee (type, v) {
    const conv = conversation.data
    try {
      const teamChanged =
        type === 'team' && Number(conv.assigned_team_id) !== Number(v.assignee_id)
      await api.updateAssignee(conv.uuid, type, v)
      conv[`assigned_${type}_id`] = v.assignee_id
      // Backend clears the user assignee when the team changes.
      if (teamChanged) conv.assigned_user_id = null
      fetchSidebarCounts({ force: true })
    } catch (error) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
    }
  }

  async function removeAssignee (type) {
    const conv = conversation.data
    try {
      await api.removeAssignee(conv.uuid, type)
      conv[`assigned_${type}_id`] = null
      fetchSidebarCounts({ force: true })
    } catch (error) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
    }
  }

  async function updateAssigneeLastSeen (uuid, messageUUID) {
    if (!isViewingConversation(uuid)) return
    const response = await api.updateAssigneeLastSeen(uuid, messageUUID)
    applyConversationRead(response.data.data)
  }

  function isConversationInList (uuid) {
    return Boolean(conversations.data?.find(c => c.uuid === uuid))
  }

  const pendingNotificationUUIDs = new Set()

  function addPendingNotification (uuid) {
    pendingNotificationUUIDs.add(uuid)
  }

  // trailing=true: fires one final refresh after a burst so the list converges to latest state.
  const throttledFetchFirstPage = useThrottleFn(fetchFirstPageConversations, 60000, true)

  function refreshConversationList () {
    throttledFetchFirstPage()
  }

  async function updateConversationMessage (message) {
    if (conversation.data?.uuid !== message.conversation_uuid) {
      // Lazy invalidation: refresh the cache when the user next opens this convo, not on every WS event.
      if (messages.data.hasConversation(message.conversation_uuid)) {
        staleConversationUUIDs.add(message.conversation_uuid)
      }
      return
    }

    const echoId = message.echo_id
    if (hasPendingReply(message.conversation_uuid, echoId)) {
      replacePendingMessage(message.conversation_uuid, echoId, {
        uuid: message.uuid,
        id: message.id,
        created_at: message.created_at
      })
      return
    }

    if (!messages.data.hasMessage(message.conversation_uuid, message.uuid)) {
      if (message.type === 'activity') {
        const activityMessage = {
          uuid: message.uuid,
          id: message.id,
          conversation_uuid: message.conversation_uuid,
          type: 'activity',
          content: message.preview,
          created_at: message.created_at,
          updated_at: message.created_at,
          sender_type: message.sender_type
        }
        messages.data.addMessage(message.conversation_uuid, activityMessage)
        incrementMessageVersion()
        setTimeout(() => {
          emitter.emit(EMITTER_EVENTS.NEW_MESSAGE, {
            conversation_uuid: message.conversation_uuid,
            message: activityMessage
          })
        }, 100)
        return
      }

      const fetchedMessage = await fetchMessage(message.conversation_uuid, message.uuid)
      if (fetchedMessage) {
        setTimeout(() => {
          emitter.emit(EMITTER_EVENTS.NEW_MESSAGE, {
            conversation_uuid: message.conversation_uuid,
            message: fetchedMessage
          })
        }, 100)
      }
    }
  }

  let pendingMessageSeq = 0

  function addPendingMessage (conversationUUID, content, isPrivate, author, attachments = [], textContent = '', meta = {}, waitSeconds = 0) {
    const tempUUID = `pending-${Date.now()}-${++pendingMessageSeq}`
    const pendingMessage = {
      uuid: tempUUID,
      // Stays fixed when the server uuid replaces the temp one, so the bubble is not re-rendered.
      render_key: tempUUID,
      type: 'outgoing',
      status: 'pending',
      content,
      text_content: textContent,
      content_type: 'html',
      private: isPrivate,
      sender_type: 'agent',
      sender_id: author.id,
      conversation_uuid: conversationUUID,
      created_at: new Date().toISOString(),
      author,
      attachments: attachments.map(a => ({
        uuid: a.uuid,
        name: a.filename || a.name,
        size: a.size,
        content_type: a.content_type,
        url: a.url,
        disposition: a.disposition
      })),
      meta
    }
    if (!isPrivate) unsentRecipients.delete(conversationUUID)
    messages.data.addMessage(conversationUUID, pendingMessage)
    incrementMessageVersion()
    setTimeout(() => {
      emitter.emit(EMITTER_EVENTS.NEW_MESSAGE, {
        conversation_uuid: conversationUUID,
        message: pendingMessage
      })
    }, 0)

    // Safety net: auto-remove if still pending 10 seconds after the send.
    const tempId = pendingMessage.uuid
    setTimeout(() => {
      if (messages.data.hasMessage(conversationUUID, tempId)) {
        messages.data.removeMessage(conversationUUID, tempId)
        incrementMessageVersion()
      }
    }, waitSeconds * 1000 + 10000)

    return pendingMessage.uuid
  }

  function hasPendingReply (conversationUUID, echoId) {
    return echoId?.startsWith('pending-') && messages.data.hasMessage(conversationUUID, echoId)
  }

  // Public send responses can predate live delivery updates and reconnect history.
  function confirmSentMessage (conversationUUID, tempUUID, message) {
    if (message.private) {
      replacePendingMessage(conversationUUID, tempUUID, message)
      return
    }
    const { uuid, id, created_at, content, text_content, content_type } = message
    mergeMessageUpdate({
      conversation_uuid: conversationUUID, echo_id: tempUUID,
      uuid, id, created_at, content, text_content, content_type
    })
  }

  function replacePendingMessage (conversationUUID, tempUUID, realMessage) {
    if (messages.data.hasMessage(conversationUUID, realMessage.uuid)) {
      messages.data.removeMessage(conversationUUID, tempUUID)
    } else {
      messages.data.updateMessage(conversationUUID, tempUUID, realMessage)
    }
    incrementMessageVersion()
  }

  function removePendingMessage (conversationUUID, tempUUID) {
    messages.data.removeMessage(conversationUUID, tempUUID)
    incrementMessageVersion()
  }

  function addNewConversation (conversation) {
    if (!isConversationInList(conversation.uuid)) {
      refreshConversationList()
    }
  }

  function mergeMessageUpdate (data) {
    const { conversation_uuid, uuid, echo_id, ...fields } = data
    if (messages.data.hasMessage(conversation_uuid, uuid)) {
      messages.data.updateMessage(conversation_uuid, uuid, fields)
      incrementMessageVersion()
    } else if (hasPendingReply(conversation_uuid, echo_id)) {
      replacePendingMessage(conversation_uuid, echo_id, { uuid, ...fields })
    } else {
      const pending = messages.pending.get(uuid)
      if (pending?.conversationUUID === conversation_uuid) pending.updates = { ...pending.updates, ...fields }
    }
  }

  function canPushInsert (conv) {
    const matched = matchesAssignmentScope(conv)
    if (matched !== null) return matched
    return conversations.listType === CONVERSATION_LIST_TYPE.ALL
  }

  function isInCurrentList (conv) {
    return (conversations.status === '' || conv.status === conversations.status) && belongsToList(conv)
  }

  // Keeps the list total in step when a live update moves a loaded row into or out of the current list.
  function mergeLiveUpdate (uuid, payload) {
    const existing = conversations.data?.find(c => c.uuid === uuid)
    if (!existing) return null
    const wasListed = isInCurrentList(existing)
    const failedView = failsView(existing)
    deepMerge(existing, payload)
    // Only a change counts. A returned row that already fails means the view was edited after its filters were loaded here.
    if (failsView(existing) !== failedView) {
      existing.left_view = !failedView
      if (existing.left_view) selectedUUIDs.value.delete(uuid)
    }
    const isListed = isInCurrentList(existing)
    // Bulk actions run on every selected row, so a row that left the list must not stay selected.
    if (wasListed && !isListed) selectedUUIDs.value.delete(uuid)
    if (wasListed !== isListed) {
      conversations.total = Math.max(0, conversations.total + (isListed ? 1 : -1))
    }
    return existing
  }

  function handleConvPush (payload) {
    if (!payload || !payload.uuid) return
    rememberAssignee(payload)
    // The open conversation can outlive its row in the list.
    if (conversation.data?.uuid === payload.uuid) deepMerge(conversation.data, payload)
    if (mergeLiveUpdate(payload.uuid, payload)) return
    if (!canPushInsert(payload)) return
    if (conversations.status !== '' && payload.status !== conversations.status) return
    if (!conversations.data) conversations.data = []
    conversations.data.unshift(payload)
    conversations.total += 1
    trimListToCurrentPage()
  }

  function mergeConversationUpdate (update) {
    if (conversation.data?.uuid === update.uuid) {
      deepMerge(conversation.data, update)
    }
    mergeLiveUpdate(update.uuid, update)
  }

  function mergeContactUpdate (update) {
    const { contact_id, ...fields } = update
    if (conversation.data?.contact_id === contact_id) {
      if (!conversation.data.contact) conversation.data.contact = {}
      deepMerge(conversation.data.contact, fields)
    }
    conversations?.data?.forEach(c => {
      if (c.contact_id === contact_id) {
        if (!c.contact) c.contact = {}
        deepMerge(c.contact, fields)
      }
    })
  }

  function resetConversations () {
    conversations.viewFilters = null
    resetListRows()
  }

  // Sorting and picking a status still need the saved filters to detect a shared view edit.
  function resetListRows () {
    for (const { guard } of listRequests.values()) guard?.cancel()
    listRequests.clear()
    conversations.fetching = false
    conversations.data = []
    conversations.page = 1
    conversations.initialized = false
    conversations.hasMore = false
    conversations.total = 0
    abortConversationLists()
    pendingNotificationUUIDs.clear()
    clearSelection()
  }

  function setMacro (macro, context) {
    macros.value[context] = macro
  }

  function setMacroActions (actions, context) {
    if (!macros.value[context]) {
      macros.value[context] = {}
    }
    macros.value[context].actions = actions
  }

  function getMacro (context) {
    return macros.value[context] || {}
  }

  function removeMacroAction (action, context) {
    if (!macros.value[context]) return
    macros.value[context].actions = macros.value[context].actions.filter(a => a.type !== action.type)
  }

  function resetMacro (context) {
    macros.value = { ...macros.value, [context]: {} }
  }

  function updateTypingStatus (typingData) {
    const { conversation_uuid: uuid, is_typing } = typingData

    if (conversation.data?.uuid === uuid) {
      if (typingTimeout) {
        clearTimeout(typingTimeout)
        typingTimeout = null
      }
      conversation.isTyping = is_typing
      if (is_typing) {
        typingTimeout = setTimeout(() => {
          conversation.isTyping = false
          typingTimeout = null
        }, TYPING_RECEIVE_TIMEOUT)
      }
    }

    const prev = typingTimeoutsByUUID.get(uuid)
    if (prev) clearTimeout(prev)
    if (is_typing) {
      typingByUUID[uuid] = true
      typingTimeoutsByUUID.set(uuid, setTimeout(() => {
        delete typingByUUID[uuid]
        typingTimeoutsByUUID.delete(uuid)
      }, TYPING_RECEIVE_TIMEOUT))
    } else {
      delete typingByUUID[uuid]
      typingTimeoutsByUUID.delete(uuid)
    }
  }

  function sendTyping (isTyping, otherAttributes = {}) {
    if (conversation.data?.uuid) {
      sendTypingIndicator(conversation.data.uuid, isTyping, otherAttributes.isPrivateMessage)
    }
  }

  // Order draft saves and deletes across composer remounts.
  let draftSync = Promise.resolve()
  function queueDraftSync (write) {
    draftSync = draftSync.then(write, write)
  }

  function draftMapKey (uuid, type) {
    return `${uuid}::${type}`
  }

  async function fetchAllDrafts () {
    try {
      const resp = await api.getAllDrafts()
      const newDrafts = new Map()
      if (resp.data?.data) {
        for (const draft of resp.data.data) {
          newDrafts.set(draftMapKey(draft.conversation_uuid, draft.type), draft)
        }
      }
      drafts.value = newDrafts
    } catch (e) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(e).message
      })
    } finally {
      areDraftsLoaded.value = true
      resolveDraftsReady()
    }
  }

  function getDraft (uuid, type) {
    return drafts.value.get(draftMapKey(uuid, type))
  }

  function setDraft (uuid, type, draft) {
    drafts.value.set(draftMapKey(uuid, type), draft)
    drafts.value = new Map(drafts.value)
  }

  function removeDraft (uuid, type) {
    drafts.value.delete(draftMapKey(uuid, type))
    drafts.value = new Map(drafts.value)
  }

  function hasDraft (uuid, type) {
    return drafts.value.has(draftMapKey(uuid, type))
  }

  function conversationHasDraft (uuid) {
    return hasDraft(uuid, 'reply') || hasDraft(uuid, 'private_note')
  }

  function setSelectedDraftType (uuid, type) {
    selectedDraftType.value.set(uuid, type)
    selectedDraftType.value = new Map(selectedDraftType.value)
  }

  function resolveDraftType (uuid) {
    const last = selectedDraftType.value.get(uuid)
    if (last && hasDraft(uuid, last)) return last
    if (hasDraft(uuid, 'reply')) return 'reply'
    if (hasDraft(uuid, 'private_note')) return 'private_note'
    return last || 'reply'
  }

  function conversationDraftPreview (uuid) {
    return getDraft(uuid, resolveDraftType(uuid))
  }


  function getMediaPreview (attachments) {
    if (!attachments?.length) return ''
    const contentType = attachments[0].content_type || ''
    const i18n = getI18n()
    const t = i18n?.global?.t || ((key) => key.split('.').pop())

    if (contentType.startsWith('image/')) return t('globals.terms.image')
    if (contentType.startsWith('video/')) return t('globals.terms.video')
    if (contentType.startsWith('audio/')) return t('globals.terms.audio')
    return t('globals.terms.file')
  }

  // On new conversation uuids, subscribere user to those conversations.
  watch(
    () => conversations.data?.map(c => c.uuid).sort().join(',') ?? '',
    () => subscribeListReplace(conversations.data?.map(c => c.uuid) || [])
  )

  return {
    macros,
    conversations,
    conversation,
    messages,
    conversationsList,
    conversationMessages,
    latestPublicMessageUUID,
    hasPendingMessages,
    currentConversationHasMoreMessages,
    isConversationOpen,
    current,
    currentContactName,
    recipientsUUID,
    currentTo,
    currentBCC,
    currentCC,
    currentFrom,
    currentFromOptions,
    keepUnsentRecipients,
    getUnsentRecipients,
    restoreUnsentRecipients,
    isConversationInList,
    addPendingNotification,
    mergeConversationUpdate,
    handleConvPush,
    mergeContactUpdate,
    addNewConversation,
    fetchNextMessages,
    fetchNextConversations,
    mergeMessageUpdate,
    updateAssigneeLastSeen,
    applyConversationRead,
    markAsUnread,
    incrementUnread,
    updateConversationMessage,
    snoozeConversation,
    fetchConversation,
    fetchConversationsList,
    fetchMessages,
    refreshMessagesAfterReconnect,
    updateConversationTags,
    updateAssignee,
    updatePriority,
    updateStatus,
    refreshConversationList,
    resetConversations,
    fetchFirstPageConversations,
    fetchStatuses,
    fetchPriorities,
    setListSortField,
    setListStatus,
    removeMacroAction,
    getMacro,
    setMacro,
    resetMacro,
    setMacroActions,
    removeAssignee,
    getListSortField,
    sortFieldI18nKeys,
    getListStatus,
    persistedListStatus,
    statuses,
    priorities,
    priorityOptions,
    statusOptionsNoSnooze,
    statusOptions,
    updateTypingStatus,
    typingByUUID,
    sendTyping,
    drafts,
    draftSessions,
    queueDraftSync,
    draftsReady,
    areDraftsLoaded,
    fetchAllDrafts,
    getDraft,
    setDraft,
    removeDraft,
    hasDraft,
    deleteMessage,
    conversationHasDraft,
    conversationDraftPreview,
    getMediaPreview,
    setSelectedDraftType,
    resolveDraftType,
    addPendingMessage,
    confirmSentMessage,
    removePendingMessage,
    selectedUUIDs,
    selectedCount,
    allSelected,
    toggleSelect,
    selectAll,
    clearSelection,
    isSelected,
    sidebarCounts,
    fetchSidebarCounts,
    refreshSidebarCounts,
    fetchViewCount
  }
})
