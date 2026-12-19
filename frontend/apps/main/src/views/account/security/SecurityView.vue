<template>
  <div class="max-w-2xl space-y-5">
    <div class="space-y-1">
      <h2 class="sub-title">{{ t('globals.terms.twoFactorAuthentication') }}</h2>
      <p class="ui-description">{{ t('twoFactor.description') }}</p>
    </div>

    <Spinner v-if="loading" />
    <Transition
      v-else-if="loaded"
      mode="out-in"
      enter-active-class="transition-[opacity,transform] ease-[cubic-bezier(0.23,1,0.32,1)] duration-200"
      enter-from-class="opacity-0 motion-safe:translate-y-1"
      leave-active-class="transition-opacity ease-out duration-100"
      leave-to-class="opacity-0"
      @enter="focusStage"
    >
      <div
        v-if="stage === 'overview'"
        key="overview"
        class="border border-border rounded-md divide-y divide-border"
      >
        <div
          class="flex flex-col items-start gap-3 px-4 py-3 sm:flex-row sm:items-center sm:justify-between"
        >
          <div class="flex min-w-0 items-center gap-3">
            <div
              class="flex size-9 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground"
            >
              <Smartphone class="size-4" aria-hidden="true" />
            </div>
            <div class="min-w-0">
              <div class="flex flex-wrap items-center gap-2">
                <p class="text-sm text-foreground">{{ t('globals.terms.authenticatorApp') }}</p>
                <Badge
                  v-if="status.enabled"
                  variant="success"
                  role="status"
                  class="gap-1 text-foreground"
                >
                  <ShieldCheck class="size-3 text-success" aria-hidden="true" />
                  {{ t('globals.terms.enabled') }}
                </Badge>
                <Badge v-else variant="outline" role="status" class="text-muted-foreground">
                  {{ t('globals.terms.disabled') }}
                </Badge>
              </div>
            </div>
          </div>
          <Button
            v-if="!status.enabled"
            id="security-setup"
            type="button"
            size="sm"
            @click="start('setup', 'security-setup')"
          >
            {{ t('twoFactor.setUp') }}
          </Button>
          <Button
            v-else-if="!status.required"
            id="security-disable"
            type="button"
            variant="outline"
            size="sm"
            @click="start('disable', 'security-disable')"
          >
            {{ t('globals.messages.disable') }}
          </Button>
        </div>

        <div
          v-if="status.enabled"
          class="flex flex-col items-start gap-3 px-4 py-3 sm:flex-row sm:items-center sm:justify-between"
        >
          <div class="flex min-w-0 items-center gap-3">
            <div
              class="flex size-9 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground"
            >
              <KeyRound class="size-4" aria-hidden="true" />
            </div>
            <div class="min-w-0 space-y-0.5">
              <p class="text-sm text-foreground">{{ t('globals.terms.recoveryCode', 2) }}</p>
              <p class="text-xs text-muted-foreground tabular-nums">
                {{
                  t('globals.messages.countRemaining', { count: status.recovery_codes_remaining })
                }}
              </p>
            </div>
          </div>
          <Button
            id="security-regenerate"
            type="button"
            variant="outline"
            size="sm"
            @click="start('regenerate', 'security-regenerate')"
          >
            {{ t('twoFactor.regenerateCodes') }}
          </Button>
        </div>

        <p
          v-if="status.enabled && status.required"
          class="flex items-center gap-2 px-4 py-3 text-xs text-muted-foreground"
        >
          <Lock class="size-3.5 shrink-0" aria-hidden="true" />
          {{ t('twoFactor.requiredByAdmin') }}
        </p>
      </div>

      <form
        v-else-if="stage === 'password' || stage === 'scan'"
        :key="stage"
        class="border border-border rounded-md p-5 space-y-5"
        @submit.prevent="submit"
      >
        <div class="space-y-1">
          <h3 class="ui-subheading">{{ stageTitle }}</h3>
          <p v-if="stageHint" class="ui-description">{{ stageHint }}</p>
        </div>

        <div
          :class="stage === 'scan' && 'grid gap-6 sm:grid-cols-[auto_minmax(0,1fr)] sm:items-start'"
        >
          <div v-if="stage === 'scan'" class="w-fit rounded-md border border-border bg-white p-2">
            <img :src="setup.qr_code" :alt="t('twoFactor.qrAlt')" width="160" height="160" />
          </div>

          <div class="min-w-0 space-y-4">
            <p v-if="stage === 'scan'" id="setup-hint" class="ui-description">
              {{ t('twoFactor.scanHint') }}
            </p>

            <div v-else class="space-y-2">
              <Label for="security-password">{{ t('globals.terms.password') }}</Label>
              <Input
                id="security-password"
                v-model="password"
                type="password"
                autocomplete="current-password"
              />
            </div>

            <div v-if="needsCode" class="space-y-2">
              <Label for="security-code">{{
                t(
                  stage === 'scan' ? 'globals.terms.authenticationCode' : 'twoFactor.codeOrRecovery'
                )
              }}</Label>
              <Input
                id="security-code"
                v-model="code"
                type="text"
                :class="stage === 'scan' && 'font-mono tracking-[0.3em]'"
                :inputmode="stage === 'scan' ? 'numeric' : 'text'"
                autocomplete="one-time-code"
                :maxlength="stage === 'scan' ? 6 : 35"
                autocapitalize="none"
                :spellcheck="false"
                :aria-describedby="
                  stage === 'scan' ? 'setup-hint security-error' : 'security-error'
                "
              />
            </div>

            <p id="security-error" role="alert" class="text-sm text-destructive empty:hidden">
              {{ error }}
            </p>

            <div class="flex flex-wrap gap-2">
              <Button
                type="submit"
                :isLoading="busy"
                :disabled="busy"
                :variant="action === 'disable' ? 'destructive' : 'default'"
              >
                {{ submitLabel }}
              </Button>
              <Button type="button" variant="ghost" :disabled="busy" @click="reset">
                {{ t('globals.messages.cancel') }}
              </Button>
            </div>
          </div>
        </div>

        <details v-if="stage === 'scan'" class="group border-t border-border pt-4 text-sm">
          <summary
            class="flex w-fit cursor-pointer list-none items-center gap-1.5 text-muted-foreground can-hover:hover:text-foreground [&::-webkit-details-marker]:hidden"
          >
            <ChevronRight
              class="size-3.5 transition-transform duration-150 ease-out group-open:rotate-90 motion-reduce:transition-none"
              aria-hidden="true"
            />
            {{ t('twoFactor.manualSetup') }}
          </summary>
          <div class="mt-3 space-y-2 pl-5">
            <p class="ui-description">{{ t('twoFactor.manualHint') }}</p>
            <code
              class="block w-fit max-w-full break-all select-all rounded-md bg-muted px-3 py-2 font-mono text-sm tracking-wider"
              >{{ setup.secret }}</code
            >
          </div>
        </details>
      </form>

      <div
        v-else-if="stage === 'recovery'"
        key="recovery"
        class="border border-border rounded-md p-5"
      >
        <RecoveryCodes :codes="recoveryCodes" @done="reset" />
      </div>
    </Transition>
    <p v-if="!loading && !loaded" role="alert" class="text-sm text-destructive">{{ error }}</p>
  </div>
