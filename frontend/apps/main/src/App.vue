<template>
  <div class="flex h-dvh w-full gap-1 bg-canvas p-1 text-foreground">
    <SidebarProvider v-if="!isMobile" style="--sidebar-width: 3rem" class="w-auto z-50">
      <ShadcnSidebar collapsible="none" class="overflow-hidden rounded-xl">
        <SidebarContent>
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                <PrimaryNavItems variant="rail" />
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        </SidebarContent>
        <SidebarFooter>
          <SidebarMenu>
            <SidebarMenuItem>
              <Tooltip>
                <TooltipTrigger as-child>
                  <NotificationBell />
                </TooltipTrigger>
                <TooltipContent side="right">
                  <p>{{ t('globals.terms.notification', 2) }}</p>
                </TooltipContent>
              </Tooltip>
            </SidebarMenuItem>
            <SidebarMenuItem>
              <SidebarNavUser />
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarFooter>
      </ShadcnSidebar>
    </SidebarProvider>

    <!-- Main sidebar that collapses -->
    <div class="flex-1 min-w-0">
      <Sidebar
        :userTeams="userStore.teams"
        :userViews="viewStore.views"
        :sharedViews="sharedViewStore.sharedViewList"
        @create-view="createView"
        @edit-view="editView"
        @delete-view="deleteView"
        @create-conversation="openCreateConversation()"
      >
        <div
          class="flex h-full min-h-0 flex-col overflow-hidden rounded-xl"
          :class="
            route.path.startsWith('/inboxes') && route.name !== 'search'
              ? 'bg-canvas'
              : 'border border-border bg-card'
          "
        >
          <ConnectionBanner />

          <!-- Show admin banner only in admin routes -->
          <AdminBanner v-if="route.path.startsWith('/admin')" />

          <!-- Common header for all pages -->
          <PageHeader />

          <!-- Main content -->
          <!-- Each contact gets its own page, so a late response never lands on another contact. -->
          <RouterView
            :key="route.name === 'contact-detail' ? route.params.id : undefined"
            class="min-h-0 flex-1"
          />
        </div>
        <ViewForm v-model:openDialog="openCreateViewForm" v-model:view="view" />
      </Sidebar>
    </div>
  </div>

  <!-- Command box -->
  <Command />

  <!-- Create conversation dialog -->
  <CreateConversation
    v-if="openCreateConversationDialog"
    ref="createConversationRef"
    v-model="openCreateConversationDialog"
    :initial-contact="createConversationContact"
    :start-minimized="createConversationMinimized"
  />

  <KeyboardShortcutsDialog v-model:open="showShortcuts" />
</template>

<script setup>
import { onMounted, ref, watch } from 'vue'
import { useStorage } from '@vueuse/core'
import { RouterView } from 'vue-router'
import { useUserStore } from './stores/user'
import { initWS } from './websocket.js'
import { EMITTER_EVENTS } from './constants/emitterEvents.js'
import { useEmitter } from './composables/useEmitter'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useConversationStore } from './stores/conversation'
import { CONVERSATION_LIST_TYPE } from './constants/conversation'
import { useInboxStore } from './stores/inbox'
import { useUsersStore } from './stores/users'
import { useTeamStore } from './stores/team'
import { useSlaStore } from './stores/sla'
import { useSharedViewStore } from './stores/sharedView'
import { useTagStore } from './stores/tag'
import { useCustomAttributeStore } from './stores/customAttributes'
import { useIdleDetection } from './composables/useIdleDetection'
import { useNotificationStore } from './stores/notification'
import { useAiPromptStore } from '@main/stores/aiPrompt'
import { useViewStore } from './stores/view'
import { useKeyboardShortcutsDialog } from './composables/useKeyboardShortcutsDialog'
import KeyboardShortcutsDialog from './components/KeyboardShortcutsDialog.vue'
import { initAudioContext } from '@shared-ui/composables/useNotificationSound'
import PageHeader from './components/layout/PageHeader.vue'
import ViewForm from '@/features/view/ViewForm.vue'
import AdminBanner from '@/components/banner/AdminBanner.vue'
import ConnectionBanner from '@/components/banner/ConnectionBanner.vue'
import { toast as sooner } from 'vue-sonner'
import Sidebar from '@main/components/sidebar/Sidebar.vue'
import Command from '@/features/command/CommandBox.vue'
import CreateConversation from '@/features/conversation/CreateConversation.vue'
import { hasNewConversationDraft } from '@/features/conversation/useNewConversationDraft.js'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import {
  Sidebar as ShadcnSidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarMenu,
  SidebarGroupContent,
  SidebarMenuItem,
  SidebarProvider
} from '@shared-ui/components/ui/sidebar'
import { Tooltip, TooltipContent, TooltipTrigger } from '@shared-ui/components/ui/tooltip'
import SidebarNavUser from '@main/components/sidebar/SidebarNavUser.vue'
import NotificationBell from '@main/components/sidebar/NotificationBell.vue'
import PrimaryNavItems from '@main/components/sidebar/PrimaryNavItems.vue'
import { useIsMobile } from '@shared-ui/composables'
import api from '@main/api'
import { usePushNotifications } from '@/composables/usePushNotifications'

const route = useRoute()
const emitter = useEmitter()
const isMobile = useIsMobile()

