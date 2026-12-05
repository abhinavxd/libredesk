<template>
  <div class="mb-5">
    <CustomBreadcrumb :links="breadcrumbLinks" />
  </div>
  <div class="space-y-6">
    <div v-if="currentStep === 1" class="space-y-4 mt-10">
      <h3 class="ui-heading">{{ $t('admin.inbox.chooseChannel') }}</h3>
      <FormGrid>
        <MenuCard
          v-for="channel in channels"
          :key="channel.title"
          :onClick="channel.onClick"
          :title="channel.title"
          :subTitle="channel.subTitle"
          :icon="channel.icon"
          :badge="channel.badge"
        >
        </MenuCard>
      </FormGrid>
    </div>

    <div v-else-if="currentStep === 2" class="space-y-6">
      <Button @click="goBack" variant="link" size="xs">← {{ $t('globals.messages.back') }}</Button>
      <div v-if="selectedChannel === 'email'">
        <EmailInboxForm
          :initial-values="{}"
          :submitForm="submitForm"
          :isLoading="isLoading"
          :isNewForm="true"
        />
      </div>
      <div v-else-if="selectedChannel === 'livechat'">
        <LivechatInboxForm
          :initial-values="{}"
          :submitForm="submitLiveChatForm"
          :isLoading="isLoading"
          :isNewForm="true"
          :available-languages="availableLanguages"
        />
      </div>
      <div v-else-if="selectedChannel === 'telegram'">
        <TelegramInboxForm
          :initial-values="{}"
          :submitForm="submitTelegramForm"
          :isLoading="isLoading"
          :isNewForm="true"
        />
      </div>
      <div v-else-if="selectedChannel === 'api'">
        <ApiInboxForm
          :initial-values="{}"
          :submitForm="submitApiForm"
          :isLoading="isLoading"
          :isNewForm="true"
        />
      </div>
      <div v-else-if="selectedChannel === 'messenger' || selectedChannel === 'instagram'">
        <MetaInboxForm
          :key="selectedChannel"
          :channel="selectedChannel"
          :initial-values="{}"
          :submitForm="submitMetaForm"
          :isLoading="isLoading"
          :isNewForm="true"
        />
      </div>
      <div v-else-if="selectedChannel === 'whatsapp'">
        <WhatsAppInboxForm
          :initial-values="{}"
          :submitForm="submitWhatsAppForm"
          :isLoading="isLoading"
          :isNewForm="true"
        />
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { Button } from '@shared-ui/components/ui/button'
import { useRouter } from 'vue-router'
import { CustomBreadcrumb } from '@shared-ui/components/ui/breadcrumb/index.js'
import { Mail, MessageCircle, Webhook, Facebook, Instagram } from 'lucide-vue-next'
import WhatsAppIcon from '@main/components/icons/WhatsAppIcon.vue'
import MenuCard from '@main/components/layout/MenuCard.vue'
import FormGrid from '@shared-ui/components/FormGrid.vue'
import EmailInboxForm from '@/features/admin/inbox/EmailInboxForm.vue'
import LivechatInboxForm from '@/features/admin/inbox/LivechatInboxForm.vue'
import WhatsAppInboxForm from '@/features/admin/inbox/WhatsAppInboxForm.vue'
import MetaInboxForm from '@/features/admin/inbox/MetaInboxForm.vue'
import TelegramInboxForm from '@/features/admin/inbox/TelegramInboxForm.vue'
import ApiInboxForm from '@/features/admin/inbox/ApiInboxForm.vue'
import TelegramIcon from '@main/components/icons/TelegramIcon.vue'
import api from '@/api'
import { EMITTER_EVENTS } from '@/constants/emitterEvents.js'
import { useEmitter } from '@/composables/useEmitter'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useI18n } from 'vue-i18n'

const { t } = useI18n()
const emitter = useEmitter()
const isLoading = ref(false)
const availableLanguages = ref([])
const currentStep = ref(1)
const selectedChannel = ref(null)
const router = useRouter()
const breadcrumbLinks = [
  { path: 'inbox-list', label: t('globals.terms.inbox', 2) },
  { path: '', label: t('inbox.newInbox') }
]

const selectChannel = (channel) => {
  selectedChannel.value = channel
  currentStep.value = 2
}

const selectEmailChannel = () => {
  selectChannel('email')
}

const selectLiveChatChannel = () => {
  selectChannel('livechat')
}

const selectWhatsAppChannel = () => {
  selectChannel('whatsapp')
}

