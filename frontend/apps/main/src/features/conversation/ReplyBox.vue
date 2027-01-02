<template>
  <AlertDialog
    :open="!!pendingToolApproval && pendingToolConversationUUID === currentConversationUUID"
  >
    <AlertDialogContent>
      <AlertDialogHeader>
        <AlertDialogTitle>{{ $t('ai.toolApprovalTitle') }}</AlertDialogTitle>
        <AlertDialogDescription as="div">
          <ToolApprovalDetails v-if="pendingToolApproval" :approval="pendingToolApproval" />
        </AlertDialogDescription>
      </AlertDialogHeader>
      <AlertDialogFooter>
        <Button
          type="button"
          variant="outline"
          :disabled="isGenerating"
          @click="resolveGenerateToolApproval(false)"
        >
          {{ $t('globals.messages.reject') }}
        </Button>
        <Button type="button" :disabled="isGenerating" @click="resolveGenerateToolApproval(true)">
          {{ $t('globals.messages.approveAndRun') }}
        </Button>
      </AlertDialogFooter>
    </AlertDialogContent>
  </AlertDialog>

  <AlertDialog :open="showContactEmailWarning" @update:open="showContactEmailWarning = $event">
    <AlertDialogContent>
      <AlertDialogHeader>
        <AlertDialogTitle>{{ $t('replyBox.contactEmailMissing') }}</AlertDialogTitle>
        <AlertDialogDescription>
          {{
            $t('replyBox.contactEmailMissingDescription', {
              email: conversationStore.current?.contact?.email
            })
          }}
        </AlertDialogDescription>
      </AlertDialogHeader>
      <AlertDialogFooter>
        <AlertDialogCancel>{{ $t('globals.messages.cancel') }}</AlertDialogCancel>
        <AlertDialogAction @click="processSend(true, true, deferredStatus)">{{
          $t('replyBox.sendAnyway')
        }}</AlertDialogAction>
      </AlertDialogFooter>
    </AlertDialogContent>
  </AlertDialog>

  <AlertDialog :open="showMissingTagsWarning" @update:open="showMissingTagsWarning = $event">
    <AlertDialogContent>
      <AlertDialogHeader>
        <AlertDialogTitle>{{ $t('replyBox.missingTagsTitle') }}</AlertDialogTitle>
        <AlertDialogDescription>
          {{ $t('replyBox.missingTagsDescription') }}
        </AlertDialogDescription>
      </AlertDialogHeader>
      <AlertDialogFooter>
        <AlertDialogCancel>{{ $t('globals.messages.cancel') }}</AlertDialogCancel>
        <AlertDialogAction @click="processSend(false, true, deferredStatus)">{{
          $t('replyBox.sendAnyway')
        }}</AlertDialogAction>
      </AlertDialogFooter>
    </AlertDialogContent>
  </AlertDialog>

  <AlertDialog :open="showTeammateReplyWarning" @update:open="showTeammateReplyWarning = $event">
    <AlertDialogContent>
      <AlertDialogHeader>
        <AlertDialogTitle>
          {{ $t('replyBox.teammateReplied', { name: teammateReply?.author_name }) }}
        </AlertDialogTitle>
        <AlertDialogDescription>
          {{ $t('replyBox.teammateRepliedDescription') }}
        </AlertDialogDescription>
      </AlertDialogHeader>
      <p
        v-if="teammateReply?.text_content"
        class="max-h-48 overflow-y-auto whitespace-pre-line break-words rounded-md border border-border bg-muted px-3 py-2 text-sm"
      >
        {{ teammateReply.text_content }}
      </p>
      <AlertDialogFooter>
        <AlertDialogCancel>{{ $t('globals.messages.cancel') }}</AlertDialogCancel>
        <AlertDialogAction @click="sendAfterTeammateReply">{{
          $t('replyBox.sendAnyway')
        }}</AlertDialogAction>
      </AlertDialogFooter>
    </AlertDialogContent>
  </AlertDialog>

  <div class="text-foreground">
    <!-- Fullscreen editor -->
    <Dialog :open="isEditorFullscreen" @update:open="isEditorFullscreen = false">
      <DialogContent
        class="bg-card text-card-foreground p-4 flex flex-col overflow-hidden"
        :class="[
          isCramped
            ? 'top-0 left-0 translate-x-0 translate-y-0 w-full max-w-none h-[var(--visual-viewport-height,100dvh)] max-h-none rounded-none'
            : 'max-w-[60%] h-[70%] max-h-[75%] rounded-lg',
          { '!bg-private': messageType === 'private_note', 'ai-generating': isGenerating }
        ]"
        @escapeKeyDown="isEditorFullscreen = false"
        :hide-close-button="true"
      >
        <ReplyBoxContent
          v-if="isEditorFullscreen"
          ref="fullscreenContentRef"
          :isFullscreen="true"
          :isSending="isSending"
          :isDraftLoading="isDraftLoading"
          :draftKey="loadedKey"
          :uploadingFiles="uploadingFiles"
          :uploadedFiles="mediaFiles"
          v-model:htmlContent="htmlContent"
          v-model:textContent="textContent"
          :to="to"
          @update:to="editRecipient('to', $event)"
          :cc="cc"
          @update:cc="editRecipient('cc', $event)"
          :bcc="bcc"
          @update:bcc="editRecipient('bcc', $event)"
          :sendFrom="sendFrom"
          @update:sendFrom="pickSender"
          v-model:emailErrors="emailErrors"
          v-model:messageType="messageType"
          v-model:showCc="showCc"
          v-model:showBcc="showBcc"
          @toggleFullscreen="isEditorFullscreen = !isEditorFullscreen"
          @send="processSend"
          @sendAndSetStatus="processSendAndSetStatus"
          @fileUpload="handleFileUpload"
          @fileDelete="handleFileDelete"
          @filesDropped="uploadFiles"
          @aiGenerationChange="isGenerating = $event"
          :isGenerating="isGenerating"
          :canSendReply="canSendReply"
          :canSendPrivateNote="canSendPrivateNote"
          @generateReply="handleGenerateReply"
          class="h-full flex-grow"
        />
      </DialogContent>
    </Dialog>

    <div v-if="isCollapsed && !isEditorFullscreen" class="p-2">
      <Button
        type="button"
        variant="outline"
        class="w-full h-11 justify-start bg-card font-normal min-w-0"
        :class="{ '!bg-private': messageType === 'private_note', 'ai-generating': isGenerating }"
        :disabled="isReplyHeld"
        @click="focusComposer"
      >
        <Pencil class="shrink-0 text-muted-foreground" />
        <span v-if="draftPreview" class="truncate">{{ draftPreview }}</span>
        <span v-else class="truncate text-muted-foreground">
          {{
            messageType === 'private_note'
              ? $t('globals.terms.privateNote')
              : $t('globals.terms.reply')
          }}
        </span>
        <span
          v-if="attachmentCount"
          class="ml-auto flex shrink-0 items-center gap-1 text-xs text-muted-foreground"
        >
          <Paperclip class="w-3.5 h-3.5" />
          {{ attachmentCount }}
        </span>
      </Button>
    </div>

    <!-- Main Editor non-fullscreen -->
    <div
      class="bg-card text-card-foreground box m-2 px-2 pt-2 flex flex-col relative"
      :class="{ '!bg-private': messageType === 'private_note', 'ai-generating': isGenerating }"
      v-if="!isCollapsed && !isEditorFullscreen"
      @focusin="skipReplyAutofocus = false"
    >
      <ReplyBoxContent
        ref="replyBoxContentRef"
        :isHeld="isReplyHeld"
        :class="{ 'opacity-50': isReplyHeld }"
        :isFullscreen="false"
        :skipAutofocus="skipReplyAutofocus"
        @update:messageType="skipReplyAutofocus = false"
        :isSending="isSending"
        :isDraftLoading="isDraftLoading"
        :draftKey="loadedKey"
        :uploadingFiles="uploadingFiles"
        :uploadedFiles="mediaFiles"
        v-model:htmlContent="htmlContent"
        v-model:textContent="textContent"
        :to="to"
        @update:to="editRecipient('to', $event)"
        :cc="cc"
        @update:cc="editRecipient('cc', $event)"
        :bcc="bcc"
        @update:bcc="editRecipient('bcc', $event)"
        :sendFrom="sendFrom"
        @update:sendFrom="pickSender"
        v-model:emailErrors="emailErrors"
        v-model:messageType="messageType"
        v-model:showCc="showCc"
        v-model:showBcc="showBcc"
        @toggleFullscreen="openFullscreen"
        @minimize="toggleMinimize"
        @send="processSend"
        @sendAndSetStatus="processSendAndSetStatus"
        @fileUpload="handleFileUpload"
        @fileDelete="handleFileDelete"
        @filesDropped="uploadFiles"
        @aiGenerationChange="isGenerating = $event"
        :isGenerating="isGenerating"
        :canSendReply="canSendReply"
        :canSendPrivateNote="canSendPrivateNote"
        @generateReply="handleGenerateReply"
      />
    </div>
  </div>
