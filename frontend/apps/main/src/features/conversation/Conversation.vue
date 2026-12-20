<template>
  <div class="flex h-full min-h-0 flex-col">
    <!-- Header -->
    <div class="flex h-14 shrink-0 items-center justify-between gap-2 border-b border-border px-3">
      <div class="flex items-center gap-1 min-w-0">
        <Button
          v-if="isMobile"
          variant="ghost"
          class="w-11 h-11 lg:w-8 lg:h-8 p-0 shrink-0 -ml-2 lg:-ml-1"
          :aria-label="t('globals.messages.back')"
          @click="goBackToList"
        >
          <ChevronLeft class="w-4 h-4" />
        </Button>
        <span class="truncate text-sm font-semibold" :title="conversationStore.currentContactName">
          {{ conversationStore.currentContactName }}
        </span>
      </div>
      <div class="flex items-center gap-2 shrink-0">
        <Button
          type="button"
          variant="ghost"
          :class="MOBILE_ICON_BUTTON_CLASS"
          :aria-label="t('copilot.details')"
          :aria-expanded="detailsOpen"
          @click="emitter.emit(EMITTER_EVENTS.CONVERSATION_SIDEBAR_TOGGLE)"
        >
          <PanelRightClose v-if="detailsOpen" class="w-4 h-4" aria-hidden="true" />
          <PanelRight v-else class="w-4 h-4" aria-hidden="true" />
        </Button>
        <Tooltip v-if="isSnoozed && snoozedUntilLabel">
          <TooltipTrigger as-child>
            <span class="flex items-center gap-1 text-xs text-muted-foreground whitespace-nowrap">
              <Clock :size="12" />
              {{ snoozedUntilLabel }}
            </span>
          </TooltipTrigger>
          <TooltipContent>
            {{ t('conversation.snoozedUntil', { time: snoozedUntilLabel }) }}
          </TooltipContent>
        </Tooltip>
        <DropdownMenu>
          <DropdownMenuTrigger>
            <div
              v-if="conversationStore.current?.status"
              class="flex h-11 lg:h-8 items-center cursor-pointer"
            >
              <span
                class="rounded-md bg-primary px-2.5 py-1 text-xs lg:text-sm font-medium text-primary-foreground"
              >
                {{ conversationStore.current?.status }}
              </span>
            </div>
          </DropdownMenuTrigger>
          <DropdownMenuContent>
            <DropdownMenuItem
              v-for="status in conversationStore.statusOptions"
              :key="status.value"
              @click="handleUpdateStatus(status.label)"
            >
              {{ status.label }}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
        <DropdownMenu>
          <DropdownMenuTrigger as-child>
            <Button
              variant="ghost"
              :class="MOBILE_ICON_BUTTON_CLASS"
              :aria-label="t('globals.messages.moreActions')"
            >
              <MoreHorizontal class="w-4 h-4" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuSub>
              <DropdownMenuSubTrigger>
                {{ t('conversation.downloadTranscript') }}
              </DropdownMenuSubTrigger>
              <DropdownMenuSubContent>
                <DropdownMenuItem @click="downloadTranscript('txt')">
                  {{ t('globals.terms.plainText') }}
                </DropdownMenuItem>
                <DropdownMenuItem @click="downloadTranscript('pdf')">
                  {{ t('globals.terms.pdf') }}
                </DropdownMenuItem>
              </DropdownMenuSubContent>
            </DropdownMenuSub>
            <DropdownMenuItem
              v-if="userStore.can(perms.MESSAGES_WRITE_PRIVATE)"
              :disabled="isSummarizing"
              @click="summarize"
            >
              {{ t('conversation.summarize') }}
            </DropdownMenuItem>
            <DropdownMenuItem
              v-if="canSilenceSender && !isSenderSilenced"
              :disabled="isSilencing"
              @click="silenceDialogOpen = true"
            >
              {{ t('conversation.silenceSender') }}
            </DropdownMenuItem>
            <DropdownMenuItem
              v-else-if="canSilenceSender && isSenderSilenced"
              :disabled="isSilencing"
              @click="confirmUnsilence"
            >
              {{ t('conversation.unsilenceSender') }}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </div>

    <AlertDialog :open="silenceDialogOpen" @update:open="silenceDialogOpen = $event">
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>
            {{ t('conversation.silenceConfirmationTitle', { email: senderEmail }) }}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {{ t('conversation.silenceConfirmation', { email: senderEmail }) }}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{{ t('globals.messages.cancel') }}</AlertDialogCancel>
          <AlertDialogAction :disabled="isSilencing" @click="confirmSilence">
            {{ t('conversation.silenceConfirmAction') }}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>

    <!-- Silence approval / status banner (shown when arriving from an external ?action=silence link) -->
    <div
      v-if="showSilencePendingBanner"
      data-testid="silence-approval-banner"
      class="shrink-0 border-b border-amber-500/30 bg-amber-500/10 px-4 py-3"
    >
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div class="flex items-start gap-2.5 min-w-[240px] flex-1">
          <BellOff class="w-4 h-4 mt-0.5 shrink-0 text-amber-600 dark:text-amber-400" aria-hidden="true" />
          <div class="min-w-0">
            <div class="text-sm font-semibold text-foreground break-words">
              {{ t('conversation.silenceConfirmationTitle', { email: senderEmail }) }}
            </div>
            <p class="mt-0.5 text-xs text-muted-foreground">
              {{ t('conversation.silenceBannerDescription', { email: senderEmail }) }}
            </p>
          </div>
        </div>
        <div class="flex flex-wrap items-center gap-2 shrink-0">
          <Button size="sm" :disabled="isSilencing" @click="confirmSilenceFromBanner">
            {{ t('conversation.silenceBannerApprove') }}
          </Button>
          <Button size="sm" variant="outline" :disabled="isSilencing" @click="dismissSilenceBanner">
            {{ t('globals.messages.cancel') }}
          </Button>
        </div>
      </div>
    </div>

    <div
      v-else-if="showSilenceConfirmedBanner"
      data-testid="silence-confirmed-banner"
      class="shrink-0 border-b border-border bg-muted/60 px-4 py-3"
    >
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div class="flex items-start gap-2.5 min-w-[260px] flex-1">
          <BellOff class="w-4 h-4 mt-0.5 shrink-0 text-muted-foreground" aria-hidden="true" />
          <div class="min-w-0">
            <div class="text-sm font-semibold text-foreground break-words">
              {{ t('conversation.silenceBannerDoneTitle', { email: senderEmail }) }}
            </div>
            <p class="mt-0.5 text-xs text-muted-foreground">
              {{ t('conversation.silenceBannerDoneDescription') }}
            </p>
          </div>
        </div>
        <div class="flex flex-wrap items-center gap-2 shrink-0">
          <Button size="sm" variant="outline" @click="goToSilencedEmails">
            {{ t('conversation.silenceBannerViewList') }}
          </Button>
          <Button size="sm" variant="outline" :disabled="isSilencing" @click="confirmUnsilenceFromBanner">
            {{ t('conversation.unsilenceShort') }}
          </Button>
          <Button size="sm" variant="ghost" @click="dismissSilenceBanner">
            {{ t('conversation.silenceBannerDismiss') }}
          </Button>
        </div>
      </div>
    </div>

    <!-- Messages & reply box -->
    <div class="flex min-h-0 flex-1 flex-col overflow-hidden">
      <MessageList class="min-h-0 flex-1 overflow-y-auto" />
      <WhatsAppComposer v-if="isWhatsAppChannel && canCompose" />
      <ReplyBox v-else-if="canCompose" />
    </div>
  </div>