</template>

<script setup>
import { computed, nextTick, onMounted, ref } from 'vue'
import { ChevronRight, KeyRound, Lock, ShieldCheck, Smartphone } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import api from '@/api'
import { handleHTTPError } from '@shared-ui/utils/http'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import { Label } from '@shared-ui/components/ui/label'
import { Badge } from '@shared-ui/components/ui/badge'
import { Spinner } from '@shared-ui/components/ui/spinner'
import RecoveryCodes from '@main/components/auth/RecoveryCodes.vue'

const { t } = useI18n()
const loading = ref(true)
const loaded = ref(false)
const busy = ref(false)
const error = ref('')
const status = ref({
  enabled: false,
  recovery_codes_remaining: 0,
  verification_required: true,
  required: false
})
const stage = ref('overview')
const action = ref('setup')
const password = ref('')
const code = ref('')
const setup = ref({})
const recoveryCodes = ref([])
const triggerId = ref('')

const needsCode = computed(
  () => stage.value === 'scan' || (action.value !== 'setup' && status.value.verification_required)
)
const stageTitle = computed(() => {
  if (stage.value === 'scan') return t('twoFactor.setUp')
  if (action.value === 'disable') return t('twoFactor.disableTitle')
  if (action.value === 'regenerate') return t('twoFactor.regenerateCodes')
  return t('twoFactor.setUp')
})
const stageHint = computed(() => {
  if (stage.value !== 'password') return ''
  if (action.value === 'disable') return t('twoFactor.disableHint')
  if (action.value === 'regenerate') return t('twoFactor.regenerateHint')
  return ''
})
const submitLabel = computed(() => {
  if (stage.value === 'scan') return t('globals.messages.enable')
  if (action.value === 'disable') return t('globals.messages.disable')
  if (action.value === 'regenerate') return t('twoFactor.regenerateCodes')
  return t('globals.terms.continue')
})

