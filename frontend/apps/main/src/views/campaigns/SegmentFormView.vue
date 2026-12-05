<template>
  <div class="overflow-y-auto">
    <div class="p-4 md:p-6 w-full md:w-[calc(100%-3rem)] space-y-6 max-w-5xl">
      <div class="grid gap-4 md:grid-cols-2">
        <div class="space-y-1">
          <label class="text-sm font-medium" for="segment-name">{{ $t('globals.terms.name') }}</label>
          <Input id="segment-name" v-model="name" maxlength="140" data-testid="segment-name" />
        </div>
        <div class="space-y-1">
          <label class="text-sm font-medium" for="segment-description">{{ $t('globals.terms.description') }}</label>
          <Input id="segment-description" v-model="description" maxlength="1000" />
        </div>
      </div>

      <div class="space-y-3">
        <div class="flex flex-wrap items-center gap-2 text-sm">
          <span>{{ $t('campaign.segment.matchPrefix') }}</span>
          <Select v-model="rules.match">
            <SelectTrigger class="h-8 w-28" data-testid="segment-match"><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{{ $t('campaign.segment.matchAll') }}</SelectItem>
              <SelectItem value="any">{{ $t('campaign.segment.matchAny') }}</SelectItem>
            </SelectContent>
          </Select>
          <span>{{ $t('campaign.segment.matchSuffix') }}</span>
        </div>
        <p v-if="!rules.conditions.length" class="text-sm text-muted-foreground">
          {{ $t('campaign.segment.noConditions') }}
        </p>
        <ConditionRow
          v-for="(c, i) in rules.conditions"
          :key="i"
          :model-value="c"
          :attributes="attributes"
          @update:model-value="(v) => (rules.conditions[i] = v)"
          @remove="rules.conditions.splice(i, 1)"
        />
        <Button
          variant="outline"
          size="sm"
          :disabled="rules.conditions.length >= 20"
          data-testid="segment-add-condition"
          @click="rules.conditions.push(newCondition('channel'))"
        >
          <Plus class="h-4 w-4 mr-1" />{{ $t('campaign.segment.addCondition') }}
        </Button>
      </div>

      <div class="flex flex-wrap items-center gap-2">
        <Button :disabled="!canSave || saving" data-testid="segment-save" @click="save">
          {{ $t('globals.messages.save') }}
        </Button>
        <Button variant="ghost" as-child>
          <router-link :to="{ name: 'campaign-segments' }">{{ $t('globals.messages.cancel') }}</router-link>
        </Button>
        <span v-if="!allComplete" class="text-xs text-muted-foreground">{{ $t('campaign.segment.incomplete') }}</span>
      </div>

      <!-- Live preview -->
      <div class="space-y-2">
        <div class="flex items-center gap-2">
          <span class="ui-heading">{{ $t('campaign.segment.preview') }}</span>
          <Badge variant="secondary" data-testid="segment-preview-count">
            {{ previewTotal === null ? '…' : $t('campaign.segment.contactCount', { count: previewTotal }, previewTotal) }}
          </Badge>
        </div>
        <div class="rounded-md border" :class="{ 'opacity-50': previewLoading }">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{{ $t('globals.terms.name') }}</TableHead>
                <TableHead>{{ $t('globals.terms.email') }}</TableHead>
                <TableHead>WhatsApp</TableHead>
                <TableHead>{{ $t('contact.marketing.consent') }}</TableHead>
                <TableHead>{{ $t('globals.terms.tag', 2) }}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="m in preview" :key="m.id">
                <TableCell>
                  <router-link :to="{ name: 'contact-detail', params: { id: m.id } }" class="hover:underline">
                    {{ [m.first_name, m.last_name].filter(Boolean).join(' ') }}
                  </router-link>
                </TableCell>
                <TableCell>{{ m.email || '–' }}</TableCell>
                <TableCell class="tabular-nums">{{ m.whatsapp ? `+${m.whatsapp}` : '–' }}</TableCell>
                <TableCell>{{ $t(`contact.marketing.status.${m.marketing_consent}`) }}</TableCell>
                <TableCell class="text-muted-foreground">{{ m.tags.join(', ') || '–' }}</TableCell>
              </TableRow>
              <TableEmpty v-if="!previewLoading && !preview.length" :colspan="5">
                {{ $t('campaign.segment.previewEmpty') }}
              </TableEmpty>
            </TableBody>
          </Table>
        </div>
        <p v-if="previewTotal > preview.length" class="text-xs text-muted-foreground">
          {{ $t('campaign.segment.previewMore', { shown: preview.length }) }}
        </p>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useDebounceFn } from '@vueuse/core'
import { Plus } from 'lucide-vue-next'
import { Badge } from '@shared-ui/components/ui/badge'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@shared-ui/components/ui/select'
import {
  Table,
  TableBody,
  TableCell,
  TableEmpty,
  TableHead,
  TableHeader,
  TableRow
} from '@shared-ui/components/ui/table'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import ConditionRow from '@/features/campaigns/ConditionRow.vue'
import { fromPayload, isComplete, newCondition, toPayload } from '@/features/campaigns/segmentRules.js'
import api from '@main/api'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const emitter = useEmitter()

const id = computed(() => (route.params.id ? Number(route.params.id) : 0))
const name = ref('')
const description = ref('')
const rules = ref({ match: 'all', conditions: [] })
const attributes = ref([])
const saving = ref(false)
const preview = ref([])
const previewTotal = ref(null)
const previewLoading = ref(false)

const allComplete = computed(() => rules.value.conditions.every(isComplete))
const canSave = computed(() => name.value.trim() !== '' && allComplete.value)

const toastError = (error) =>
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(error).message })

const loadPreview = async () => {
  if (!allComplete.value) return
  previewLoading.value = true
  try {
    const { data } = await api.previewSegment({ rules: toPayload(rules.value), page: 1, page_size: 20 })
    preview.value = data.data.results || []
    previewTotal.value = data.data.total
  } catch (error) {
    toastError(error)
  } finally {
    previewLoading.value = false
  }
}
const loadPreviewDebounced = useDebounceFn(loadPreview, 400)
watch(rules, loadPreviewDebounced, { deep: true })

const save = async () => {
  saving.value = true
  const payload = { name: name.value.trim(), description: description.value.trim(), rules: toPayload(rules.value) }
  try {
    if (id.value) await api.updateSegment(id.value, payload)
    else await api.createSegment(payload)
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description: t('globals.messages.savedSuccessfully') })
    router.push({ name: 'campaign-segments' })
  } catch (error) {
    toastError(error)
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try {
    const { data } = await api.getCustomAttributes('contact')
    attributes.value = data.data || []
  } catch {
    attributes.value = []
  }
  if (id.value) {
    try {
      const { data } = await api.getSegment(id.value)
      name.value = data.data.name
      description.value = data.data.description
      rules.value = fromPayload(data.data.rules)
    } catch (error) {
      toastError(error)
    }
  }
  loadPreview()
})
</script>
