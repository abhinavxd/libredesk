<template>
  <div class="focus:ring-0 focus:outline-none">
    <ReplyButtons
      v-if="quickReplies.length"
      :replies="quickReplies"
      :disabled="isSending"
      align="end"
      class="px-2 pb-2"
      @select="sendQuickReply"
    />
    <!-- Message Input -->
    <div class="p-2 border-t">
      <!-- Unified Input Container -->
      <div
        class="border border-input rounded-lg bg-background transition-colors duration-150 focus-within:border-ring focus-within:ring-1 focus-within:ring-ring"
      >
        <!-- Textarea Container -->
        <div class="p-2">
          <Textarea
            v-model="newMessage"
            @keydown="handleKeydown"
            @input="handleTyping"
            :aria-label="$t('globals.terms.typeMessage')"
            :placeholder="$t('globals.terms.typeMessage')"
            :disabled="isSending"
            maxlength="10000"
            class="w-full max-h-32 resize-none border-0 bg-transparent focus:ring-0 focus:outline-none focus-visible:ring-0 p-0 shadow-none"
            style="min-height: 20px; height: 20px"
            ref="messageInput"
          ></Textarea>
        </div>

        <!-- Actions and Send Button -->
        <div class="flex justify-between items-center px-2 pb-2">
          <!-- Message Input Actions (file upload + emoji) -->
          <MessageInputActions
            :fileUploadEnabled="config.features?.file_upload || false"
            :emojiEnabled="config.features?.emoji || false"
            :uploading="isUploading"
            :canUploadFiles="!!chatStore.currentConversation?.uuid"
            :disabled="isSending"
            @fileUpload="handleFileUpload"
            @emojiSelect="handleEmojiSelect"
          />

          <!-- Send Button -->
          <Button
            type="button"
            @click="sendMessage"
            :aria-label="$t('globals.messages.send')"
            size="sm"
            class="h-9 w-9 p-0 rounded-full disabled:opacity-50 disabled:cursor-not-allowed border-0"
            :disabled="!newMessage.trim() || isUploading || isSending"
          >
            <ArrowUp class="w-4 h-4" aria-hidden="true" />
          </Button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, nextTick, watch, onMounted } from 'vue'
import { ArrowUp } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import ReplyButtons from './ReplyButtons.vue'
import { Textarea } from '@shared-ui/components/ui/textarea'
import { useWidgetStore } from '@widget/store/widget.js'
import { useChatStore } from '@widget/store/chat.js'
import { useUserStore } from '@widget/store/user.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { sendWidgetTyping } from '@widget/websocket.js'
import { useTypingIndicator } from '@shared-ui/composables/useTypingIndicator.js'
import MessageInputActions from './MessageInputActions.vue'
import api, { saveSession } from '@widget/api/index.js'

import { useProactiveStore } from '@widget/store/proactive.js'
const proactive = useProactiveStore()
const emit = defineEmits(['error'])
const widgetStore = useWidgetStore()
const chatStore = useChatStore()
const userStore = useUserStore()
const messageInput = ref(null)
const draftKey = computed(
  () => chatStore.currentConversation?.uuid || proactive.pending?.id || 'new'
)
const newMessage = computed({
  get: () => chatStore.drafts[draftKey.value]?.text || '',
  set: (text) => {
    chatStore.drafts[draftKey.value] = { text }
  }
})
const isUploading = ref(false)
const isSending = ref(false)
const config = computed(() => widgetStore.config)
const quickReplies = computed(() => {
  if (chatStore.currentConversation?.uuid) return []
  const audience = userStore.isVisitor ? config.value.visitors : config.value.users
  return audience?.quick_replies ?? []
})

const getTextareaEl = () =>
  messageInput.value?.$el?.querySelector?.('textarea') || messageInput.value?.$el

const focusTextarea = () => {
  nextTick(() => getTextareaEl()?.focus())
}

onMounted(focusTextarea)
watch(
  () => widgetStore.isOpen,
  (open) => {
    if (open) focusTextarea()
  }
)

// Setup typing indicator
const { startTyping, stopTyping } = useTypingIndicator((isTyping) => {
  if (chatStore.currentConversation?.uuid) {
    sendWidgetTyping(isTyping, chatStore.currentConversation.uuid)
  }
})

const initChatConversation = async (messageText, tempMessageID) => {
  const session = userStore.userSessionToken
  const resp = await api.initChatConversation({ message: messageText, ...proactive.replyPayload() })
  if (userStore.userSessionToken !== session) return
  const isCurrent = chatStore.pendingFirstMessage?.uuid === tempMessageID
  // Concurrent anonymous starts create separate sessions. Only the active one can sign in.
  if (!session && !isCurrent) return
  const {
    conversation,
    session_token,
    user,
    messages,
    business_hours_id,
    working_hours_utc_offset
  } = resp.data.data
  conversation.business_hours_id = business_hours_id
  conversation.working_hours_utc_offset = working_hours_utc_offset

  if (!userStore.userSessionToken && session_token) {
    saveSession(session_token, user, userStore, true)
  }

  // Add the new conversation to the list
  chatStore.addConversationToList(conversation)

  // A late response must not replace a newer chat or its pending message.
  if (!isCurrent) return
  chatStore.setCurrentConversation(conversation)
  chatStore.replaceMessages(messages)
  proactive.replied()
}

