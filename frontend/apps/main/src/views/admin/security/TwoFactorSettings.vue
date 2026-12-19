<template>
  <AdminSplitLayout>
    <template #content>
      <LoadingOverlay :loading="isLoading">
        <form @submit.prevent="save" class="space-y-8 w-full">
          <SwitchField
            :title="t('admin.security.requireTwoFactor')"
            :description="t('admin.security.requireTwoFactor.description')"
            :checked="requireTwoFactor"
            :disabled="!isLoaded"
            @update:checked="requireTwoFactor = $event"
          />
          <div class="flex pt-4">
            <Button type="submit" :disabled="!isLoaded" :isLoading="isSaving">
              {{ t('globals.messages.save') }}
            </Button>
          </div>
        </form>
      </LoadingOverlay>
    </template>
    <template #help>
      <p>{{ t('admin.security.twoFactorHelp') }}</p>
    </template>
  </AdminSplitLayout>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import LoadingOverlay from '@main/components/layout/LoadingOverlay.vue'
import AdminSplitLayout from '@main/layouts/admin/AdminSplitLayout.vue'
import SwitchField from '@shared-ui/components/SwitchField.vue'
import { Button } from '@shared-ui/components/ui/button'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import api from '@main/api'

const { t } = useI18n()
const emitter = useEmitter()
const isLoading = ref(true)
const isSaving = ref(false)
const requireTwoFactor = ref()
const isLoaded = computed(() => typeof requireTwoFactor.value === 'boolean')

onMounted(async () => {
  try {
    const { data } = await api.getSettings('security')
    requireTwoFactor.value = data.data['security.require_two_factor']
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isLoading.value = false
  }
})

const save = async () => {
  if (!isLoaded.value) return
  isSaving.value = true
  try {
    const { data } = await api.updateSettings('security', {
      'security.require_two_factor': requireTwoFactor.value
    })
    requireTwoFactor.value = data.data['security.require_two_factor']
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('globals.messages.savedSuccessfully')
    })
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
