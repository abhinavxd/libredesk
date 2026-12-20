<template>
  <div class="space-y-2">
    <Label class="text-muted-foreground">{{ $t('globals.terms.twoFactorAuthentication') }}</Label>
    <div class="flex h-9 items-center justify-between rounded-md border border-input px-3">
      <span v-if="enabled === null" role="status" class="text-sm text-muted-foreground">
        {{ $t(loading ? 'globals.terms.loading' : 'globals.messages.statusUnavailable') }}
      </span>
      <span v-else class="flex items-center gap-2 text-sm">
        <ShieldCheck v-if="enabled" class="size-4 text-success" aria-hidden="true" />
        <ShieldOff v-else class="size-4 text-muted-foreground" aria-hidden="true" />
        {{ $t(enabled ? 'globals.terms.enabled' : 'globals.terms.disabled') }}
      </span>
      <Button
        v-if="enabled === null && !loading"
        type="button"
        variant="ghost"
        size="xs"
        @click="loadStatus"
      >
        {{ $t('globals.terms.tryAgain') }}
      </Button>
      <Button
        v-else-if="enabled"
        type="button"
        variant="ghost"
        size="xs"
        class="-mr-2 text-destructive hover:text-destructive"
        :disabled="loading"
        @click="confirmOpen = true"
      >
        {{ $t('globals.messages.reset') }}
      </Button>
    </div>
    <p v-if="enabled" class="ui-description">{{ $t('admin.agent.twoFactor.description') }}</p>
  </div>

  <AlertDialog :open="confirmOpen" @update:open="confirmOpen = $event">
    <AlertDialogContent>
      <AlertDialogHeader>
        <AlertDialogTitle>{{ $t('globals.messages.areYouAbsolutelySure') }}</AlertDialogTitle>
        <AlertDialogDescription>{{
          $t('admin.agent.twoFactor.resetConfirmation')
        }}</AlertDialogDescription>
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
import { ShieldCheck, ShieldOff } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Label } from '@shared-ui/components/ui/label'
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
const enabled = ref(null)
const loading = ref(true)
const confirmOpen = ref(false)

const loadStatus = async () => {
  loading.value = true
  try {
    enabled.value = (await api.getAgentTwoFactor(props.agentId)).data.data.enabled
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    loading.value = false
  }
}

onMounted(loadStatus)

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
