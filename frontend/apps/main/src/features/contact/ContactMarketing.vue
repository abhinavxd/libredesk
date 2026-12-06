<template>
  <div class="w-full space-y-4" data-testid="contact-marketing">
    <span class="ui-heading">{{ $t('contact.marketing.title') }}</span>

    <div v-if="data" class="space-y-5">
      <!-- Consent -->
      <div class="space-y-2">
        <div class="flex flex-wrap items-center gap-2">
          <span class="text-sm font-medium">{{ $t('contact.marketing.consent') }}</span>
          <Badge :variant="consentVariant(data.consent.status)" data-testid="consent-status">
            {{ $t(`contact.marketing.status.${data.consent.status}`) }}
          </Badge>
          <span v-if="data.consent.updated_at" class="text-xs text-muted-foreground">
            {{ formatFullTimestamp(data.consent.updated_at) }}
          </span>
        </div>
        <div v-if="canWrite" class="flex flex-wrap items-center gap-2">
          <Select v-model="newStatus">
            <SelectTrigger class="h-8 w-full sm:w-56" data-testid="consent-select">
              <SelectValue :placeholder="$t('contact.marketing.changeConsent')" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem v-for="s in statuses" :key="s" :value="s">
                {{ $t(`contact.marketing.status.${s}`) }}
              </SelectItem>
            </SelectContent>
          </Select>
          <Input
            v-model="note"
            class="h-8 sm:max-w-xs"
            maxlength="1000"
            :placeholder="$t('contact.marketing.notePlaceholder')"
          />
          <Button
            size="sm"
            :disabled="!newStatus || newStatus === data.consent.status || saving"
            @click="saveConsent"
          >
            {{ $t('globals.messages.save') }}
          </Button>
        </div>
      </div>

      <!-- Tags -->
      <div class="space-y-2">
        <span class="text-sm font-medium">{{ $t('globals.terms.tag', 2) }}</span>
        <SelectTagCombobox
          v-if="canWrite"
          multiple
          value-field="id"
          :model-value="tagIDs"
          @update:model-value="saveTags"
        />
        <div v-else class="flex flex-wrap gap-1">
          <Badge v-for="tag in data.tags" :key="tag.id" variant="secondary">{{ tag.name }}</Badge>
          <span v-if="!data.tags.length" class="text-sm text-muted-foreground">–</span>
        </div>
      </div>

      <!-- History -->
      <div v-if="data.consent.history.length" class="space-y-2">
        <span class="text-sm font-medium">{{ $t('contact.marketing.history') }}</span>
        <ul class="text-xs text-muted-foreground space-y-1">
          <li v-for="e in data.consent.history" :key="e.id" class="flex flex-wrap gap-x-2">
            <span>{{ formatFullTimestamp(e.created_at) }}</span>
            <span class="text-foreground">{{ $t(`contact.marketing.status.${e.status}`) }}</span>
            <span>· {{ $t(`contact.marketing.source.${e.source}`) }}</span>
            <span v-if="e.actor_name">· {{ e.actor_name }}</span>
            <span v-if="e.note" class="italic">· {{ e.note }}</span>
          </li>
        </ul>
      </div>
    </div>
    <Spinner v-else :absolute="false" />
  </div>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { Badge } from '@shared-ui/components/ui/badge'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import { Spinner } from '@shared-ui/components/ui/spinner'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue
} from '@shared-ui/components/ui/select'
import { formatFullTimestamp } from '@shared-ui/utils/datetime.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import SelectTagCombobox from '@main/components/combobox/SelectTagCombobox.vue'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { useUserStore } from '@main/stores/user'
import { useI18n } from 'vue-i18n'
import api from '@main/api'

const props = defineProps({
  contactId: { type: Number, required: true }
})

const { t } = useI18n()
const emitter = useEmitter()
const userStore = useUserStore()
const statuses = ['granted', 'revoked', 'unknown']

const data = ref(null)
const newStatus = ref('')
const note = ref('')
const saving = ref(false)

const canWrite = computed(() => userStore.can('contacts:write'))
const tagIDs = computed(() => (data.value?.tags || []).map((tag) => String(tag.id)))

const consentVariant = (status) =>
  status === 'granted' ? 'default' : status === 'revoked' ? 'destructive' : 'secondary'

const toastError = (error) =>
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
    variant: 'destructive',
    description: handleHTTPError(error).message
  })

const load = async () => {
  try {
    const { data: res } = await api.getContactMarketing(props.contactId)
    data.value = res.data
  } catch (error) {
    toastError(error)
  }
}

const saveConsent = async () => {
  saving.value = true
  try {
    const { data: res } = await api.setContactConsent(props.contactId, {
      status: newStatus.value,
      note: note.value.trim()
    })
    data.value = res.data
    newStatus.value = ''
    note.value = ''
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description: t('globals.messages.savedSuccessfully') })
  } catch (error) {
    toastError(error)
  } finally {
    saving.value = false
  }
}

const saveTags = async (ids) => {
  try {
    const { data: res } = await api.setContactTags(props.contactId, {
      tag_ids: (ids || []).map((id) => Number(id)).filter((id) => id > 0)
    })
    data.value = res.data
  } catch (error) {
    toastError(error)
  }
}

onMounted(load)
watch(() => props.contactId, load)
</script>
