<template>
  <AuthLayout>
    <Card
      class="bg-card box"
      :class="{ 'animate-shake': shakeCard }"
      id="login-container"
      ref="cardRef"
    >
      <CardContent class="p-6 space-y-5">
        <div class="space-y-1 text-center">
          <CardTitle class="ui-display-heading">
            {{ appSettingsStore.public_config?.['app.site_name'] || 'libredesk' }}
          </CardTitle>
          <p class="text-sm text-muted-foreground">{{ t('auth.signIn') }}</p>
        </div>

        <TwoFactorLoginForm
          v-if="twoFactorRequired"
          @success="finishLogin"
          @cancel="cancelTwoFactor"
        />
        <TwoFactorSetupLoginForm
          v-else-if="twoFactorSetupRequired"
          @success="finishLogin"
          @cancel="cancelTwoFactor"
        />
        <template v-else>
          <div v-if="enabledOIDCProviders.length" class="space-y-3">
            <Button
              v-for="oidcProvider in enabledOIDCProviders"
              :key="oidcProvider.id"
              variant="outline"
              type="button"
              @click="redirectToOIDC(oidcProvider)"
              class="w-full"
            >
              <img
                :src="oidcProvider.logo_url"
                :alt="oidcProvider.name"
                width="20"
                v-if="oidcProvider.logo_url"
              />
              {{ oidcProvider.name }}
            </Button>

            <div v-if="localLoginEnabled" class="relative">
              <div class="absolute inset-0 flex items-center">
                <span class="w-full border-t border-border"></span>
              </div>
              <div class="relative flex justify-center text-xs uppercase">
                <span class="px-2 text-muted-foreground bg-card">{{ t('auth.orContinueWith') }}</span>
              </div>
            </div>
          </div>

          <form v-if="localLoginEnabled" @submit.prevent="loginAction" class="space-y-3">
            <div class="space-y-2">
              <Label for="email" class="text-muted-foreground">{{ t('globals.terms.email') }}</Label>
              <Input
                id="email"
                type="text"
                autofocus
                autocomplete="username"
                autocapitalize="none"
                spellcheck="false"
                :aria-invalid="emailHasError || undefined"
                v-model.trim="loginForm.email"
                :class="{ 'border-destructive': emailHasError }"
              />
            </div>

            <div class="space-y-2">
              <Label for="password" class="text-muted-foreground">
                {{ t('globals.terms.password') }}
              </Label>
              <div class="relative">
                <Input
                  id="password"
                  :type="showPassword ? 'text' : 'password'"
                  autocomplete="current-password"
                  :aria-invalid="passwordHasError || undefined"
                  v-model="loginForm.password"
                  :class="{ 'border-destructive': passwordHasError }"
                  class="pr-10"
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  :aria-label="showPassword ? t('auth.hidePassword') : t('auth.showPassword')"
                  class="absolute right-0 top-0 text-muted-foreground"
                  @click="showPassword = !showPassword"
                >
                  <Eye v-if="!showPassword" class="w-5 h-5" aria-hidden="true" />
                  <EyeOff v-else class="w-5 h-5" aria-hidden="true" />
                </Button>
              </div>
            </div>

            <div class="flex items-center justify-between">
              <router-link
                to="/reset-password"
                class="text-sm text-muted-foreground hover:text-foreground transition-colors"
              >
                {{ t('auth.forgotPassword') }}
              </router-link>
            </div>

            <Button class="w-full" :disabled="isLoading" type="submit">
              <span v-if="isLoading" class="flex items-center justify-center">
                <div
                  class="w-5 h-5 border-2 border-primary-foreground/30 border-t-primary-foreground rounded-full animate-spin mr-3"
                ></div>
                {{ t('auth.loggingIn') }}
              </span>
              <span v-else>{{ t('auth.signInButton') }}</span>
            </Button>
          </form>
        </template>

        <Error
          v-if="errorMessage"
          :errorMessage="errorMessage"
          :border="true"
          class="w-full bg-destructive/10 text-destructive border-destructive/20 p-3 rounded-md text-sm"
        />
      </CardContent>
    </Card>
  </AuthLayout>
</template>

<script setup>
import { ref, onMounted, computed, nextTick } from 'vue'
import { useRouter } from 'vue-router'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import api from '@main/api'
import TwoFactorLoginForm from '@main/components/auth/TwoFactorLoginForm.vue'
import TwoFactorSetupLoginForm from '@main/components/auth/TwoFactorSetupLoginForm.vue'
import { validateEmail } from '@shared-ui/utils/string'
import { applyTemporaryClass } from '@/utils/temporary-class'
import { Button } from '@shared-ui/components/ui/button'
import { Error } from '@shared-ui/components/ui/error'
import { Card, CardContent, CardTitle } from '@shared-ui/components/ui/card'
import { Input } from '@shared-ui/components/ui/input'
import { Label } from '@shared-ui/components/ui/label'
import { useEmitter } from '@main/composables/useEmitter'
import { useUserStore } from '@main/stores/user'
import { useI18n } from 'vue-i18n'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { useAppSettingsStore } from '@main/stores/appSettings'
import AuthLayout from '@/layouts/auth/AuthLayout.vue'
import { Eye, EyeOff } from 'lucide-vue-next'