</template>

<script setup>
import { ref, watch, computed, toRaw, nextTick, onMounted, onUnmounted } from 'vue'
import { useStorage } from '@vueuse/core'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { getTextFromHTML } from '@shared-ui/utils/string'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { MACRO_CONTEXT } from '@main/constants/conversation'
import { WHATSAPP_CHANNEL, isWhatsAppWindowOpen } from '@main/features/conversation/whatsappTemplate'
import { useUserStore } from '@main/stores/user'
import { useHeldReplyStore, HOLD_RESULT } from '@main/stores/heldReply'
import { draftKey, useDraftManager } from '@main/composables/useDraftManager'
import api from '@main/api'
import { useI18n } from 'vue-i18n'
import { useConversationStore } from '@main/stores/conversation'
import { useCollisionStore } from '@main/stores/collision'
import { useInboxStore } from '@main/stores/inbox'
import { useMacroStore } from '@main/stores/macro'
import { useNotificationStore } from '@main/stores/notification'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle
} from '@shared-ui/components/ui/alert-dialog'
import { Dialog, DialogContent } from '@shared-ui/components/ui/dialog'
import { Button } from '@shared-ui/components/ui/button'
import ToolApprovalDetails from '@/features/conversation/ToolApprovalDetails.vue'
import { Pencil, Paperclip } from 'lucide-vue-next'
import { useVisualViewportHeight } from '@main/composables/useVisualViewportHeight'
import { useIsComposerCramped } from '@main/composables/useIsComposerCramped'
import { useEmitter } from '@main/composables/useEmitter'
import { hasInlineImage, hasPendingInlineUpload } from '@main/composables/useInlineImageUpload'
import ReplyBoxContent from '@/features/conversation/ReplyBoxContent.vue'
import { UserTypeAgent } from '@/constants/user'
import { permissions as perms } from '@main/constants/permissions.js'

