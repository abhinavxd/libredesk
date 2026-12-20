<template>
  <RecoveryCodes v-if="recoveryCodes.length" :codes="recoveryCodes" @done="emit('success', user)" />
  <form v-else @submit.prevent="confirm" class="space-y-4">
    <p class="text-sm text-muted-foreground">{{ t('twoFactor.setupRequiredHint') }}</p>
    <p v-if="loading" role="status" class="text-sm">{{ t('globals.terms.loading') }}</p>
    <template v-else-if="setup.qr_code">
      <TwoFactorQRCode :setup="setup" />
      <div class="space-y-2">
        <Label for="two-factor-setup-code">{{ t('globals.terms.authenticationCode') }}</Label>
        <Input
          id="two-factor-setup-code"
          v-model="code"
          type="text"
          inputmode="numeric"
          autocomplete="one-time-code"
          maxlength="6"
          autocapitalize="none"
          :spellcheck="false"
          aria-describedby="setup-hint two-factor-setup-error"
          :aria-invalid="!!error"
        />
      </div>
      <Button type="submit" class="w-full" :isLoading="busy" :disabled="busy">
        {{ t('globals.messages.enable') }}
      </Button>
    </template>
    <p id="two-factor-setup-error" role="alert" class="text-sm text-destructive">{{ error }}</p>
    <Button type="button" variant="link" class="px-0" :disabled="busy" @click="emit('cancel')">
      {{ t('auth.backToLogin') }}
    </Button>
  </form>
</template>

<script setup>
import { nextTick, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '@main/api'
import { handleHTTPError } from '@shared-ui/utils/http'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import { Label } from '@shared-ui/components/ui/label'
import TwoFactorQRCode from '@main/components/auth/TwoFactorQRCode.vue'
import RecoveryCodes from '@main/components/auth/RecoveryCodes.vue'

const emit = defineEmits(['success', 'cancel'])
const { t } = useI18n()
const loading = ref(true)
const busy = ref(false)
const error = ref('')
const setup = ref({})
const code = ref('')
const recoveryCodes = ref([])
const user = ref(null)

onMounted(async () => {
  try {
    setup.value = (await api.beginLoginTwoFactorSetup()).data.data
  } catch (err) {
    error.value = handleHTTPError(err).message
  } finally {
    loading.value = false
  }
  // The code field renders only after loading ends.
  await nextTick()
  document.getElementById('two-factor-setup-code')?.focus()
})

const confirm = async () => {
  if (busy.value) return
  error.value = ''
  if (!code.value.trim()) {
    error.value = t('twoFactor.enterSetupCode')
    document.getElementById('two-factor-setup-code')?.focus()
    return
  }
  busy.value = true
  try {
    const data = (await api.confirmLoginTwoFactorSetup({ code: code.value.trim() })).data.data
    code.value = ''
    user.value = data.user
    recoveryCodes.value = data.recovery_codes
  } catch (err) {
    error.value = handleHTTPError(err).message
  } finally {
    busy.value = false
  }
}
</script>