const emitter = useEmitter()
const { t } = useI18n()
const twoFactorRequired = ref(false)
const twoFactorSetupRequired = ref(false)
const errorMessage = ref('')
const isLoading = ref(false)
const router = useRouter()
const userStore = useUserStore()
const shakeCard = ref(false)
const submitted = ref(false)
const showPassword = ref(false)
const loginForm = ref({
  email: '',
  password: ''
})
const oidcProviders = ref([])
const appSettingsStore = useAppSettingsStore()

// Demo build has the credentials prefilled.
const isDemoBuild = import.meta.env.VITE_DEMO_BUILD === 'true'

const demoCredentials = {
  email: 'demo@libredesk.io',
  password: 'demo@libredesk.io'
}

const oidcErrorKeys = {
  oidc_invalid_client: 'auth.oidcInvalidClient',
  oidc_access_denied: 'auth.oidcAccessDenied',
  oidc_session_expired: 'auth.oidcSessionExpired',
  oidc_no_account: 'auth.oidcNoAccount',
  oidc_account_disabled: 'user.accountDisabled',
  oidc_email_not_verified: 'auth.oidcEmailNotVerified',
  oidc_login_failed: 'auth.oidcLoginFailed'
}

onMounted(async () => {
  // Prefill the login form with demo credentials if it's a demo build
  if (isDemoBuild) {
    loginForm.value.email = demoCredentials.email
    loginForm.value.password = demoCredentials.password
  }
  fetchOIDCProviders()
  showOIDCError()
})

const showOIDCError = () => {
  const { error, ...query } = router.currentRoute.value.query
  if (!error) return
  errorMessage.value = t(
    Object.hasOwn(oidcErrorKeys, error) ? oidcErrorKeys[error] : 'auth.oidcLoginFailed'
  )
  applyTemporaryClass('login-container', 'animate-shake')
  router.replace({ query })
}

const fetchOIDCProviders = async () => {
  try {
    const config = appSettingsStore.public_config
    if (config && config['app.sso_providers']) {
      oidcProviders.value = config['app.sso_providers'] || []
    }
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  }
}

const redirectToOIDC = (provider) => {
  // Pass the 'next' parameter to OIDC login if it exists
  const nextParam = router.currentRoute.value.query.next
  const url = nextParam
    ? `/api/v1/oidc/${provider.id}/login?next=${encodeURIComponent(nextParam)}`
    : `/api/v1/oidc/${provider.id}/login`
  window.location.href = url
}

const validateForm = () => {
  if (!validateEmail(loginForm.value.email) && loginForm.value.email !== 'System') {
    errorMessage.value = t('validation.invalidEmail')
    applyTemporaryClass('login-container', 'animate-shake')
    return false
  }
  if (!loginForm.value.password) {
    errorMessage.value = t('validation.passwordCannotBeEmpty')
    applyTemporaryClass('login-container', 'animate-shake')
    return false
  }
  return true
}

const loginAction = () => {
  submitted.value = true
  if (!validateForm()) return

  errorMessage.value = ''
  isLoading.value = true

  api
    .login({
      email: loginForm.value.email,
      password: loginForm.value.password
    })
    .then((resp) => {
      const data = resp.data.data
      if (data.two_factor_required || data.two_factor_setup_required) {
        loginForm.value.password = ''
        errorMessage.value = ''
        twoFactorRequired.value = !!data.two_factor_required
        twoFactorSetupRequired.value = !!data.two_factor_setup_required
        isLoading.value = false
        return
      }
      // The spinner stays on while the app navigates to the inbox.
      finishLogin(data)
    })
    .catch((error) => {
      errorMessage.value = handleHTTPError(error).message
      applyTemporaryClass('login-container', 'animate-shake')
      isLoading.value = false
    })
}

const finishLogin = (user) => {
  userStore.setCurrentUser(user)
  appSettingsStore.fetchSettings('general')
  const next = router.currentRoute.value.query.next
  router.push(
    typeof next === 'string' && next.startsWith('/') && !next.startsWith('//')
      ? next
      : { name: 'inboxes' }
  )
}

const cancelTwoFactor = async () => {
  twoFactorRequired.value = false
  twoFactorSetupRequired.value = false
  submitted.value = false
  errorMessage.value = ''
  await nextTick()
  document.getElementById('email')?.focus()
}

const enabledOIDCProviders = computed(() => {
  return oidcProviders.value.filter((provider) => !provider.disabled)
})

const localLoginEnabled = computed(
  () => appSettingsStore.public_config?.['auth.local_login_enabled'] !== false
)

const emailHasError = computed(() => {
  if (!submitted.value) return false
  const email = loginForm.value.email
  return email !== 'System' && !validateEmail(email)
})

const passwordHasError = computed(() => submitted.value && !loginForm.value.password)
</script>
