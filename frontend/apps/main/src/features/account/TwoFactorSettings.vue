<template>
  <div class="flex flex-col space-y-4 max-w-2xl">
    <div class="space-y-1">
      <span class="sub-title">{{ t('account.twoFactor.title') }}</span>
      <p class="text-muted-foreground text-xs">{{ t('account.twoFactor.description') }}</p>
    </div>

    <Spinner v-if="isLoading" />

    <!-- Recovery codes, shown once after enabling or regenerating -->
    <div v-else-if="recoveryCodes.length" class="space-y-3 border border-border rounded-md p-4">
      <p class="text-sm font-medium">{{ t('account.twoFactor.recoveryCodesTitle') }}</p>
      <p class="text-xs text-muted-foreground">{{ t('account.twoFactor.recoveryCodesHelp') }}</p>
      <div class="grid grid-cols-2 gap-2 font-mono text-sm bg-muted rounded-md p-3">
        <span v-for="code in recoveryCodes" :key="code">{{ code }}</span>
      </div>
      <div class="flex flex-wrap gap-2">
        <Button variant="outline" size="sm" @click="copyCodes">{{ t('globals.terms.copy') }}</Button>
        <Button variant="outline" size="sm" @click="downloadCodes">
          {{ t('globals.terms.download') }}
        </Button>
        <Button size="sm" @click="recoveryCodes = []">{{ t('account.twoFactor.savedCodes') }}</Button>
      </div>
    </div>

    <!-- Setting up: scan the QR and confirm a code -->
    <div v-else-if="setup" class="space-y-3 border border-border rounded-md p-4">
      <p class="text-sm">{{ t('account.twoFactor.scan') }}</p>
      <img v-if="qrDataURL" :src="qrDataURL" :alt="t('account.twoFactor.qrAlt')" class="w-44 h-44" />
      <p class="text-xs text-muted-foreground">
        {{ t('account.twoFactor.manualKey') }}
        <code class="font-mono break-all">{{ setup.secret }}</code>
      </p>
      <form class="flex flex-wrap gap-2 items-end" @submit.prevent="enable">
        <div class="space-y-1">
          <Label for="two-factor-enable-code">{{ t('account.twoFactor.enterCode') }}</Label>
          <Input
            id="two-factor-enable-code"
            v-model.trim="code"
            inputmode="numeric"
            autocomplete="one-time-code"
            class="w-40"
          />
        </div>
        <Button type="submit" :isLoading="isSaving" :disabled="!code">
          {{ t('account.twoFactor.enable') }}
        </Button>
        <Button type="button" variant="ghost" @click="cancelSetup">
          {{ t('globals.messages.cancel') }}
        </Button>
      </form>
    </div>

    <!-- Enabled -->
    <div v-else-if="status.enabled" class="space-y-3 border border-border rounded-md p-4">
      <p class="text-sm">
        {{ t('account.twoFactor.enabled') }}
        <span class="text-muted-foreground text-xs">
          {{ t('account.twoFactor.codesLeft', { count: status.recovery_codes_left }) }}
        </span>
      </p>
      <form class="space-y-3" @submit.prevent>
        <div class="flex flex-wrap gap-2 items-end">
          <div class="space-y-1">
            <Label for="two-factor-manage-code">{{ t('account.twoFactor.codeOrRecovery') }}</Label>
            <Input id="two-factor-manage-code" v-model.trim="code" autocomplete="one-time-code" class="w-48" />
          </div>
          <div class="space-y-1">
            <Label for="two-factor-password">{{ t('globals.terms.password') }}</Label>
            <Input
              id="two-factor-password"
              v-model="password"
              type="password"
              autocomplete="current-password"
              class="w-48"
            />
          </div>
        </div>
        <div class="flex flex-wrap gap-2">
          <Button variant="outline" :isLoading="isSaving" :disabled="!code" @click="regenerate">
            {{ t('account.twoFactor.newCodes') }}
          </Button>
          <Button variant="destructive" :isLoading="isSaving" :disabled="!code || !password" @click="disable">
            {{ t('account.twoFactor.disable') }}
          </Button>
        </div>
      </form>
    </div>

    <!-- Off -->
    <div v-else>
      <Button :isLoading="isSaving" @click="beginSetup">{{ t('account.twoFactor.setUp') }}</Button>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import QRCode from 'qrcode'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import { Label } from '@shared-ui/components/ui/label'
import { Spinner } from '@shared-ui/components/ui/spinner'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '../../composables/useEmitter'
import { EMITTER_EVENTS } from '../../constants/emitterEvents.js'
import api from '../../api'

const { t } = useI18n()
const emitter = useEmitter()

const isLoading = ref(true)
const isSaving = ref(false)
const status = ref({ enabled: false, recovery_codes_left: 0 })
const setup = ref(null)
const qrDataURL = ref('')
const code = ref('')
const password = ref('')
const recoveryCodes = ref([])

const toastError = (error) => {
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
    variant: 'destructive',
    description: handleHTTPError(error).message
  })
}

const loadStatus = async () => {
  try {
    const resp = await api.getTwoFactorStatus()
    status.value = resp.data.data
  } catch (error) {
    toastError(error)
  } finally {
    isLoading.value = false
  }
}

const run = async (fn) => {
  isSaving.value = true
  try {
    await fn()
  } catch (error) {
    toastError(error)
  } finally {
    isSaving.value = false
  }
}

const beginSetup = () =>
  run(async () => {
    const resp = await api.beginTwoFactorSetup()
    setup.value = resp.data.data
    qrDataURL.value = await QRCode.toDataURL(setup.value.uri, { margin: 1, width: 176 })
    code.value = ''
  })

const cancelSetup = () => {
  setup.value = null
  qrDataURL.value = ''
  code.value = ''
}

const enable = () =>
  run(async () => {
    const resp = await api.enableTwoFactor({ code: code.value })
    recoveryCodes.value = resp.data.data.recovery_codes
    cancelSetup()
    await loadStatus()
  })

const regenerate = () =>
  run(async () => {
    const resp = await api.regenerateRecoveryCodes({ code: code.value })
    recoveryCodes.value = resp.data.data.recovery_codes
    code.value = ''
    password.value = ''
    await loadStatus()
  })

const disable = () =>
  run(async () => {
    await api.disableTwoFactor({ code: code.value, password: password.value })
    code.value = ''
    password.value = ''
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description: t('account.twoFactor.disabled') })
    await loadStatus()
  })

const codesText = () => recoveryCodes.value.join('\n') + '\n'

const copyCodes = async () => {
  await navigator.clipboard.writeText(codesText())
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description: t('globals.messages.copied') })
}

const downloadCodes = () => {
  const url = URL.createObjectURL(new Blob([codesText()], { type: 'text/plain' }))
  const a = document.createElement('a')
  a.href = url
  a.download = 'recovery-codes.txt'
  a.click()
  URL.revokeObjectURL(url)
}

onMounted(loadStatus)
</script>