const { t } = useI18n()
const conversationStore = useConversationStore()
const collisionStore = useCollisionStore()
const notificationStore = useNotificationStore()
const inboxStore = useInboxStore()
const macroStore = useMacroStore()
const emitter = useEmitter()
const userStore = useUserStore()
const heldReplyStore = useHeldReplyStore()
const isCramped = useIsComposerCramped()
useVisualViewportHeight()

const canSendReply = computed(() => userStore.can(perms.MESSAGES_WRITE))
const canSendPrivateNote = computed(() => userStore.can(perms.MESSAGES_WRITE_PRIVATE))
const defaultMessageType = computed(() => (canSendReply.value ? 'reply' : 'private_note'))
const isAllowedMessageType = (type) =>
  (type === 'reply' && canSendReply.value) || (type === 'private_note' && canSendPrivateNote.value)
const resolveAllowedDraftType = (uuid) => {
  const type = conversationStore.resolveDraftType(uuid)
  return isAllowedMessageType(type) ? type : defaultMessageType.value
}

// Meta's per-type upload caps, less the 2% headroom the backend applies. Mirrors maxMediaBytes in internal/inbox/channel/whatsapp.
const WA_MAX_FILE_MB = { image: 5 * 0.98, video: 16 * 0.98, audio: 16 * 0.98, document: 100 * 0.98 }

function waMediaType(contentType = '') {
  if (['image/jpeg', 'image/png'].includes(contentType)) return 'image'
  if (['video/mp4', 'video/3gpp', 'video/3gp'].includes(contentType)) return 'video'
  if (contentType.startsWith('audio/')) return 'audio'
  return 'document'
}

// WhatsApp takes one attachment per message, so a multi-file reply is sent as several messages, the caption riding the first.
function buildWhatsAppReplyParts(content, files) {
  const parts = []
  let caption = content
  if (hasTextContent.value && waMediaType(files[0].content_type) === 'audio') {
    parts.push({ content: caption, attachments: [] })
    caption = ''
  }
  files.forEach((file, i) => parts.push({ content: i === 0 ? caption : '', attachments: [file] }))
  return parts
}

function validateWhatsAppFiles(files) {
  if (messageType.value === 'private_note') return files
  if (conversationStore.current?.inbox_channel !== WHATSAPP_CHANNEL) return files
  const valid = []
  for (const file of files) {
    const maxMB = WA_MAX_FILE_MB[waMediaType(file.type)]
    if (file.size > maxMB * 1024 * 1024) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: t('conversation.whatsapp.fileSizeExceeded', {
          name: file.name,
          size: Math.floor(maxMB)
        })
      })
    } else {
      valid.push(file)
    }
  }
  return valid
}

const handleFileUpload = (event) => uploadFiles(event.target.files)

const uploadFiles = (files) => {
  if (!conversationStore.isConversationOpen) return
  const valid = validateWhatsAppFiles(Array.from(files))
  if (valid.length) uploadAttachments(valid)
}

