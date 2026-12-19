<template>
  <div class="bg-muted/30 box p-4 space-y-4">
    <div>
      <p class="text-base font-semibold text-foreground">{{ $t('globals.terms.twoFactorAuthentication') }}</p>
      <p class="ui-description">{{ $t('admin.agent.twoFactor.description') }}</p>
    </div>
    <div class="flex items-center justify-between p-3 bg-background border rounded-md">
      <div class="flex items-center gap-3">
        <ShieldCheck v-if="enabled" class="w-4 h-4 text-muted-foreground" aria-hidden="true" />
        <ShieldOff v-else class="w-4 h-4 text-muted-foreground" aria-hidden="true" />
        <p class="text-sm font-medium">
          {{ $t(enabled ? 'globals.terms.enabled' : 'globals.terms.disabled') }}
        </p>
      </div>
      <Button
        v-if="enabled"
        type="button"
        variant="destructive"
        size="sm"
        :disabled="loading"
        @click="confirmOpen = true"
      >
        <RotateCcw class="w-4 h-4 mr-1" />
        {{ $t('globals.messages.reset') }}
      </Button>
    </div>
  </div>

  <AlertDialog :open="confirmOpen" @update:open="confirmOpen = $event">
    <AlertDialogContent>
      <AlertDialogHeader>
        <AlertDialogTitle>{{ $t('globals.messages.areYouAbsolutelySure') }}</AlertDialogTitle>
        <AlertDialogDescription>{{ $t('admin.agent.twoFactor.resetConfirmation') }}</AlertDialogDescription>
      </AlertDialogHeader>
      <AlertDialogFooter>
        <AlertDialogCancel>{{ $t('globals.messages.cancel') }}</AlertDialogCancel>
        <AlertDialogAction variant="destructive" @click="reset">{{
          $t('globals.messages.reset')
        }}</AlertDialogAction>
      </AlertDialogFooter>
    </AlertDialogContent>
  </AlertDialog>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RotateCcw, ShieldCheck, ShieldOff } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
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
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@main/composables/useEmitter.js'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import api from '@main/api'

const props = defineProps({
  agentId: { type: Number, required: true }
})
const { t } = useI18n()
const emitter = useEmitter()
const enabled = ref(false)
const loading = ref(false)
const confirmOpen = ref(false)

onMounted(async () => {
  try {
    enabled.value = (await api.getAgentTwoFactor(props.agentId)).data.data.enabled
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  }
})

const reset = async () => {
  loading.value = true
  try {
    await api.resetAgentTwoFactor(props.agentId)
    enabled.value = false
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description: t('admin.agent.twoFactor.resetDone') })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    loading.value = false
  }
}
</script>
