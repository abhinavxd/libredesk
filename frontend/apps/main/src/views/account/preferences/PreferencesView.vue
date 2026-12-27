<template>
  <div class="max-w-2xl space-y-5">
    <span class="sub-title">{{ t('globals.terms.preference', 2) }}</span>

    <div class="flex items-center justify-between gap-4 rounded-md border border-border px-4 py-3">
      <div class="space-y-1">
        <Label for="undo-send" class="font-normal">{{ t('account.emailSendDelay') }}</Label>
        <p class="text-xs text-muted-foreground">{{ t('account.emailSendDelayDescription') }}</p>
      </div>
      <Select
        :modelValue="String(userStore.undoSendSeconds)"
        :disabled="isSaving || !userStore.userID"
        @update:modelValue="saveUndoSend"
      >
        <SelectTrigger id="undo-send" class="w-24 shrink-0">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem v-for="seconds in UNDO_SEND_OPTIONS" :key="seconds" :value="String(seconds)">
            {{ seconds === 0 ? t('globals.terms.off') : `${seconds}s` }}
          </SelectItem>
        </SelectContent>
      </Select>
    </div>
  </div>
</template>

<script setup>
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Label } from '@shared-ui/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue
} from '@shared-ui/components/ui/select'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@/composables/useEmitter'
import { EMITTER_EVENTS } from '@/constants/emitterEvents.js'
import { useUserStore } from '@/stores/user'

// Mirrors undoSendSecondsOptions in internal/user/user.go.
const UNDO_SEND_OPTIONS = [0, 5, 10, 15, 20]

const { t } = useI18n()
const emitter = useEmitter()
const userStore = useUserStore()
const isSaving = ref(false)

const saveUndoSend = async (seconds) => {
  isSaving.value = true
  try {
    await userStore.updatePreferences({ undo_send_seconds: Number(seconds) })
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('globals.messages.savedSuccessfully')
    })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isSaving.value = false
  }
}
</script>
