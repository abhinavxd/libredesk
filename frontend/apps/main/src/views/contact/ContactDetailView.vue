<template>
  <ContactDetail>
    <div class="flex flex-col mx-auto items-start">
      <div class="mb-6" v-if="userStore.can('contacts:read_all')">
        <CustomBreadcrumb :links="breadcrumbLinks" />
      </div>

      <div v-if="contact" class="w-full" :class="{ 'loading-fade': formLoading }">
        <ContactSummary
          :contact="contact"
          :loading="formLoading"
          @upload="onUpload"
          @remove="onRemove"
          @toggle-block="showBlockConfirmation = true"
          @export="exportContact"
          @delete="showDeleteConfirmation = true"
        />
        <!-- The tabs depend on the agent's permissions, which can arrive after the contact. -->
        <ContactTabs
          v-if="userStore.userID"
          class="mt-6 border-t border-border pt-5"
          :contact-id="contact.id"
        >
          <template #details>
            <ContactForm :formLoading="formLoading" :onSubmit="onSubmit" />
          </template>
        </ContactTabs>
      </div>

      <Spinner v-if="formLoading" />

      <AlertDialog :open="showBlockConfirmation" @update:open="(v) => (showBlockConfirmation = v)">
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {{ contact?.enabled ? t('contact.blockContact') : t('contact.unblockContact') }}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {{ contact?.enabled ? t('contact.blockConfirm') : t('contact.unblockConfirm') }}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{{ t('globals.messages.cancel') }}</AlertDialogCancel>
            <AlertDialogAction
              :variant="contact?.enabled ? 'destructive' : 'default'"
              @click="confirmToggleBlock"
            >
              {{ contact?.enabled ? t('globals.messages.block') : t('globals.messages.unblock') }}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        :open="showDeleteConfirmation"
        @update:open="(v) => (showDeleteConfirmation = v)"
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{{ t('contact.deleteContact') }}</AlertDialogTitle>
            <AlertDialogDescription>{{ t('contact.deleteConfirm') }}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{{ t('globals.messages.cancel') }}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" @click="confirmDelete">
              {{ t('globals.messages.delete') }}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  </ContactDetail>
</template>

<script setup>
import { ref, onMounted, onUnmounted, computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useForm } from 'vee-validate'
import { toTypedSchema } from '@vee-validate/zod'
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
import { useUserStore } from '@/stores/user'
import { useContactStore } from '@/stores/contact'
import ContactDetail from '@/layouts/contact/ContactDetail.vue'
import api from '@/api'
import ContactForm from '@/features/contact/ContactForm.vue'
import ContactSummary from '@/features/contact/ContactSummary.vue'
import ContactTabs from '@/features/contact/ContactTabs.vue'
import { createFormSchema } from '@/features/contact/formSchema.js'
import { useEmitter } from '@/composables/useEmitter'
import { EMITTER_EVENTS, CONTACT_ACTIONS } from '@/constants/emitterEvents'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { downloadBlobResponse, parseBlobError } from '@shared-ui/utils/file'
import { CustomBreadcrumb } from '@shared-ui/components/ui/breadcrumb'
import { Spinner } from '@shared-ui/components/ui/spinner'

// Fields in one group are kept or refreshed together, so a phone number never gets another country code.
const FIELD_GROUPS = [
  ['first_name'],
  ['last_name'],
  ['email'],
  ['phone_number', 'phone_number_country_code'],
  ['country']
]

const { t } = useI18n()
const emitter = useEmitter()
const route = useRoute()
const router = useRouter()
const { id: contactId } = route.params
let isClosed = false
const formLoading = ref(false)
const contact = ref(null)
const showBlockConfirmation = ref(false)
const showDeleteConfirmation = ref(false)
const userStore = useUserStore()
const contactStore = useContactStore()

const form = useForm({
  validationSchema: computed(() => toTypedSchema(createFormSchema(t, contact.value?.channel_identities)))
})

const breadcrumbLinks = computed(() => [
  { path: 'contacts', label: t('globals.terms.contact', 2) },
  { path: '', label: contact.value && `${contact.value.first_name} ${contact.value.last_name}`.trim() }
])

const paletteActions = {
  [CONTACT_ACTIONS.TOGGLE_BLOCK]: () => (showBlockConfirmation.value = true),
  [CONTACT_ACTIONS.EXPORT]: () => exportContact(),
  [CONTACT_ACTIONS.DELETE]: () => (showDeleteConfirmation.value = true)
}
const onPaletteAction = (action) => paletteActions[action]?.()

onMounted(() => {
  emitter.on(EMITTER_EVENTS.CONTACT_ACTION, onPaletteAction)
  fetchContact()
})

onUnmounted(() => {
  isClosed = true
  emitter.off(EMITTER_EVENTS.CONTACT_ACTION, onPaletteAction)
  contactStore.clearCurrent()
})

async function fetchContact({ keepEdits = false } = {}) {
  formLoading.value = true
  try {
    const { data } = await api.getContact(contactId)
    // The contact store belongs to the page that is open now.
    if (isClosed) return
    const edits = keepEdits ? unsavedEdits() : {}
    contact.value = data.data
    contactStore.setCurrent(data.data)
    form.setValues({ ...data.data, ...edits }, false)
  } catch (err) {
    showError(err)
  } finally {
    formLoading.value = false
  }
}

// Untouched fields are left out, so a refresh can replace them with what another agent saved.
function unsavedEdits() {
  const isEdited = (field) => (form.values[field] ?? '') !== (contact.value[field] ?? '')
  const edited = FIELD_GROUPS.filter((group) => group.some(isEdited)).flat()
  return Object.fromEntries(edited.map((field) => [field, form.values[field]]))
}

async function confirmToggleBlock() {
  showBlockConfirmation.value = false
  await toggleBlock()
}

async function toggleBlock() {
  const { enabled } = contact.value
  try {
    await api.blockContact(contact.value.id, { enabled: !enabled })
    await fetchContact({ keepEdits: true })
    emitToast(enabled ? t('contact.blockedSuccessfully') : t('contact.unblockedSuccessfully'))
  } catch (err) {
    showError(err)
  }
}

async function confirmDelete() {
  showDeleteConfirmation.value = false
  try {
    formLoading.value = true
    await api.deleteContact(contact.value.id)
    emitToast(t('globals.messages.deletedSuccessfully'))
    router.push({ name: 'contacts' })
  } catch (err) {
    showError(err)
  } finally {
    formLoading.value = false
  }
}

async function exportContact() {
  try {
    const response = await api.exportContact(contact.value.id)
    downloadBlobResponse(response, `contact-${contact.value.id}-data.json`)
  } catch (err) {
    showError(await parseBlobError(err))
  }
}

const onSubmit = form.handleSubmit(async (values) => {
  try {
    formLoading.value = true
    await api.updateContact(contact.value.id, { ...values })
    await fetchContact()
    emitToast(t('globals.messages.savedSuccessfully'))
  } catch (err) {
    showError(err)
  } finally {
    formLoading.value = false
  }
})

const onUpload = (file) => changeAvatar(() => api.updateContactAvatar(contactId, { files: file }))
const onRemove = () => changeAvatar(() => api.deleteContactAvatar(contactId))

async function changeAvatar(request) {
  try {
    formLoading.value = true
    await request()
    emitToast(t('toast.avatarUpdated'))
    await fetchContact({ keepEdits: true })
  } catch (err) {
    showError(err)
  } finally {
    formLoading.value = false
  }
}

function emitToast(description) {
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description })
}

function showError(err) {
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
    variant: 'destructive',
    description: handleHTTPError(err).message
  })
}
</script>
