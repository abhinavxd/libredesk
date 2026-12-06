<template>
  <AdminToolbar class="mb-5">
    <template #left>
      <CustomBreadcrumb :links="breadcrumbLinks" />
    </template>
    <template #actions>
      <div
        v-if="inbox.channel === 'livechat' && inbox.uuid"
        class="flex items-center gap-1.5 text-xs text-muted-foreground/70"
      >
        <span>UUID:</span>
        <code class="font-mono">{{ inbox.uuid }}</code>
        <CopyButton :text="inbox.uuid" />
      </div>
    </template>
  </AdminToolbar>
  <LoadingOverlay :loading="formLoading" reserve-height>
    <div v-if="!formLoading">
      <EmailInboxForm
        :initialValues="inbox"
        :submitForm="submitForm"
        :isLoading="isLoading"
        :verifyAlias="verifyAlias"
        :aliasVerificationState="aliasVerificationState"
        v-if="inbox.channel === 'email'"
      />
      <LivechatInboxForm
        :initialValues="inbox"
        :submitForm="submitForm"
        :isLoading="isLoading"
        :available-languages="availableLanguages"
        v-else-if="inbox.channel === 'livechat'"
      />
      <WhatsAppInboxForm
        :initialValues="inbox"
        :submitForm="submitForm"
        :isLoading="isLoading"
        v-else-if="inbox.channel === 'whatsapp'"
      />
      <TelegramInboxForm
        :initialValues="inbox"
        :submitForm="submitForm"
        :isLoading="isLoading"
        v-else-if="inbox.channel === 'telegram'"
      />
      <ApiInboxForm
        :initialValues="inbox"
        :submitForm="submitForm"
        :isLoading="isLoading"
        v-else-if="inbox.channel === 'api'"
      />
      <MetaInboxForm
        :key="inbox.channel"
        :channel="inbox.channel"
        :initial-values="inbox"
        :submitForm="submitForm"
        :isLoading="isLoading"
        v-else-if="inbox.channel === 'messenger' || inbox.channel === 'instagram'"
      />
      <WhatsAppChatLink v-if="inbox.channel === 'whatsapp' && inbox.id" :inbox-id="inbox.id" class="mt-6" />
    </div>
  </LoadingOverlay>
</template>

<script setup>
import { onMounted, onUnmounted, ref } from 'vue'
import api from '@/api'
import EmailInboxForm from '@/features/admin/inbox/EmailInboxForm.vue'
import LivechatInboxForm from '@/features/admin/inbox/LivechatInboxForm.vue'
import WhatsAppInboxForm from '@/features/admin/inbox/WhatsAppInboxForm.vue'
import WhatsAppChatLink from '@/features/admin/inbox/WhatsAppChatLink.vue'
import TelegramInboxForm from '@/features/admin/inbox/TelegramInboxForm.vue'
import ApiInboxForm from '@/features/admin/inbox/ApiInboxForm.vue'
import MetaInboxForm from '@/features/admin/inbox/MetaInboxForm.vue'
import { CustomBreadcrumb } from '@shared-ui/components/ui/breadcrumb/index.js'
import CopyButton from '@/components/button/CopyButton.vue'
import LoadingOverlay from '@main/components/layout/LoadingOverlay.vue'
import AdminToolbar from '@main/layouts/admin/AdminToolbar.vue'
import { EMITTER_EVENTS } from '@/constants/emitterEvents.js'
import { AUTH_TYPE_PASSWORD, AUTH_TYPE_OAUTH2 } from '@/constants/auth.js'
import { useEmitter } from '@/composables/useEmitter'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useI18n } from 'vue-i18n'
import { useInboxStore } from '@/stores/inbox'

const emitter = useEmitter()
const inboxStore = useInboxStore()
const { t } = useI18n()
const formLoading = ref(false)
const isLoading = ref(false)
const inbox = ref({})
const aliasVerificationState = ref({})
let verificationPollTimer = null
let isUnmounted = false
const availableLanguages = ref([])
const breadcrumbLinks = [
  { path: 'inbox-list', label: t('globals.terms.inbox', 2) },
  { path: '', label: t('inbox.edit') }
]