const messageType = defineModel('messageType', { default: 'reply' })
const skipReplyAutofocus = ref(false)
const currentConversationUUID = computed(() => conversationStore.current?.uuid || null)
// Quick back-navigation can reopen the same draft before the next conversation loads.
watch(
  [currentConversationUUID, () => conversationStore.isConversationOpen],
  ([, open]) => {
    if (open) skipReplyAutofocus.value = Boolean(window.history.state?.skipReplyAutofocus)
  },
  { immediate: true }
)

watch(
  currentConversationUUID,
  async (uuid, prevUuid) => {
    if (prevUuid) conversationStore.setSelectedDraftType(prevUuid, messageType.value)
    if (!uuid) {
      messageType.value = defaultMessageType.value
      return
    }
    const initialType = resolveAllowedDraftType(uuid)
    messageType.value = initialType
    // Prefetch may still be in flight on first load; re-resolve once drafts land.
    await conversationStore.draftsReady
    if (uuid !== currentConversationUUID.value || messageType.value !== initialType) return
    messageType.value = resolveAllowedDraftType(uuid)
  },
  { immediate: true }
)

// Set here because a minimized composer has no editor mounted.
watch(
  messageType,
  (type) => macroStore.setCurrentView(type === 'private_note' ? 'adding_private_note' : 'replying'),
  { immediate: true }
)

// Setup draft management composable, keyed per conversation and message type.
const {
  htmlContent,
  textContent,
  isLoading: isDraftLoading,
  loadedKey,
  saveDraft,
  saveContent,
  clearDraft,
  finishSend,
  mediaFiles,
  uploadingFiles,
  uploadAttachments,
  handleFileDelete,
  loadedMacroActions,
  loadedMacroID
} = useDraftManager(currentConversationUUID, messageType)

// Rest of existing state
const isEditorFullscreen = ref(false)
const isMinimized = useStorage('replyBoxMinimized', false)
const isSending = ref(false)
const isGenerating = ref(false)
const to = ref('')
const cc = ref('')
const bcc = ref('')
const sendFrom = ref('')
const senderPickedFor = ref(null)
const showCc = ref(false)
const showBcc = ref(false)
const emailErrors = ref([])
const replyBoxContentRef = ref(null)
const fullscreenContentRef = ref(null)
const activeContentRef = () =>
  isEditorFullscreen.value ? fullscreenContentRef.value : replyBoxContentRef.value
const showContactEmailWarning = ref(false)
const showMissingTagsWarning = ref(false)
const showTeammateReplyWarning = ref(false)
const teammateReply = ref(null)
let refusedRecipients = null
const pendingToolApproval = ref(null)
const pendingToolConversationUUID = ref('')
const deferredStatus = ref(null)
const isReplyHeld = computed(
  () => messageType.value === 'reply' && heldReplyStore.isHeld(currentConversationUUID.value)
)

// Only the inline editor locks. The fullscreen one would stay editable.
watch(isReplyHeld, (held) => {
  if (held) isEditorFullscreen.value = false
})

watch([currentConversationUUID, messageType], ([uuid]) => {
  // Send anyway must only send the reply it was opened for.
  showContactEmailWarning.value = false
  showMissingTagsWarning.value = false
  showTeammateReplyWarning.value = false
  if (pendingToolApproval.value && pendingToolConversationUUID.value !== uuid) {
    pendingToolApproval.value = null
    pendingToolConversationUUID.value = ''
  }
})

// A reply can arrive while a private note is open, and the note must keep its own text.
const setReplyContent = (html) => {
  if (heldReplyStore.isHeld(currentConversationUUID.value)) return
  if (messageType.value === 'reply') htmlContent.value = html
  else saveContent(currentConversationUUID.value, 'reply', html)
}

const runAiGeneration = async (requestFn) => {
  if (isGenerating.value || pendingToolApproval.value) return
  const uuid = currentConversationUUID.value
  if (!uuid) return
  isGenerating.value = true
  try {
    const resp = await requestFn(uuid)
    if (uuid !== currentConversationUUID.value) return
    const result = resp.data.data
    if (result.status === 'approval_required') {
      pendingToolApproval.value = result.approval
      pendingToolConversationUUID.value = uuid
      return
    }
    setReplyContent(result.content || '')
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isGenerating.value = false
  }
}

const handleGenerateReply = () =>
  runAiGeneration((uuid) =>
    api.aiGenerateReply({ conversation_uuid: uuid, instruction: textContent.value })
  )

