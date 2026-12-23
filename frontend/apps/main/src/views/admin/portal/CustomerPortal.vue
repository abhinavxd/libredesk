<template>
  <Dialog v-model:open="dialogOpen">
    <Tabs v-model="selectedTab" default-value="settings">
      <AdminToolbar v-model:search="searchTerm" :searchable="selectedTab === 'forms'" class="mb-5">
        <template #left>
          <TabsList class="w-max justify-start">
            <TabsTrigger value="settings">{{ $t('globals.terms.setting', 2) }}</TabsTrigger>
            <TabsTrigger value="forms">{{ $t('globals.terms.ticketForm', 2) }}</TabsTrigger>
          </TabsList>
        </template>
        <template v-if="selectedTab === 'forms'" #actions>
          <DialogTrigger as-child @click="newForm">
            <Button type="button">{{ $t('globals.messages.newTicketForm') }}</Button>
          </DialogTrigger>
        </template>
      </AdminToolbar>
      <TabsContent value="settings">
        <AdminSplitLayout>
          <template #content>
            <LoadingOverlay :loading="isLoading">
              <PortalSettingForm
                v-if="isInitialized && !loadFailed"
                :submitForm="submitForm"
                :initial-values="initialValues"
                :inboxes="inboxes"
                :help-centers="helpCenters"
                :ticket-forms="ticketForms"
              />
            </LoadingOverlay>
          </template>
          <template #help>
            <div class="space-y-4">
              <p>{{ $t('admin.portal.help') }}</p>
              <p>{{ $t('admin.portal.emailSetup') }}</p>
              <Button
                v-if="initialValues.enabled"
                as="a"
                href="/portal"
                target="_blank"
                rel="noopener noreferrer"
                variant="outline"
              >
                {{ $t('globals.messages.openCustomerPortal') }}
              </Button>
            </div>
          </template>
        </AdminSplitLayout>
      </TabsContent>
      <TabsContent value="forms">
        <PortalForms
          v-model:search="searchTerm"
          :forms="ticketForms"
          :loading="formsLoading || isLoading"
          @edit="editForm"
        />
      </TabsContent>
    </Tabs>
    <DialogContent class="sm:max-w-[700px] max-h-[85vh] overflow-y-auto">
      <DialogHeader>
        <DialogTitle>
          {{
            current.id
              ? $t('globals.messages.editTicketForm')
              : $t('globals.messages.newTicketForm')
          }}
        </DialogTitle>
        <DialogDescription />
      </DialogHeader>
      <form @submit.prevent="save">
        <TicketFormEditor v-model="current" />
        <DialogFooter class="mt-6">
          <Button type="submit" :isLoading="isSaving">
            {{ current.id ? $t('globals.messages.save') : $t('globals.messages.create') }}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>

<script setup>
import { ref, onMounted, onUnmounted } from 'vue'
import LoadingOverlay from '@/components/layout/LoadingOverlay.vue'
import PortalSettingForm from '@/features/admin/portal/PortalSettingForm.vue'
import PortalForms from '@main/views/admin/portal/PortalForms.vue'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@shared-ui/components/ui/tabs'
import { Button } from '@shared-ui/components/ui/button'
import AdminSplitLayout from '@/layouts/admin/AdminSplitLayout.vue'
import AdminToolbar from '@main/layouts/admin/AdminToolbar.vue'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import api from '@/api'
import TicketFormEditor from '@main/features/admin/portal/forms/TicketFormEditor.vue'
import { useI18n } from 'vue-i18n'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger
} from '@shared-ui/components/ui/dialog'

const { t } = useI18n()
const selectedTab = ref('settings')
const searchTerm = ref('')
const initialValues = ref({})
const inboxes = ref([])
const helpCenters = ref([])
const ticketForms = ref([])
const formsLoading = ref(false)
const isLoading = ref(true)
const isInitialized = ref(false)
const emitter = useEmitter()

const isSaving = ref(false)
const dialogOpen = ref(false)
const current = ref({ id: 0, name: '', ask_subject: true, fields: [] })

const blank = () => ({ id: 0, name: '', ask_subject: true, fields: [] })

const refreshHandler = (data) => {
  if (data?.model === 'portal-forms') fetchTicketForms()
}
const editHandler = (data) => {
  if (data?.model === 'portal-forms') editForm(data.data)
}

onMounted(() => {
  emitter.on(EMITTER_EVENTS.REFRESH_LIST, refreshHandler)
  emitter.on(EMITTER_EVENTS.EDIT_MODEL, editHandler)
})

onUnmounted(() => {
  emitter.off(EMITTER_EVENTS.REFRESH_LIST, refreshHandler)
  emitter.off(EMITTER_EVENTS.EDIT_MODEL, editHandler)
})

const newForm = () => {
  current.value = blank()
  dialogOpen.value = true
}

const editForm = (form) => {
  current.value = JSON.parse(JSON.stringify({ ...blank(), ...form, fields: form.fields || [] }))
  dialogOpen.value = true
}

// A form that never loaded would save zod defaults over the live settings.
const loadFailed = ref(false)

onMounted(async () => {
  isLoading.value = true
  try {
    const [settingsResp, inboxesResp, helpCentersResp, formsResp] = await Promise.all([
      api.getSettings('portal'),
      api.getInboxes(),
      api.getPortalHelpCenters(),
      api.getPortalForms()
    ])
    ticketForms.value = formsResp.data.data || []
    const allInboxes = inboxesResp.data.data || []
    inboxes.value = allInboxes.filter((inb) => inb.channel === 'email' && inb.enabled)
    helpCenters.value = helpCentersResp.data.data || []
    const data = settingsResp.data.data
    initialValues.value = Object.keys(data).reduce((acc, key) => {
      acc[key.replace(/^portal\./, '')] = data[key]
      return acc
    }, {})
    isInitialized.value = true
  } catch (error) {
    loadFailed.value = true
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isLoading.value = false
  }
})

const fetchTicketForms = async () => {
  try {
    formsLoading.value = true
    const resp = await api.getPortalForms()
    ticketForms.value = resp.data.data || []
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    formsLoading.value = false
  }
}

const submitForm = async (values) => {
  if (!isInitialized.value || loadFailed.value) return
  await api.updateSettings('portal', {
    'portal.enabled': values.enabled,
    'portal.tickets_from_article_only': values.tickets_from_article_only,
    'portal.inbox_id': Number(values.inbox_id) || 0,
    'portal.help_center_id': Number(values.help_center_id) || 0,
    'portal.form_id': Number(values.form_id) || 0,
    'portal.max_attachments': values.max_attachments,
    'portal.max_attachment_size_mb': values.max_attachment_size_mb,
    'portal.status_in_progress': values.status_in_progress,
    'portal.status_awaiting_reply': values.status_awaiting_reply,
    'portal.status_resolved': values.status_resolved,
    'portal.reply_time_message': values.reply_time_message
  })
  initialValues.value = { ...values }
}
const save = async () => {
  try {
    isSaving.value = true
    const payload = {
      name: current.value.name,
      ask_subject: current.value.ask_subject,
      fields: current.value.fields
    }
    if (current.value.id) {
      await api.updatePortalForm(current.value.id, payload)
    } else {
      await api.createPortalForm(payload)
    }
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('globals.messages.savedSuccessfully')
    })
    dialogOpen.value = false
    fetchTicketForms()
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