const submitForm = (values) => {
  let payload

  if (inbox.value.channel === 'email') {
    const config = {
      auth_type: values.auth_type,
      reply_to: values.reply_to,
      enable_plus_addressing: values.enable_plus_addressing,
      imap: values.imap_enabled === false ? [] : [{ ...values.imap }],
      smtp: [{ ...values.smtp }]
    }

    if (values.auth_type === AUTH_TYPE_OAUTH2) {
      config.oauth = values.oauth
    }

    payload = {
      ...values,
      channel: inbox.value.channel,
      config
    }

    if (payload.config.imap[0]?.password?.includes('•')) {
      payload.config.imap[0].password = ''
    }

    if (payload.config.auth_type === AUTH_TYPE_OAUTH2) {
      if (payload.config.oauth.access_token?.includes('•')) {
        payload.config.oauth.access_token = ''
      }
      if (payload.config.oauth.client_secret?.includes('•')) {
        payload.config.oauth.client_secret = ''
      }
      if (payload.config.oauth.refresh_token?.includes('•')) {
        payload.config.oauth.refresh_token = ''
      }
    }

    payload.config.smtp.forEach((smtp) => {
      if (smtp.password?.includes('•')) {
        smtp.password = ''
      }
    })
  } else if (inbox.value.channel === 'livechat') {
    payload = {
      ...values,
      channel: inbox.value.channel,
      config: values.config
    }
  } else if (inbox.value.channel === 'whatsapp') {
    payload = {
      name: values.name,
      from: values.from,
      channel: inbox.value.channel,
      enabled: values.enabled,
      csat_enabled: values.csat_enabled,
      prompt_tags_on_reply: values.prompt_tags_on_reply,
      reopen_window_hours: values.reopen_window_hours,
      config: { ...values.config }
    }
    // Emptying a masked secret makes the backend keep the existing encrypted value.
    if (payload.config.access_token?.includes('•')) {
      payload.config.access_token = ''
    }
    if (payload.config.app_secret?.includes('•')) {
      payload.config.app_secret = ''
    }
  } else if (inbox.value.channel === 'telegram') {
    payload = {
      name: values.name,
      from: inbox.value.from,
      channel: inbox.value.channel,
      enabled: values.enabled,
      csat_enabled: false,
      prompt_tags_on_reply: values.prompt_tags_on_reply,
      reopen_window_hours: values.reopen_window_hours,
      config: { ...values.config }
    }
    // Emptying a masked token makes the backend keep the stored one.
    if (payload.config.bot_token?.includes('•')) {
      payload.config.bot_token = ''
    }
  } else if (inbox.value.channel === 'api') {
    // The token and secret are kept by the backend.
    payload = {
      name: values.name,
      channel: inbox.value.channel,
      enabled: values.enabled,
      csat_enabled: false,
      prompt_tags_on_reply: values.prompt_tags_on_reply,
      reopen_window_hours: values.reopen_window_hours,
      config: { webhook_url: values.config.webhook_url }
    }
  } else if (inbox.value.channel === 'messenger' || inbox.value.channel === 'instagram') {
    payload = {
      name: values.name,
      channel: inbox.value.channel,
      enabled: values.enabled,
      csat_enabled: false,
      prompt_tags_on_reply: values.prompt_tags_on_reply,
      reopen_window_hours: values.reopen_window_hours,
      config: { ...values.config, verify_token: inbox.value.config?.verify_token || '' }
    }
    // Emptying a masked secret makes the backend keep the stored one.
    for (const field of ['access_token', 'app_secret']) {
      if (payload.config[field]?.includes('•')) payload.config[field] = ''
    }
  }

  return updateInbox(payload)
}
const updateInbox = async (payload) => {
  try {
    isLoading.value = true
    const response = await api.updateInbox(inbox.value.id, payload)
    setInboxData(response.data.data)
    await inboxStore.fetchInboxes(true /* force */)
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('globals.messages.savedSuccessfully')
    })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isLoading.value = false
  }
}

const verifyAlias = async (email) => {
  try {
    await api.verifyInboxAlias(inbox.value.id, { email })
    const key = email.trim().toLowerCase()
    aliasVerificationState.value[key] = { verification_status: 'pending' }
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    await pollAliasVerification(true /* force */)
    if (hasPendingAlias()) startVerificationPolling()
  }
}

const stopVerificationPolling = () => {
  if (verificationPollTimer) {
    clearInterval(verificationPollTimer)
    verificationPollTimer = null
  }
}

const hasPendingAlias = () =>
  Object.values(aliasVerificationState.value).some(
    (state) => state.verification_status === 'pending'
  )

const setAliasVerificationState = (aliases) => {
  aliasVerificationState.value = Object.fromEntries(
    aliases.map((alias) => [alias.email, { verification_status: alias.verification_status }])
  )
}

const pollAliasVerification = async (force = false) => {
  if (!force && !hasPendingAlias()) {
    stopVerificationPolling()
    return
  }

  try {
    const response = await api.getInbox(props.id)
    const aliases = response.data.data.aliases || []
    const statusChanged = aliases.some(
      (alias) =>
        aliasVerificationState.value[alias.email]?.verification_status !== alias.verification_status
    )
    setAliasVerificationState(aliases)
    if (force || statusChanged) {
      await inboxStore.fetchInboxes(true /* force */)
    }
    if (!hasPendingAlias()) {
      stopVerificationPolling()
    }
  } catch {
    // Ignored, the next poll retries.
  }
}

const startVerificationPolling = () => {
  stopVerificationPolling()
  if (isUnmounted) return
  verificationPollTimer = setInterval(pollAliasVerification, 5000)
}

const setInboxData = (inboxData) => {
  // OAuth inboxes always receive over IMAP.
  inboxData.imap_enabled = inboxData?.config?.auth_type === AUTH_TYPE_OAUTH2 || (inboxData?.config?.imap?.length ?? 0) > 0
  inboxData.imap = inboxData?.config?.imap?.[0] || {}
  if (inboxData?.config?.smtp) {
    inboxData.smtp = inboxData?.config?.smtp[0]
  }
  inboxData.auth_type = inboxData?.config?.auth_type || AUTH_TYPE_PASSWORD
  inboxData.oauth = inboxData?.config?.oauth || {}
  inboxData.enable_plus_addressing = inboxData?.config?.enable_plus_addressing || false
  inboxData.reply_to = inboxData?.config?.reply_to || ''
  inboxData.aliases = inboxData?.aliases || []
  inbox.value = inboxData
  setAliasVerificationState(inboxData.aliases)
  if (hasPendingAlias()) {
    startVerificationPolling()
  }
}

onMounted(async () => {
  try {
    formLoading.value = true
    const [resp, langsResp] = await Promise.all([
      api.getInbox(props.id),
      api.getAvailableLanguages()
    ])
    availableLanguages.value = langsResp.data.data
    setInboxData(resp.data.data)
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    formLoading.value = false
  }
})

onUnmounted(() => {
  isUnmounted = true
  stopVerificationPolling()
})

const props = defineProps({
  id: {
    type: String,
    required: true
  }
})
</script>