const sendMessageToConversation = async (conversationUUID, messageText, tempMessageID) => {
  const messageResp = await api.sendChatMessage(conversationUUID, {
    message: messageText
  })

  if (messageResp.data.data) {
    chatStore.replaceMessage(conversationUUID, tempMessageID, messageResp.data.data)
  }
}

const sendMessage = async () => {
  const text = newMessage.value
  const messageText = text.trim()
  if (!messageText || isSending.value) return

  stopTyping()
  emit('error', '')
  const conversationUUID = chatStore.currentConversation.uuid
  const invitationID = proactive.pending?.id
  const drafts = chatStore.drafts
  // Each edit replaces the draft, so a failed send can only restore its own text.
  const draft = drafts[draftKey.value]
  draft.text = ''
  isSending.value = true

  const tempMessageID = chatStore.addPendingMessage(
    conversationUUID,
    messageText,
    userStore.isVisitor ? 'visitor' : 'contact',
    userStore.userID
  )
  try {
    if (!conversationUUID) {
      await initChatConversation(messageText, tempMessageID)
    } else {
      await sendMessageToConversation(conversationUUID, messageText, tempMessageID)
    }
  } catch (error) {
    chatStore.removeMessage(conversationUUID, tempMessageID)
    draft.text = text
    // An abandoned invitation cannot be reopened. Keep its reply in an empty new chat.
    const abandoned = invitationID && !proactive.pending && drafts[invitationID] === draft
    if (abandoned && !drafts.new?.text && !chatStore.pendingFirstMessage) {
      drafts.new = draft
      delete drafts[invitationID]
    }
    if (error.name !== 'AbortError') emit('error', handleHTTPError(error).message)
  } finally {
    isSending.value = false
    focusTextarea()
  }
}

const sendQuickReply = (reply) => {
  newMessage.value = reply
  sendMessage()
}

defineExpose({ sendQuickReply })

// Handle typing events
const handleTyping = () => {
  startTyping()
}

// Handle Enter vs Shift+Enter for new lines
const handleKeydown = (event) => {
  if (event.key === 'Enter' && !event.shiftKey) {
    event.preventDefault()
    sendMessage()
  }
}

// File upload handler
const handleFileUpload = async (files) => {
  if (!chatStore.currentConversation.uuid || files.length === 0) return

  isUploading.value = true
  emit('error', '')

  // Create pending file message immediately
  const fileNames = Array.from(files)
    .map((f) => f.name)
    .join(', ')

  const trimmedFileNames =
    fileNames.length > 40 ? fileNames.slice(0, 40).trimEnd() + '...' : fileNames
  const pendingMessage = `${trimmedFileNames}`
  const tempMessageID = chatStore.addPendingMessage(
    chatStore.currentConversation.uuid,
    pendingMessage,
    userStore.isVisitor ? 'visitor' : 'contact',
    userStore.userID,
    Array.from(files)
  )

  try {
    const resp = await api.uploadMedia(chatStore.currentConversation.uuid, files)

    if (tempMessageID && resp.data.data) {
      chatStore.replaceMessage(chatStore.currentConversation.uuid, tempMessageID, resp.data.data)
    }
    if (resp.data.data) {
      chatStore.updateConversationListLastMessage(
        chatStore.currentConversation.uuid,
        resp.data.data
      )
    }
  } catch (error) {
    // Remove failed upload message
    if (tempMessageID) {
      chatStore.removeMessage(chatStore.currentConversation.uuid, tempMessageID)
    }
    emit('error', handleHTTPError(error).message)
  } finally {
    isUploading.value = false
  }
}

// Handle emoji selection.
const handleEmojiSelect = (emoji) => {
  const textarea = getTextareaEl()
  if (textarea && textarea.selectionStart !== undefined) {
    // Insert emoji at cursor position
    const start = textarea.selectionStart
    const end = textarea.selectionEnd
    const before = newMessage.value.substring(0, start)
    const after = newMessage.value.substring(end)

    newMessage.value = before + emoji + after

    // Restore cursor position after emoji
    nextTick(() => {
      const newPos = start + emoji.length
      textarea.setSelectionRange(newPos, newPos)
      textarea.focus()
    })
  } else {
    // Fallback: append emoji
    newMessage.value += emoji
  }
}

// Auto-resize textarea on input.
watch(newMessage, () => {
  nextTick(() => {
    const textarea = getTextareaEl()
    if (!textarea) return
    textarea.style.height = '20px'
    textarea.style.height = Math.min(textarea.scrollHeight, 128) + 'px'
  })
})
</script>