</template>

<script setup>
const MOBILE_ICON_BUTTON_CLASS = 'w-11 h-11 lg:w-8 lg:h-8 p-0'

import { computed, ref, watch, onMounted, onUnmounted } from 'vue'
import { useConversationStore } from '@main/stores/conversation'
import { useUserStore } from '@main/stores/user'
import { BellOff, Clock, MoreHorizontal, ChevronLeft, PanelRight, PanelRightClose } from 'lucide-vue-next'
import { useRoute, useRouter } from 'vue-router'
import { useIsMobile } from '@shared-ui/composables'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger
} from '@shared-ui/components/ui/dropdown-menu'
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
import { Tooltip, TooltipContent, TooltipTrigger } from '@shared-ui/components/ui/tooltip'
import { formatMessageTimestamp } from '@shared-ui/utils/datetime.js'
import { Button } from '@shared-ui/components/ui/button'
import MessageList from '@/features/conversation/message/MessageList.vue'
import ReplyBox from './ReplyBox.vue'
import WhatsAppComposer from './WhatsAppComposer.vue'
import { WHATSAPP_CHANNEL } from '@main/features/conversation/whatsappTemplate'
import { EMITTER_EVENTS, CONVERSATION_ACTIONS } from '@main/constants/emitterEvents.js'
import { useCommandPalette } from '@main/features/command/useCommandPalette'
import { SNOOZE_COMMAND } from '@main/features/command/providers/useConversationCommands'
import { CONVERSATION_DEFAULT_STATUSES } from '@main/constants/conversation'
import { useEmitter } from '@main/composables/useEmitter'
import { useI18n } from 'vue-i18n'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { downloadBlobResponse, parseBlobError } from '@shared-ui/utils/file'
import { printTranscript } from '@main/features/conversation/print-transcript'
import api from '@main/api'
import { permissions as perms } from '@main/constants/permissions.js'
defineProps({ detailsOpen: { type: Boolean, default: false } })
const conversationStore = useConversationStore()
const userStore = useUserStore()
const emitter = useEmitter()
const palette = useCommandPalette()
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const isMobile = useIsMobile()
const canCompose = computed(
  () => userStore.can(perms.MESSAGES_WRITE) || userStore.can(perms.MESSAGES_WRITE_PRIVATE)
)