const resolveGenerateToolApproval = async (approved) => {
  const approval = pendingToolApproval.value
  const uuid = pendingToolConversationUUID.value
  if (!approval || isGenerating.value) return
  isGenerating.value = true
  try {
    const resp = approved
      ? await api.approveAIToolRun(approval.run_id)
      : await api.declineAIToolRun(approval.run_id)
    const result = resp.data.data
    if (uuid !== currentConversationUUID.value) return
    if (result.status === 'approval_required') {
      pendingToolApproval.value = result.approval
      pendingToolConversationUUID.value = uuid
      return
    }
    pendingToolApproval.value = null
    pendingToolConversationUUID.value = ''
    setReplyContent(result.content || '')
  } catch (error) {
    if ([403, 404, 409].includes(error?.response?.status)) {
      pendingToolApproval.value = null
      pendingToolConversationUUID.value = ''
    }
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isGenerating.value = false
  }
}

// Copilot's "Insert into reply" replaces the draft with its answer (already HTML from the panel),
// forcing reply mode so a private note in progress does not silently receive customer-facing text.
const handleCopilotInsertReply = (html) => {
  if (!html || !canSendReply.value || heldReplyStore.isHeld(currentConversationUUID.value)) return
  skipReplyAutofocus.value = false
  isMinimized.value = false
  setReplyContent(html)
  messageType.value = 'reply'
}

const setMessageTypeFromPalette = (type) => {
  if (isGenerating.value || !isAllowedMessageType(type)) return
  skipReplyAutofocus.value = false
  messageType.value = type
}

const openFullscreen = () => {
  skipReplyAutofocus.value = false
  isEditorFullscreen.value = true
}

const focusComposer = () => {
  if (isReplyHeld.value) return
  skipReplyAutofocus.value = false
  // The cramped layout renders no editor until the fullscreen dialog opens.
  if (isCramped.value && !isEditorFullscreen.value) {
    isEditorFullscreen.value = true
    nextTick(() => fullscreenContentRef.value?.focus())
    return
  }
  if (isMinimized.value) {
    isMinimized.value = false
    nextTick(() => replyBoxContentRef.value?.focus())
    return
  }
  activeContentRef()?.focus()
}

const toggleMinimize = () => {
  // Unmounting the editor mid AI rewrite drops the result and leaves isGenerating stuck.
  if (isCramped.value || isEditorFullscreen.value || isGenerating.value) return
  isMinimized.value = !isMinimized.value
  if (!isMinimized.value) nextTick(() => replyBoxContentRef.value?.focus())
}

onMounted(() => {
  emitter.on(EMITTER_EVENTS.COPILOT_INSERT_REPLY, handleCopilotInsertReply)
  emitter.on(EMITTER_EVENTS.REPLY_BOX_SET_TYPE, setMessageTypeFromPalette)
  emitter.on(EMITTER_EVENTS.REPLY_BOX_FOCUS, focusComposer)
  emitter.on(EMITTER_EVENTS.REPLY_BOX_TOGGLE_MINIMIZE, toggleMinimize)
})

let isMounted = true
onUnmounted(() => {
  isMounted = false
  emitter.off(EMITTER_EVENTS.COPILOT_INSERT_REPLY, handleCopilotInsertReply)
  emitter.off(EMITTER_EVENTS.REPLY_BOX_SET_TYPE, setMessageTypeFromPalette)
  emitter.off(EMITTER_EVENTS.REPLY_BOX_FOCUS, focusComposer)
  emitter.off(EMITTER_EVENTS.REPLY_BOX_TOGGLE_MINIMIZE, toggleMinimize)
})

/**
 * Returns true if the editor has text content.
 */
const hasTextContent = computed(() => {
  return textContent.value.trim().length > 0
})

// textContent stays empty while the composer is collapsed, no editor is mounted to fill it.
const draftPreview = computed(() => textContent.value.trim() || getTextFromHTML(htmlContent.value))

// Remember what the agent had seen when the reply was started, so a teammate's later reply is caught on Send.
watch(
  [
    loadedKey,
    () => Boolean(draftPreview.value) || hasInlineImage(htmlContent.value) || mediaFiles.value.length > 0,
    () => conversationStore.latestPublicMessageUUID,
    () => heldReplyStore.isHeld(currentConversationUUID.value)
  ],
  ([key, hasReply, latestUUID, held]) => {
    const uuid = currentConversationUUID.value
    if (!uuid || held || key !== draftKey(uuid, 'reply')) return
    if (hasReply) collisionStore.startReply(uuid, latestUUID)
    else collisionStore.clearReply(uuid)
  },
  // Undo puts the draft back in its own watcher, and this must see the restored text.
  { immediate: true, flush: 'post' }
)

const isCollapsed = computed(() => isCramped.value || isMinimized.value)

const attachmentCount = computed(() => mediaFiles.value.length + uploadingFiles.value.length)

