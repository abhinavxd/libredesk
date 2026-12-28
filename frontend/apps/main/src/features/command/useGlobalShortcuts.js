import { onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { hasCommandModifier, isEditableTarget, isMac, shortcutKey, shouldIgnoreShortcut } from '@shared-ui/utils/keyboard'
import { useIsMobile } from '@shared-ui/composables'
import { useConversationStore } from '@main/stores/conversation'
import { useUserStore } from '@main/stores/user'
import { useEmitter } from '@main/composables/useEmitter'
import { useKeyboardShortcutsDialog } from '@main/composables/useKeyboardShortcutsDialog'
import { useBulkActionPermissions } from '@main/composables/useBulkActionPermissions'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents'
import { permissions as perms } from '@main/constants/permissions'
import { CONVERSATION_DEFAULT_STATUSES, MACRO_CONTEXT } from '@main/constants/conversation'
import { useConversationListDisplay } from '@main/features/conversation/list/useConversationListDisplay'
import { focusConversation, focusConversationRow, focusedConversationUUID } from '@main/features/conversation/list/conversationFocus'
import { MACROS_COMMAND, useCommandPalette } from './useCommandPalette'
import { SNOOZE_COMMAND } from './providers/useConversationCommands'
import { isConversationListRoute } from './providers/useListCommands'

const onlyAlt = (event) => event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey
// The docked new conversation panel only owns keystrokes inside it.
const dialogHandlesKey = (event) =>
  event.target.closest?.('[role="dialog"]:not([data-minimized])') ||
  document.querySelector(':is([role="dialog"], [role="alertdialog"])[data-state="open"]')

export function useGlobalShortcuts() {
  const route = useRoute()
  const router = useRouter()
  const emitter = useEmitter()
  const conversationStore = useConversationStore()
  const userStore = useUserStore()
  const palette = useCommandPalette()
  const shortcutsDialog = useKeyboardShortcutsDialog()
  const { canBulkAct } = useBulkActionPermissions()
  const { isTable, setLayout } = useConversationListDisplay()
  const isMobile = useIsMobile()

  // A macro picked while typing a reply belongs to that reply, even with the new conversation panel open.
  const macroTarget = (event) =>
    event.target.closest?.('[data-reply-composer]') ? MACRO_CONTEXT.REPLY : palette.defaultContext.value

  const openMacros = (context) => {
    if (context === MACRO_CONTEXT.REPLY && !conversationStore.isConversationOpen) return false
    palette.openPalette({ parent: MACROS_COMMAND, context })
    return true
  }

  const openGroup = (parent, permission) => () => {
    if (!conversationStore.isConversationOpen || !userStore.can(permission)) return false
    palette.openPalette({ parent })
    return true
  }

  const stepConversation = (step) => () => {
    if (!isConversationListRoute(route)) return false
    if (!route.params.uuid) return focusConversation(step, conversationStore.current.uuid)
    const list = conversationStore.conversationsList
    const index = list.findIndex((c) => c.uuid === route.params.uuid)
    if (index === -1) return false
    const next = list[index + step]
    if (!next) return false
    // Focus left on another row would send Alt+X to that row.
    if (focusedConversationUUID()) focusConversationRow(next.uuid)
    // Keep Option+J and Option+K available when stepping through several conversations.
    router.push({
      name: route.name,
      params: { ...route.params, uuid: next.uuid },
      state: { skipReplyAutofocus: isMac }
    })
    return true
  }

  const setStatus = (status) => () => {
    if (!conversationStore.isConversationOpen || !userStore.can(perms.CONVERSATIONS_UPDATE_STATUS)) return false
    if (conversationStore.current.status !== status) conversationStore.updateStatus(conversationStore.current.uuid, status)
    return true
  }

  const compose = (type, permission) => () => {
    if (!conversationStore.isConversationOpen || !userStore.can(permission)) return false
    emitter.emit(EMITTER_EVENTS.REPLY_BOX_SET_TYPE, type)
    emitter.emit(EMITTER_EVENTS.REPLY_BOX_FOCUS)
    return true
  }

  const toggleComposerMinimize = () => {
    if (!conversationStore.isConversationOpen) return false
    emitter.emit(EMITTER_EVENTS.REPLY_BOX_TOGGLE_MINIMIZE)
    return true
  }

  const toggleSelectCurrent = () => {
    const uuid = focusedConversationUUID() || (conversationStore.isConversationOpen && conversationStore.current.uuid)
    if (!uuid || !canBulkAct.value) return false
    conversationStore.toggleSelect(uuid, false)
    return true
  }

  const newConversation = () => {
    if (!userStore.can(perms.CONVERSATIONS_WRITE)) return false
    emitter.emit(EMITTER_EVENTS.OPEN_CREATE_CONVERSATION, {})
    return true
  }

  // Option+L types "@" on a German Mac keyboard.
  const toggleListLayout = (event) => {
    if (isMobile.value || !isConversationListRoute(route) || isEditableTarget(event.target)) return false
    setLayout(isTable.value ? 'cards' : 'table')
    return true
  }

  const showShortcuts = () => {
    palette.closePalette()
    shortcutsDialog.show()
    return true
  }

  // Keyed by event.code: on macOS Option+letter changes event.key to a symbol.
  const altKeys = {
    KeyJ: stepConversation(-1),
    KeyK: stepConversation(1),
    KeyZ: openGroup(SNOOZE_COMMAND, perms.CONVERSATIONS_UPDATE_STATUS),
    KeyP: openGroup('conv.priority', perms.CONVERSATIONS_UPDATE_PRIORITY),
    KeyA: openGroup('conv.assign-agent', perms.CONVERSATIONS_UPDATE_USER_ASSIGNEE),
    KeyR: compose('reply', perms.MESSAGES_WRITE),
    KeyN: compose('private_note', perms.MESSAGES_WRITE_PRIVATE),
    KeyM: toggleComposerMinimize,
    KeyX: toggleSelectCurrent,
    KeyL: toggleListLayout,
    KeyC: newConversation,
    KeyE: setStatus(CONVERSATION_DEFAULT_STATUSES.RESOLVED),
    KeyO: setStatus(CONVERSATION_DEFAULT_STATUSES.OPEN)
  }

  const onKeydown = (event) => {
    if (shouldIgnoreShortcut(event) || event.repeat) return
    let handled = false
    if (hasCommandModifier(event)) {
      const key = shortcutKey(event)
      // Layouts like German put "/" on a shifted key, so it cannot require an unshifted event.
      if (event.key === '/') handled = showShortcuts()
      else if (event.shiftKey) handled = false
      else if (key === 'k') handled = (palette.togglePalette(macroTarget(event)), true)
      else if (key === 'm') handled = openMacros(macroTarget(event))
    } else if (onlyAlt(event) && altKeys[event.code] && !dialogHandlesKey(event)) {
      if (isEditableTarget(event.target)) {
        if (event.key === 'Dead' || event.getModifierState?.('AltGraph')) return
        // Option produces symbols on Mac. Other layouts can map ordinary Alt shortcuts to non-Latin letters.
        if (isMac && event.code !== `Key${event.key.toUpperCase()}`) return
      }
      handled = altKeys[event.code](event)
    }
    if (handled) event.preventDefault()
  }

  onMounted(() => window.addEventListener('keydown', onKeydown))
  onUnmounted(() => window.removeEventListener('keydown', onKeydown))
}