// Each detail route is `<list route name>-conversation`.
const goBackToList = () => {
  const listName = String(route.name).replace(/-conversation$/, '')
  const { uuid, ...params } = route.params
  const target = router.resolve({ name: listName, params })
  if (window.history.state?.back?.split('?')[0] === target.path) router.back()
  else router.push(target)
}

const isSnoozed = computed(
  () => conversationStore.current?.status === CONVERSATION_DEFAULT_STATUSES.SNOOZED
)
const snoozedUntilLabel = computed(() =>
  conversationStore.current?.snoozed_until
    ? formatMessageTimestamp(conversationStore.current.snoozed_until)
    : ''
)

const downloadTranscript = async (format = 'txt') => {
  const conversation = conversationStore.current
  if (!conversation) return
  try {
    const response = await api.getConversationTranscript(conversation.uuid)
    const filename = `transcript-${conversation.reference_number}`
    if (format === 'pdf') {
      await printTranscript(await response.data.text(), filename)
    } else {
      downloadBlobResponse(response, `${filename}.txt`)
    }
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(await parseBlobError(error)).message
    })
  }
}

const isWhatsAppChannel = computed(
  () => conversationStore.current?.inbox_channel === WHATSAPP_CHANNEL
)

const isSummarizing = ref(false)

const summarize = async () => {
  const conversation = conversationStore.current
  if (!conversation || isSummarizing.value) return
  try {
    isSummarizing.value = true
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'info',
      description: t('conversation.summarizing')
    })
    await api.aiSummarizeConversation({ conversation_uuid: conversation.uuid })
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('conversation.summarizeAdded')
    })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isSummarizing.value = false
  }
}