const processSend = async (
  skipContactEmailCheck = false,
  skipMissingTagsCheck = false,
  statusToSet = null
) => {
  if (!conversationStore.isConversationOpen || isDraftLoading.value) return
  if (isSending.value || isReplyHeld.value || uploadingFiles.value.length) return
  let hasMessageSendingErrored = false
  const editor = activeContentRef()
  const mentions = messageType.value === 'private_note' ? editor?.extractMentions() || [] : []
  isEditorFullscreen.value = false

  const html = htmlContent.value
  if (hasPendingInlineUpload(html)) return
  const hasContent = hasTextContent.value || hasInlineImage(html) || mediaFiles.value.length > 0
  const convUUID = conversationStore.current.uuid
  const contactName = conversationStore.currentContactName.trim()
  // The agent can change tabs or conversations while a send is in flight.
  const sentType = messageType.value
  const macroID = conversationStore.getMacro(MACRO_CONTEXT.REPLY)?.id
  const macroActions = conversationStore.getMacro(MACRO_CONTEXT.REPLY)?.actions || []
  const isPrivate = sentType === 'private_note'
  const replyStart = isPrivate ? '' : collisionStore.getReplyStart(convUUID)

  // A reply must never leave with the text or recipients of another conversation.
  if (loadedKey.value !== draftKey(convUUID, sentType)) return
  if (!isPrivate && fieldsUUID !== convUUID) return

  if ((isPrivate && !canSendPrivateNote.value) || (!isPrivate && !canSendReply.value)) return

  const currentInbox = inboxStore.inboxes.find((i) => i.id === conversationStore.current.inbox_id)
  if (
    !isPrivate &&
    !skipMissingTagsCheck &&
    currentInbox?.prompt_tags_on_reply &&
    !(conversationStore.current.tags?.length > 0)
  ) {
    deferredStatus.value = statusToSet
    showMissingTagsWarning.value = true
    return
  }

  if (!isPrivate && conversationStore.current.inbox_channel === WHATSAPP_CHANNEL) {
    if (!isWhatsAppWindowOpen(conversationStore.current)) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: t('conversation.whatsapp.error.windowClosed')
      })
      return
    }
  }

  if (!isPrivate && conversationStore.current.inbox_channel === 'email') {
    // Require at least one recipient in `to`.
    if (!to.value.trim()) {
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: t('replyBox.toRequired')
      })
      return
    }

    // Warn if the contact's email is not in any recipient field.
    if (!skipContactEmailCheck) {
      const contactEmail = conversationStore.current.contact?.email?.toLowerCase()
      if (contactEmail) {
        const allRecipients = [to.value, cc.value, bcc.value].join(',').toLowerCase()
        if (
          !allRecipients
            .split(',')
            .map((e) => e.trim())
            .includes(contactEmail)
        ) {
          deferredStatus.value = statusToSet
          showContactEmailWarning.value = true
          return
        }
      }
    }
  }
  const undoSeconds = userStore.undoSendSeconds
  // A wait would slow down a live chat.
  const isHeldReply =
    hasContent &&
    !isPrivate &&
    conversationStore.current.inbox_channel === 'email' &&
    undoSeconds > 0
  // isSending would block every conversation. A held reply locks only its own.
  if (!isHeldReply) isSending.value = true
  const sentIDs = new Set()
  let tempUUIDs = []

  // Add pending message to cache for instant display.
  if (hasContent) {
    const savedContent = htmlContent.value
    // Undo restores the editor's normalized HTML, which may differ from a generated reply.
    const editorContent = editor?.getHTML() ?? savedContent
    const author = {
      id: userStore.userID,
      first_name: userStore.firstName,
      last_name: userStore.lastName,
      avatar_url: userStore.avatar,
      type: 'agent'
    }
    const parsedTo =
      !isPrivate && to.value
        ? to.value
            .split(',')
            .map((e) => e.trim())
            .filter(Boolean)
        : []
    const parsedCC =
      !isPrivate && cc.value
        ? cc.value
            .split(',')
            .map((e) => e.trim())
            .filter(Boolean)
        : []
    const parsedBCC =
      !isPrivate && bcc.value
        ? bcc.value
            .split(',')
            .map((e) => e.trim())
            .filter(Boolean)
        : []
    const meta = {}
    if (parsedTo.length) meta.to = parsedTo
    if (parsedCC.length) meta.cc = parsedCC
    if (parsedBCC.length) meta.bcc = parsedBCC
    if (!isPrivate && sendFrom.value) meta.send_from = sendFrom.value

    const isWhatsAppReply =
      !isPrivate && conversationStore.current.inbox_channel === WHATSAPP_CHANNEL
    const parts =
      isWhatsAppReply && mediaFiles.value.length
        ? buildWhatsAppReplyParts(savedContent, mediaFiles.value)
        : [{ content: savedContent, attachments: [...mediaFiles.value] }]
    const sentFrom = sendFrom.value
    // Adding the pending message clears these edits.
    const editedRecipients = conversationStore.getUnsentRecipients(convUUID)

    tempUUIDs = parts.map((part, i) =>
      conversationStore.addPendingMessage(
        convUUID,
        part.content,
        isPrivate,
        author,
        part.attachments,
        i === 0 ? textContent.value : '',
        meta,
        isHeldReply ? undoSeconds : 0
      )
    )

    let restored = false
    let stopTrackingRestore = null
    if (isHeldReply) {
      saveDraft()
      const result = await heldReplyStore.hold(convUUID, undoSeconds)
      if (result !== HOLD_RESULT.SEND) {
        conversationStore.restoreUnsentRecipients(convUUID, editedRecipients)
        tempUUIDs.forEach((uuid) => conversationStore.removePendingMessage(convUUID, uuid))
        heldReplyStore.release(convUUID)
        await nextTick()
        if (result === HOLD_RESULT.LATE) {
          emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
            variant: 'destructive',
            description: t('replyBox.heldReplyFailed', { name: contactName, reason: '' })
          })
        } else if (currentConversationUUID.value === convUUID && messageType.value === sentType) {
          activeContentRef()?.focus()
        }
        return
      }
    } else {
      // Fullscreen can unmount before the editor emits the plain text for the cleared HTML.
      htmlContent.value = ''
      textContent.value = ''
      if (!isPrivate) collisionStore.clearReply(convUUID)

      // Once Undo restores the submitted text, keep subsequent edits even if the request fails.
      stopTrackingRestore = watch(htmlContent, (content) => {
        if (currentConversationUUID.value !== convUUID || messageType.value !== sentType) return
        if (content === editorContent) restored = true
      }, { flush: 'sync' })
    }

    for (const [i, part] of parts.entries()) {
      try {
        const response = await api.sendMessage(convUUID, {
          sender_type: UserTypeAgent,
          private: isPrivate,
          message: part.content,
          attachments: part.attachments.map((file) => file.id),
          mentions,
          cc: parsedCC,
          bcc: parsedBCC,
          to: parsedTo,
          echo_id: isPrivate ? '' : tempUUIDs[i],
          send_from: isPrivate ? '' : sentFrom,
          // The remaining files of a split reply must follow the part that was already sent.
          last_seen_message_uuid: i === 0 ? replyStart : ''
        })

        for (const file of part.attachments) sentIDs.add(file.id)
        if (response?.data?.data) {
          conversationStore.confirmSentMessage(convUUID, tempUUIDs[i], response.data.data)
        }
      } catch (error) {
        hasMessageSendingErrored = true
        // Drop the bubbles for everything still unsent. Parts already accepted stay in the timeline.
        tempUUIDs.slice(i).forEach((uuid) => conversationStore.removePendingMessage(convUUID, uuid))
        const { message: reason, data, status_code } = handleHTTPError(error)
        const newerReply = status_code === 409 && data?.uuid ? data : null
        if (!isPrivate) conversationStore.restoreUnsentRecipients(convUUID, editedRecipients)
        // Releasing a held reply brings its draft back.
        if (!isHeldReply) {
          finishSend(convUUID, sentType, {
            sentIDs, success: false, restoreContent: i === 0 ? savedContent : '', restored
          })
        }
        const canWarn =
          newerReply &&
          isMounted &&
          conversationStore.isConversationOpen &&
          currentConversationUUID.value === convUUID &&
          messageType.value === sentType
        // The next Send warns again unless the agent sees the reply now.
        if (!isPrivate) collisionStore.setReplyStart(convUUID, canWarn ? newerReply.uuid : replyStart)
        if (canWarn) {
          deferredStatus.value = statusToSet
          teammateReply.value = newerReply
          refusedRecipients = {
            to: parsedTo.join(', '),
            cc: parsedCC.join(', '),
            bcc: parsedBCC.join(', '),
            from: sentFrom
          }
          showTeammateReplyWarning.value = true
          break
        }
        emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
          variant: 'destructive',
          description: isHeldReply || newerReply
            ? t('replyBox.heldReplyFailed', { name: contactName, reason })
            : reason
        })
        break
      } finally {
        if (i === 0) stopTrackingRestore?.()
      }
    }

    if (!hasMessageSendingErrored) {
      notificationStore.markAssignmentAsReadForConversation(convUUID)
    }
  }

  // Apply macro actions if any.
  if (!hasMessageSendingErrored) {
    if (macroID > 0) {
      try {
        await api.applyMacro(convUUID, macroID, macroActions)
      } catch (error) {
        emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
          variant: 'destructive',
          description: handleHTTPError(error).message
        })
      }
    }
  }

  if (!hasMessageSendingErrored) {
    if (isHeldReply) {
      collisionStore.clearReply(convUUID)
      clearDraft(convUUID, sentType)
    } else finishSend(convUUID, sentType, { sentIDs, success: true, macroID })
    if (currentConversationUUID.value === convUUID && messageType.value === sentType) emailErrors.value = []
    if (statusToSet) conversationStore.updateStatus(convUUID, statusToSet)
  }
  if (isHeldReply) heldReplyStore.release(convUUID)
  else isSending.value = false
}

