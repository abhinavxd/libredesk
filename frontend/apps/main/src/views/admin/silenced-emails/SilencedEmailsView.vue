<template>
  <div>
    <AdminSplitLayout>
      <template #content>
        <LoadingOverlay :loading="isLoading" reserve-height>
          <AdminToolbar v-model:search="searchTerm" searchable class="mb-5">
            <template #actions>
              <Dialog v-model:open="dialogOpen">
                <DialogTrigger as-child @click="openAddDialog">
                  <Button>{{ t('admin.silencedEmails.add') }}</Button>
                </DialogTrigger>
                <DialogContent class="sm:max-w-[440px]">
                  <DialogHeader>
                    <DialogTitle class="mb-1">
                      {{ t('admin.silencedEmails.addTitle') }}
                    </DialogTitle>
                    <DialogDescription>
                      {{ t('admin.silencedEmails.addDescription') }}
                    </DialogDescription>
                  </DialogHeader>
                  <form class="space-y-4 mt-2" @submit.prevent="onAddSubmit">
                    <div class="space-y-2">
                      <label class="text-sm font-medium leading-none" for="silenced-email-input">
                        {{ t('globals.terms.email') }}
                      </label>
                      <Input
                        id="silenced-email-input"
                        v-model="newEmail"
                        type="email"
                        required
                        autocomplete="off"
                        :placeholder="t('admin.silencedEmails.emailPlaceholder')"
                      />
                      <p v-if="formError" class="text-xs text-destructive">{{ formError }}</p>
                    </div>
                    <DialogFooter class="mt-6">
                      <Button
                        type="button"
                        variant="outline"
                        :disabled="isSubmitting"
                        @click="dialogOpen = false"
                      >
                        {{ t('globals.messages.cancel') }}
                      </Button>
                      <Button type="submit" :disabled="isSubmitting">
                        {{ t('admin.silencedEmails.add') }}
                      </Button>
                    </DialogFooter>
                  </form>
                </DialogContent>
              </Dialog>
            </template>
          </AdminToolbar>

          <div>
            <DataTable
              v-model:search="searchTerm"
              :searchable="false"
              :columns="columns"
              :data="silencedEmails"
              :loading="isLoading"
              :empty-text="t('admin.silencedEmails.empty')"
            />
          </div>
        </LoadingOverlay>
      </template>

      <template #help>
        <p>{{ t('admin.silencedEmails.help') }}</p>
      </template>
    </AdminSplitLayout>
  </div>
</template>

<script setup>
import { computed, h, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AdminSplitLayout from '@/layouts/admin/AdminSplitLayout.vue'
import AdminToolbar from '@main/layouts/admin/AdminToolbar.vue'
import DataTable from '@main/components/datatable/DataTable.vue'
import LoadingOverlay from '@main/components/layout/LoadingOverlay.vue'
import TableDate from '@main/components/table/TableDate.vue'
import { Button } from '@shared-ui/components/ui/button/index.js'
import { Input } from '@shared-ui/components/ui/input/index.js'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger
} from '@shared-ui/components/ui/dialog/index.js'
import { useEmitter } from '@/composables/useEmitter.js'
import { EMITTER_EVENTS } from '@/constants/emitterEvents.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import api from '@/api/index.js'

const { t } = useI18n()
const emitter = useEmitter()

const searchTerm = ref('')
const isLoading = ref(false)
const isSubmitting = ref(false)
const busyEmail = ref('')
const dialogOpen = ref(false)
const newEmail = ref('')
const formError = ref('')
const silencedEmails = ref([])

const loadSilencedEmails = async () => {
  isLoading.value = true
  try {
    const resp = await api.getSilencedEmails()
    silencedEmails.value = Array.isArray(resp.data?.data) ? resp.data.data : []
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isLoading.value = false
  }
}

const openAddDialog = () => {
  newEmail.value = ''
  formError.value = ''
  dialogOpen.value = true
}

const onAddSubmit = async () => {
  const email = newEmail.value.trim().toLowerCase()
  if (!email || !email.includes('@')) {
    formError.value = t('admin.silencedEmails.invalidEmail')
    return
  }
  formError.value = ''
  isSubmitting.value = true
  try {
    const resp = await api.silenceEmailAddress(email)
    const closedCount = Number(resp.data?.data?.closed_count || 0)
    dialogOpen.value = false
    newEmail.value = ''
    await loadSilencedEmails()
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description:
        closedCount > 0
          ? t('admin.silencedEmails.silencedSuccessWithClosed', { email, count: closedCount })
          : t('admin.silencedEmails.silencedSuccess', { email })
    })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isSubmitting.value = false
  }
}

const handleUnsilence = async (email) => {
  if (!email || busyEmail.value) return
  busyEmail.value = email
  try {
    await api.unsilenceEmailAddress(email)
    silencedEmails.value = silencedEmails.value.filter((item) => item.email !== email)
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('conversation.unsilencedSuccess', { email })
    })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    busyEmail.value = ''
  }
}

const columns = computed(() => [
  {
    accessorKey: 'email',
    header: () => h('div', null, t('globals.terms.email')),
    cell: ({ row }) =>
      h('div', { class: 'font-medium text-foreground' }, row.getValue('email'))
  },
  {
    accessorKey: 'created_at',
    meta: { compact: true },
    enableGlobalFilter: false,
    header: () => h('div', null, t('admin.silencedEmails.silencedAt')),
    cell: ({ row }) => h(TableDate, { value: row.getValue('created_at') })
  },
  {
    id: 'actions',
    meta: { compact: true },
    enableHiding: false,
    enableSorting: false,
    header: () => h('div', null, ''),
    cell: ({ row }) => {
      const email = row.original.email
      return h(
        'div',
        { class: 'flex justify-end' },
        h(
          Button,
          {
            variant: 'outline',
            size: 'sm',
            class: 'max-md:!w-auto max-md:px-3',
            disabled: busyEmail.value === email,
            onClick: () => handleUnsilence(email)
          },
          () => t('admin.silencedEmails.unsilence')
        )
      )
    }
  }
])

onMounted(() => {
  loadSilencedEmails()
})
</script>
