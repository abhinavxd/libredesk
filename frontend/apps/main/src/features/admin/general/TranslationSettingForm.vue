<template>
  <div class="border-t border-border mt-8 pt-6 space-y-5 max-w-xl">
    <div class="space-y-1">
      <h3 class="text-base font-medium">Real-Time Chat Translation</h3>
      <p class="text-xs text-muted-foreground">
        Configure automatic message translation for agents and customers.
      </p>
    </div>

    <div class="flex items-center justify-between gap-4">
      <div class="space-y-0.5">
        <label for="tr-enabled" class="text-sm font-medium">Enable Translation</label>
        <p class="text-xs text-muted-foreground">
          Allow agents and chat widget visitors to translate messages.
        </p>
      </div>
      <Switch id="tr-enabled" :checked="form.enabled" @update:checked="form.enabled = $event" />
    </div>

    <div class="flex flex-col space-y-1.5">
      <label for="tr-provider" class="text-sm font-medium">Provider</label>
      <select
        id="tr-provider"
        v-model="form.provider"
        class="h-9 rounded-md border border-input bg-background px-3 py-1 text-sm shadow-sm focus:outline-none focus:ring-1 focus:ring-ring"
      >
        <option value="none">None</option>
        <option value="llm">LLM (Workspace AI or OpenAI-compatible)</option>
        <option value="deepl">DeepL</option>
        <option value="google">Google Cloud Translate</option>
        <option value="libretranslate">LibreTranslate (Self-hosted)</option>
      </select>
    </div>

    <div v-if="form.provider !== 'none'" class="space-y-4">
      <div class="flex flex-col space-y-1.5">
        <label for="tr-api-key" class="text-sm font-medium">
          API Key
          <span v-if="hasApiKey" class="text-xs text-muted-foreground font-normal">
            (configured — leave blank to keep existing)
          </span>
        </label>
        <input
          id="tr-api-key"
          v-model="form.api_key"
          type="password"
          autocomplete="off"
          :placeholder="hasApiKey ? '••••••••' : 'Enter provider API key'"
          class="h-9 rounded-md border border-input bg-background px-3 py-1 text-sm shadow-sm focus:outline-none focus:ring-1 focus:ring-ring"
        />
      </div>

      <div class="flex flex-col space-y-1.5">
        <label for="tr-endpoint" class="text-sm font-medium">Endpoint URL (optional)</label>
        <input
          id="tr-endpoint"
          v-model="form.endpoint"
          type="url"
          placeholder="e.g. https://libretranslate.example.com"
          class="h-9 rounded-md border border-input bg-background px-3 py-1 text-sm shadow-sm focus:outline-none focus:ring-1 focus:ring-ring"
        />
      </div>

      <div v-if="form.provider === 'llm'" class="flex flex-col space-y-1.5">
        <label for="tr-model" class="text-sm font-medium">Model (optional)</label>
        <input
          id="tr-model"
          v-model="form.model"
          type="text"
          placeholder="e.g. gpt-4o-mini"
          class="h-9 rounded-md border border-input bg-background px-3 py-1 text-sm shadow-sm focus:outline-none focus:ring-1 focus:ring-ring"
        />
      </div>
    </div>

    <Button type="button" :isLoading="isSaving" @click="save">
      {{ $t('globals.messages.saveChanges') }}
    </Button>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { Button } from '@shared-ui/components/ui/button'
import { Switch } from '@shared-ui/components/ui/switch'
import { useEmitter } from '@/composables/useEmitter'
import { EMITTER_EVENTS } from '@/constants/emitterEvents.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useI18n } from 'vue-i18n'
import api from '@/api'

const emitter = useEmitter()
const { t } = useI18n()
const isSaving = ref(false)
const hasApiKey = ref(false)
const form = ref({
  enabled: false,
  provider: 'none',
  api_key: '',
  endpoint: '',
  model: ''
})

onMounted(async () => {
  try {
    const resp = await api.getTranslationSettings()
    const data = resp?.data?.data || {}
    form.value.enabled = Boolean(data['translation.enabled'])
    form.value.provider = data['translation.provider'] || 'none'
    form.value.endpoint = data['translation.endpoint'] || ''
    form.value.model = data['translation.model'] || ''
    hasApiKey.value = Boolean(data['translation.has_api_key'])
  } catch {
    // Ignore if unavailable
  }
})

const save = async () => {
  try {
    isSaving.value = true
    const resp = await api.updateTranslationSettings({
      'translation.enabled': form.value.enabled,
      'translation.provider': form.value.provider,
      'translation.api_key': form.value.api_key,
      'translation.endpoint': form.value.endpoint,
      'translation.model': form.value.model
    })
    const data = resp?.data?.data || {}
    hasApiKey.value = Boolean(data['translation.has_api_key'])
    form.value.api_key = ''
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