const processSendAndSetStatus = (status) => processSend(false, false, status)

// The teammate's reply changed the default recipients, so bring back the ones this reply was sent to.
const sendAfterTeammateReply = () => {
  to.value = refusedRecipients.to
  cc.value = refusedRecipients.cc
  bcc.value = refusedRecipients.bcc
  sendFrom.value = refusedRecipients.from
  processSend(true, true, deferredStatus.value)
}

/**
 * Watches for changes in the conversation's macro id and update message content.
 */
watch(
  () => conversationStore.getMacro('reply').id,
  (newId) => {
    // No macro set.
    if (!newId) return

    // If macro has message content, set it in the editor.
    if (conversationStore.getMacro('reply').message_content) {
      htmlContent.value = conversationStore.getMacro('reply').message_content
    }
  },
  { deep: true }
)

const pickSender = (value) => {
  sendFrom.value = value
  senderPickedFor.value = currentConversationUUID.value
  const unsent = conversationStore.getUnsentRecipients(fieldsUUID)
  conversationStore.keepUnsentRecipients(fieldsUUID, { ...unsent, from: value })
}

// Keep the agent's own sender pick while it is still allowed, since currentFrom changes whenever a new message arrives.
watch(
  [currentConversationUUID, () => conversationStore.currentFrom],
  ([uuid, value], [previousUUID] = []) => {
    if (uuid !== previousUUID) senderPickedFor.value = null
    const picked =
      senderPickedFor.value === uuid &&
      conversationStore.currentFromOptions.includes(sendFrom.value)
    if (picked) return
    const unsentFrom = conversationStore.getUnsentRecipients(uuid)?.from
    sendFrom.value = conversationStore.currentFromOptions.includes(unsentFrom) ? unsentFrom : value || ''
  },
  { immediate: true }
)