// Remember last inbox path so navigating back from admin/contacts/reports restores it
const lastInboxPath = useStorage('lastInboxPath', '')
const userStore = useUserStore()
const conversationStore = useConversationStore()
watch(
  () => route.path,
  (path) => {
    if (path.startsWith('/inboxes') && path !== '/inboxes/search') {
      lastInboxPath.value = path
    }
  },
  { immediate: true }
)

// Opening a conversation inside an inbox does not change the inbox path used here.
watch(
  () => route.path.replace(/\/conversation\/.*$/, ''),
  (inboxPath) => {
    if (inboxPath.startsWith('/inboxes') && inboxPath !== '/inboxes/search') {
      conversationStore.fetchSidebarCounts()
    }
  }
)
const usersStore = useUsersStore()
const teamStore = useTeamStore()
const inboxStore = useInboxStore()
const slaStore = useSlaStore()
const sharedViewStore = useSharedViewStore()
const tagStore = useTagStore()
const customAttributeStore = useCustomAttributeStore()
const viewStore = useViewStore()
const { open: showShortcuts } = useKeyboardShortcutsDialog()
const view = ref({})
const openCreateViewForm = ref(false)
const hasSavedDraft = hasNewConversationDraft(window.localStorage)
const openCreateConversationDialog = ref(hasSavedDraft)
const createConversationContact = ref(null)
const createConversationMinimized = ref(hasSavedDraft)
const createConversationRef = ref(null)
const { t } = useI18n()
const notificationStore = useNotificationStore()
const aiPromptStore = useAiPromptStore()
const pushNotifications = usePushNotifications()

// Update browser tab title with unread notification count.
// Watch both unreadCount and route so the prefix is preserved after navigation.
watch([() => notificationStore.unreadCount, () => route.fullPath], ([count]) => {
  const base = document.title.replace(/^\(\d+\)\s*/, '')
  document.title = count > 0 ? `(${count}) ${base}` : base
})

initWS()
useIdleDetection()

// Unlock audio on first user interaction (browser autoplay policy)
const unlockAudio = () => {
  initAudioContext()
  document.removeEventListener('click', unlockAudio)
  document.removeEventListener('touchstart', unlockAudio)
}
document.addEventListener('click', unlockAudio)
document.addEventListener('touchstart', unlockAudio)

onMounted(() => {
  initToaster()
  listenViewRefresh()
  emitter.on(EMITTER_EVENTS.OPEN_CREATE_CONVERSATION, openCreateConversation)
  emitter.on(EMITTER_EVENTS.OPEN_VIEW_FORM, createView)
  initStores()
})

const openCreateConversation = ({ contact = null } = {}) => {
  createConversationContact.value = contact
  createConversationMinimized.value = false
  createConversationRef.value?.restore()
  openCreateConversationDialog.value = true
}

// Initialize data stores
const initStores = async () => {
  if (!userStore.userID) {
    await userStore.getCurrentUser()
  }
  await Promise.allSettled([
    viewStore.fetchViews(),
    sharedViewStore.loadSharedViews(),
    conversationStore.fetchStatuses(),
    conversationStore.fetchPriorities(),
    conversationStore.fetchAllDrafts(),
    usersStore.fetchUsers(),
    teamStore.fetchTeams(),
    inboxStore.fetchInboxes(),
    slaStore.fetchSlas(),
    tagStore.fetchTags(),
    customAttributeStore.fetchCustomAttributes(),
    aiPromptStore.fetchPrompts(),
    refreshPushSubscription()
  ])
}

const refreshPushSubscription = async () => {
  const { data } = await api.getNotificationPreferences()
  await pushNotifications.refresh(data.data.vapid_public_key, data.data.push_endpoints)
}

const createView = () => {
  view.value = {}
  openCreateViewForm.value = true
}

const editView = (v) => {
  view.value = { ...v }
  openCreateViewForm.value = true
}

const deleteView = async (view) => {
  try {
    await api.deleteView(view.id)
    emitter.emit(EMITTER_EVENTS.REFRESH_LIST, { model: 'view' })
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('globals.messages.deletedSuccessfully')
    })
  } catch (err) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(err).message
    })
  }
}

let toastID = 0
const initToaster = () => {
  emitter.on(EMITTER_EVENTS.SHOW_TOAST, (message) => {
    if (!message.description) return
    // The library numbers toasts from 0, and closing 0 closes all of them.
    const options = { id: ++toastID }
    if (message.variant === 'destructive') {
      sooner.error(message.description, options)
    } else if (message.variant === 'warning') {
      sooner.warning(message.description, options)
    } else if (message.variant === 'info') {
      sooner.info(message.description, options)
    } else {
      sooner.success(message.description, options)
    }
  })
}

const listenViewRefresh = () => {
  emitter.on(EMITTER_EVENTS.REFRESH_LIST, refreshViews)
}

const refreshViews = async (data) => {
  // TODO: move model to constants.
  if (data?.model === 'view') {
    openCreateViewForm.value = false
    await viewStore.fetchViews()
    if (data.id) conversationStore.fetchViewCount(data.id)
    else conversationStore.fetchSidebarCounts({ force: true })
    const openID = route.params.viewID
    // If the open view was edited its filters may have changed, refetch.
    if (openID && String(data.id) === String(openID)) {
      // Reset list and fetch conversations.
      conversationStore.setListStatus('', false)
      conversationStore.resetConversations()
      conversationStore.fetchConversationsList(true, CONVERSATION_LIST_TYPE.VIEW, 0, [], openID)
    }
  }
}
</script>

<style scoped>
:deep(.group\/sidebar-wrapper) {
  min-height: auto !important;
  height: 100%;
}
</style>
