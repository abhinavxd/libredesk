<template>
  <div class="overflow-y-auto">
    <div class="p-4 md:p-6 w-full max-w-3xl space-y-6">
      <p class="text-sm text-muted-foreground">{{ $t('campaign.settings.intro') }}</p>
      <div v-for="kind in ['opt_out', 'opt_in']" :key="kind" class="space-y-4 rounded-md border p-4">
        <div class="space-y-1">
          <label class="text-sm font-medium">{{ $t(`campaign.settings.${kind}Keywords`) }}</label>
          <TagsInput v-model="form[`marketing.${kind}_keywords`]" :data-testid="`${kind}-keywords`">
            <TagsInputItem v-for="item in form[`marketing.${kind}_keywords`]" :key="item" :value="item">
              <TagsInputItemText />
              <TagsInputItemDelete />
            </TagsInputItem>
            <TagsInputInput :placeholder="$t('campaign.settings.keywordPlaceholder')" />
          </TagsInput>
          <p class="text-xs text-muted-foreground">{{ $t(`campaign.settings.${kind}Hint`) }}</p>
        </div>
        <div class="space-y-1">
          <label class="text-sm font-medium">{{ $t(`campaign.settings.${kind}Reply`) }}</label>
          <Textarea v-model="form[`marketing.${kind}_reply`]" maxlength="1000" rows="2" />
          <p class="text-xs text-muted-foreground">{{ $t('campaign.settings.replyHint') }}</p>
        </div>
      </div>
      <Button :disabled="saving" data-testid="marketing-save" @click="save">{{ $t('globals.messages.save') }}</Button>
    </div>
  </div>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@shared-ui/components/ui/button'
import { Textarea } from '@shared-ui/components/ui/textarea'
import {
  TagsInput,
  TagsInputInput,
  TagsInputItem,
  TagsInputItemDelete,
  TagsInputItemText
} from '@shared-ui/components/ui/tags-input'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import api from '@main/api'

const { t } = useI18n()
const emitter = useEmitter()
const saving = ref(false)
const form = ref({
  'marketing.opt_out_keywords': [],
  'marketing.opt_in_keywords': [],
  'marketing.opt_out_reply': '',
  'marketing.opt_in_reply': ''
})

const apply = (data) => {
  form.value = {
    'marketing.opt_out_keywords': data['marketing.opt_out_keywords'] || [],
    'marketing.opt_in_keywords': data['marketing.opt_in_keywords'] || [],
    'marketing.opt_out_reply': data['marketing.opt_out_reply'] || '',
    'marketing.opt_in_reply': data['marketing.opt_in_reply'] || ''
  }
}

const save = async () => {
  saving.value = true
  try {
    const { data } = await api.updateMarketingSettings(form.value)
    apply(data.data)
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description: t('globals.messages.savedSuccessfully') })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(error).message })
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try {
    const { data } = await api.getMarketingSettings()
    apply(data.data)
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(error).message })
  }
})
</script>