// Reset first so a loaded draft never inherits the previous conversation's macro (drafts store no message_content).
watch(
  [loadedMacroID, loadedMacroActions],
  ([id, actions]) => {
    conversationStore.resetMacro(MACRO_CONTEXT.REPLY)
    if (id > 0)
      conversationStore.setMacro({ id, actions: [...toRaw(actions)] }, MACRO_CONTEXT.REPLY)
    else if (actions.length)
      conversationStore.setMacroActions([...toRaw(actions)], MACRO_CONTEXT.REPLY)
  },
  { deep: true }
)

// The conversation that the recipient fields belong to.
let fieldsUUID = ''

// What the agent put in the fields wins over the defaults until the reply is sent.
const fillRecipients = () => {
  fieldsUUID = conversationStore.recipientsUUID
  const unsent = conversationStore.getUnsentRecipients(fieldsUUID)
  to.value = unsent?.to ?? conversationStore.currentTo.join(', ')
  cc.value = unsent?.cc ?? conversationStore.currentCC.join(', ')
  bcc.value = unsent?.bcc ?? conversationStore.currentBCC.join(', ')
  showCc.value = cc.value.length > 0
  showBcc.value = bcc.value.length > 0
  if (conversationStore.currentFromOptions.includes(unsent?.from)) pickSender(unsent.from)
}

watch(
  [
    () => conversationStore.currentTo,
    () => conversationStore.currentCC,
    () => conversationStore.currentBCC,
    () => heldReplyStore.isHeld(currentConversationUUID.value)
  ],
  fillRecipients,
  { immediate: true }
)

// Keeps only what the agent changed. To and CC stay together because a new message can move an address between them.
const editRecipient = (field, value) => {
  const fields = { to, cc, bcc }
  const defaults = {
    to: conversationStore.currentTo.join(', '),
    cc: conversationStore.currentCC.join(', '),
    bcc: conversationStore.currentBCC.join(', ')
  }
  fields[field].value = value
  const group = field === 'bcc' ? ['bcc'] : ['to', 'cc']
  const isEdited = group.some((name) => fields[name].value !== defaults[name])
  const unsent = { ...conversationStore.getUnsentRecipients(fieldsUUID) }
  for (const name of group) {
    if (!isEdited) delete unsent[name]
    // An untouched blank field may still be waiting for its messages to load.
    else if (name === field || fields[name].value) unsent[name] = fields[name].value
  }
  conversationStore.keepUnsentRecipients(fieldsUUID, unsent)
}
</script>