const silenceDialogOpen = ref(false)
const isSilencing = ref(false)
const silenceBannerState = ref('')
const senderEmail = computed(() => conversationStore.current?.contact?.email || '')
const isSenderSilenced = computed(() => Boolean(conversationStore.current?.contact?.is_silenced))
const canSilenceSender = computed(
  () => Boolean(senderEmail.value) && userStore.can(perms.CONVERSATIONS_UPDATE_STATUS)
)

const clearSilenceQueryParam = () => {
  if (route.query.action !== 'silence') return
  const nextQuery = { ...route.query }
  delete nextQuery.action
  router.replace({ query: nextQuery })
}

watch(
  [() => route.query.action, () => conversationStore.current?.uuid, () => isSenderSilenced.value],
  ([action, uuid, silenced], [, prevUuid] = []) => {
    if (!uuid) {
      silenceBannerState.value = ''
      return
    }
    if (uuid !== prevUuid) {
      silenceBannerState.value = ''
    }
    if (action === 'silence') {
      silenceBannerState.value = silenced ? 'confirmed' : 'pending'
    } else if (silenceBannerState.value === 'pending') {
      silenceBannerState.value = ''
    }
  },
  { immediate: true }
)

const showSilencePendingBanner = computed(
  () => canSilenceSender.value && !isSenderSilenced.value && silenceBannerState.value === 'pending'
)
const showSilenceConfirmedBanner = computed(
  () => canSilenceSender.value && isSenderSilenced.value && silenceBannerState.value === 'confirmed'
)

const dismissSilenceBanner = () => {
  silenceBannerState.value = ''
  clearSilenceQueryParam()
}

const goToSilencedEmails = () => {
  router.push('/admin/conversations/silenced-emails')
}

const confirmSilence = async () => {
  const conversation = conversationStore.current
  if (!conversation?.uuid || isSilencing.value) return
  try {
    isSilencing.value = true
    const result = await conversationStore.silenceSender(conversation.uuid)
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('conversation.silencedSuccess', { email: result?.email || senderEmail.value })
    })
    silenceDialogOpen.value = false
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isSilencing.value = false
  }
}

const confirmSilenceFromBanner = async () => {
  const conversation = conversationStore.current
  if (!conversation?.uuid || isSilencing.value) return
  try {
    isSilencing.value = true
    const result = await conversationStore.silenceSender(conversation.uuid)
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('conversation.silencedSuccess', { email: result?.email || senderEmail.value })
    })
    silenceBannerState.value = 'confirmed'
    clearSilenceQueryParam()
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isSilencing.value = false
  }
}

const confirmUnsilence = async () => {
  const conversation = conversationStore.current
  if (!conversation?.uuid || isSilencing.value) return
  try {
    isSilencing.value = true
    const result = await conversationStore.unsilenceSender(conversation.uuid)
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('conversation.unsilencedSuccess', { email: result?.email || senderEmail.value })
    })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isSilencing.value = false
  }
}

const confirmUnsilenceFromBanner = async () => {
  await confirmUnsilence()
  dismissSilenceBanner()
}

const handleUpdateStatus = (status) => {
  if (status === CONVERSATION_DEFAULT_STATUSES.SNOOZED) {
    palette.openPalette({ parent: SNOOZE_COMMAND })
    return
  }
  conversationStore.updateStatus(conversationStore.current.uuid, status)
}

const paletteActions = {
  [CONVERSATION_ACTIONS.DOWNLOAD_TRANSCRIPT]: downloadTranscript,
  [CONVERSATION_ACTIONS.DOWNLOAD_TRANSCRIPT_PDF]: () => downloadTranscript('pdf'),
  [CONVERSATION_ACTIONS.SUMMARIZE]: summarize
}
const onPaletteAction = (action) => paletteActions[action]?.()

onMounted(() => emitter.on(EMITTER_EVENTS.CONVERSATION_ACTION, onPaletteAction))
onUnmounted(() => emitter.off(EMITTER_EVENTS.CONVERSATION_ACTION, onPaletteAction))
</script>
