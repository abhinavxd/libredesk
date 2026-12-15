<template>
  <div class="h-full">
    <div class="flex flex-col space-y-5">
      <div class="space-y-1">
        <span class="sub-title">{{ $t('account.publicAvatar') }}</span>
        <p class="text-muted-foreground text-xs">{{ $t('account.changeAvatar') }}</p>
      </div>
      <AvatarUpload
        :src="userStore.avatar"
        :initials="userStore.getInitials"
        :label="$t('globals.messages.upload')"
        :disabled="isSaving"
        @upload="onCropped"
        @remove="removeAvatar"
      />

      <Button
        class="self-start"
        @click="saveUser"
        :isLoading="isSaving"
        :disabled="!pendingFile"
      >
        {{ $t('globals.messages.saveChanges') }}
      </Button>

      <div class="border-t border-border pt-5 flex flex-col space-y-4 max-w-md">
        <div class="space-y-1">
          <span class="sub-title">Chat Translation</span>
          <p class="text-muted-foreground text-xs">
            Choose your preferred language for reading chat messages.
          </p>
        </div>

        <div class="flex flex-col space-y-1.5">
          <label for="preferred-language" class="text-sm font-medium">Preferred Language</label>
          <select
            id="preferred-language"
            v-model="preferredLanguage"
            class="h-9 rounded-md border border-input bg-background px-3 py-1 text-sm shadow-sm focus:outline-none focus:ring-1 focus:ring-ring"
          >
            <option v-for="lang in SUPPORTED_LANGUAGES" :key="lang.code" :value="lang.code">
              {{ lang.label }}
            </option>
          </select>
        </div>

        <div class="flex items-center justify-between gap-4">
          <div class="space-y-0.5">
            <label for="auto-translate-toggle" class="text-sm font-medium">
              Auto-translate messages
            </label>
            <p class="text-xs text-muted-foreground">
              Automatically translate incoming messages into your preferred language.
            </p>
          </div>
          <Switch
            id="auto-translate-toggle"
            :checked="autoTranslate"
            :disabled="!preferredLanguage || isSavingTranslation"
            @update:checked="autoTranslate = $event"
          />
        </div>

        <Button
          class="self-start"
          @click="saveTranslationPrefs"
          :isLoading="isSavingTranslation"
        >
          {{ $t('globals.messages.saveChanges') }}
        </Button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { useUserStore } from '../../../stores/user'
import { SUPPORTED_LANGUAGES } from '../../../stores/translation'
import { Button } from '@shared-ui/components/ui/button'
import { Switch } from '@shared-ui/components/ui/switch'
import { AvatarUpload } from '@shared-ui/components/ui/avatar'
import { ref, watch } from 'vue'
import { useEmitter } from '../../../composables/useEmitter'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { EMITTER_EVENTS } from '../../../constants/emitterEvents.js'
import { useI18n } from 'vue-i18n'
import api from '../../../api'

const emitter = useEmitter()
const { t } = useI18n()
const isSaving = ref(false)
const userStore = useUserStore()
const pendingFile = ref(null)
const isSavingTranslation = ref(false)
const preferredLanguage = ref(userStore.user?.meta?.preferred_language || '')
const autoTranslate = ref(Boolean(userStore.user?.meta?.auto_translate))

watch(
  () => userStore.user?.meta,
  (meta) => {
    preferredLanguage.value = meta?.preferred_language || ''
    autoTranslate.value = Boolean(meta?.auto_translate)
  },
  { immediate: true }
)

const saveTranslationPrefs = async () => {
  try {
    isSavingTranslation.value = true
    await api.updateAgentTranslationPrefs({
      preferred_language: preferredLanguage.value,
      auto_translate: Boolean(preferredLanguage.value && autoTranslate.value)
    })
    await userStore.getCurrentUser()
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('globals.messages.savedSuccessfully')
    })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isSavingTranslation.value = false
  }
}

const onCropped = (file) => {
  if (isSaving.value) return
  pendingFile.value = file
  userStore.setAvatar(URL.createObjectURL(file))
}

const saveUser = async () => {
  if (!pendingFile.value) return
  const formData = new FormData()
  formData.append('files', pendingFile.value, 'avatar.png')
  try {
    isSaving.value = true
    await api.updateCurrentUser(formData)
    pendingFile.value = null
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

const removeAvatar = async () => {
  if (isSaving.value) return
  try {
    await api.deleteUserAvatar()
    pendingFile.value = null
    userStore.clearAvatar()
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('account.avatarRemoved')
    })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  }
}
</script>