onMounted(async () => {
  try {
    status.value = (await api.getTwoFactor()).data.data
    loaded.value = true
  } catch (err) {
    error.value = handleHTTPError(err).message
  } finally {
    loading.value = false
  }
})

const start = (nextAction, openedBy) => {
  triggerId.value = openedBy
  action.value = nextAction
  stage.value = 'password'
  error.value = ''
}

const reset = () => {
  stage.value = 'overview'
  error.value = ''
  password.value = ''
  code.value = ''
  setup.value = {}
  recoveryCodes.value = []
}

// Runs when the entering stage is inserted, because the out-in transition mounts it only after the old stage leaves.
const focusStage = () => {
  if (stage.value === 'overview') {
    const fallback = status.value.enabled ? 'security-regenerate' : 'security-setup'
    const target = document.getElementById(triggerId.value) || document.getElementById(fallback)
    target?.focus()
    return
  }
  if (stage.value === 'password') {
    document.getElementById('security-password')?.focus()
    return
  }
  if (stage.value === 'scan') {
    document.getElementById('security-code')?.focus()
  }
}

const submit = async () => {
  if (busy.value) return
  error.value = ''
  if (!password.value) {
    error.value = t('validation.passwordCannotBeEmpty')
    return
  }
  busy.value = true
  try {
    if (action.value !== 'setup') {
      status.value = (await api.getTwoFactor()).data.data
    }
    if (needsCode.value && !code.value.trim()) {
      error.value = t(stage.value === 'scan' ? 'twoFactor.enterSetupCode' : 'twoFactor.enterCode')
      await nextTick()
      document.getElementById('security-code')?.focus()
      return
    }
    const data = { password: password.value, code: code.value.trim() }
    if (action.value === 'setup' && stage.value === 'password') {
      setup.value = (await api.setupTwoFactor(data)).data.data
      stage.value = 'scan'
      return
    }
    if (action.value === 'disable') {
      await api.disableTwoFactor(data)
      status.value = { ...status.value, enabled: false, recovery_codes_remaining: 0 }
      reset()
      return
    }
    const response =
      action.value === 'setup'
        ? await api.enableTwoFactor(data)
        : await api.regenerateTwoFactorCodes(data)
    recoveryCodes.value = response.data.data.recovery_codes
    status.value = {
      ...status.value,
      enabled: true,
      recovery_codes_remaining: recoveryCodes.value.length
    }
    password.value = ''
    code.value = ''
    setup.value = {}
    stage.value = 'recovery'
  } catch (err) {
    error.value = handleHTTPError(err).message
    // Recent verification can expire while this form is open.
    if (action.value !== 'setup') {
      try {
        status.value = (await api.getTwoFactor()).data.data
      } catch {
        status.value.verification_required = true
      }
    }
  } finally {
    busy.value = false
  }
}
</script>