const channels = [
  {
    title: t('globals.terms.email'),
    subTitle: t('admin.inbox.createEmailInbox'),
    onClick: selectEmailChannel,
    icon: Mail
  },
  {
    title: t('globals.terms.liveChat'),
    subTitle: t('admin.inbox.createLiveChatInbox'),
    onClick: selectLiveChatChannel,
    icon: MessageCircle
  },
  {
    title: t('globals.terms.whatsapp'),
    subTitle: t('admin.inbox.help.whatsapp'),
    onClick: selectWhatsAppChannel,
    icon: WhatsAppIcon,
    badge: t('globals.terms.beta')
  },
  {
    title: t('globals.terms.telegram'),
    subTitle: t('admin.inbox.help.telegram'),
    onClick: () => selectChannel('telegram'),
    icon: TelegramIcon
  },
  {
    title: t('admin.inbox.api.title'),
    subTitle: t('admin.inbox.help.api'),
    onClick: () => selectChannel('api'),
    icon: Webhook
  },
  {
    title: t('admin.inbox.messenger.title'),
    subTitle: t('admin.inbox.help.messenger'),
    onClick: () => selectChannel('messenger'),
    icon: Facebook
  },
  {
    title: t('admin.inbox.instagram.title'),
    subTitle: t('admin.inbox.help.instagram'),
    onClick: () => selectChannel('instagram'),
    icon: Instagram
  }
]

onMounted(async () => {
  try {
    const resp = await api.getAvailableLanguages()
    availableLanguages.value = resp.data.data
  } catch (error) {
    console.error('Error fetching available languages:', error)
  }
})

const goBack = () => {
  currentStep.value = 1
  selectedChannel.value = null
}

const submitForm = (values) => {
  const channelName = selectedChannel.value.toLowerCase()
  const payload = {
    name: values.name,
    from: values.from,
    aliases: values.aliases || [],
    from_name_template: values.from_name_template || '',
    channel: channelName,
    enabled: values.enabled ?? true,
    csat_enabled: values.csat_enabled ?? false,
    prompt_tags_on_reply: values.prompt_tags_on_reply ?? false,
    config: {
      reply_to: values.reply_to,
      enable_plus_addressing: values.enable_plus_addressing,
      imap: values.imap_enabled === false ? [] : [values.imap],
      smtp: [values.smtp]
    }
  }
  createInbox(payload)
}

const submitLiveChatForm = (values) => {
  const payload = {
    name: values.name,
    channel: 'livechat',
    enabled: values.enabled ?? true,
    csat_enabled: values.csat_enabled ?? false,
    prompt_tags_on_reply: values.prompt_tags_on_reply ?? false,
    secret: values.secret ?? '',
    linked_email_inbox_id: values.linked_email_inbox_id ?? null,
    config: values.config
  }
  createInbox(payload)
}

const submitWhatsAppForm = (values) => {
  const payload = {
    name: values.name,
    from: values.from,
    channel: 'whatsapp',
    enabled: values.enabled ?? true,
    csat_enabled: values.csat_enabled ?? false,
    prompt_tags_on_reply: values.prompt_tags_on_reply ?? false,
    reopen_window_hours: values.reopen_window_hours ?? 0,
    config: values.config
  }
  createInbox(payload)
}

const submitTelegramForm = (values) => {
  createInbox({
    name: values.name,
    channel: 'telegram',
    enabled: values.enabled ?? true,
    csat_enabled: false,
    prompt_tags_on_reply: values.prompt_tags_on_reply ?? false,
    reopen_window_hours: values.reopen_window_hours ?? 0,
    config: values.config
  })
}

const submitApiForm = (values) => {
  createInbox(
    {
      name: values.name,
      channel: 'api',
      enabled: values.enabled ?? true,
      csat_enabled: false,
      prompt_tags_on_reply: values.prompt_tags_on_reply ?? false,
      reopen_window_hours: values.reopen_window_hours ?? 0,
      config: values.config
    },
    true
  )
}

// Meta inboxes open on their edit page, which shows the callback URL and verify token.
const submitMetaForm = (values) => {
  createInbox(
    {
      name: values.name,
      channel: selectedChannel.value,
      enabled: values.enabled ?? true,
      csat_enabled: false,
      prompt_tags_on_reply: values.prompt_tags_on_reply ?? false,
      reopen_window_hours: values.reopen_window_hours ?? 0,
      config: values.config
    },
    true
  )
}

async function createInbox(payload, openAfterCreate = false) {
  try {
    isLoading.value = true
    const resp = await api.createInbox(payload)
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('globals.messages.savedSuccessfully')
    })
    // API and Meta inboxes show what to configure on the other side on their edit page.
    if (openAfterCreate && resp.data.data?.id) {
      router.push({ name: 'edit-inbox', params: { id: resp.data.data.id } })
      return
    }
    router.push({ name: 'inbox-list' })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isLoading.value = false
  }
}
</script>
